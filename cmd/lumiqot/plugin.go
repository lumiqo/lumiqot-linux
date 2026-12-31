package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

const pluginJobUnit = "lumiqot-plugin-install.service"

// pluginLogLines is how many recent apc stderr lines a job state keeps.
const pluginLogLines = 50

var pluginIdentityPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(/[A-Za-z0-9._-]+)+$`)
var pluginRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/@+-]*$`)

// apcBinary locates the apc that ships with lumiqot, falling back to PATH.
var apcBinary = func() (string, error) {
	if path, err := installedCLIPath("../libexec/lumiqot/apc"); err == nil {
		if _, err = os.Stat(path); err == nil {
			return path, nil
		}
	}
	return exec.LookPath("apc")
}

// pluginUsageTimeout bounds the Worker query for image usage.
const pluginUsageTimeout = 10 * time.Second

const pluginUsageText = `Usage:
  lumiqot plugin list --json
  lumiqot plugin install [--version REF] [--update] IDENTITY
  lumiqot plugin status [--json]
  lumiqot plugin cancel
  lumiqot plugin chat list --json
  lumiqot plugin inspect [--version REF] IDENTITY --json
  lumiqot plugin remove [--dry-run] [--force] [--keep-latest] (IMAGE|ID|IDENTITY) --json
`

func pluginCommand(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	switch args[0] {
	case "--help", "-h", "help":
		_, err := io.WriteString(out, pluginUsageText)
		return err
	case "list":
		if len(args) != 2 || args[1] != "--json" {
			return errUsage
		}
		return pluginList(out)
	case "install":
		return pluginInstall(args[1:], out)
	case "_run":
		return runPluginJob(args[1:])
	case "chat":
		return chatPluginCommand(args[1:], out)
	case "status":
		if len(args) > 2 || len(args) == 2 && args[1] != "--json" {
			return errUsage
		}
		return pluginStatus(out, len(args) == 2)
	case "cancel":
		if len(args) != 1 {
			return errUsage
		}
		return pluginCancel(out)
	case "inspect":
		return pluginInspect(args[1:], out)
	case "remove":
		return pluginRemove(args[1:], out)
	}
	return errUsage
}

// ---- Worker usage ----

type pluginUsageIssue struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	State  string `json:"state"`
}

type pluginUsageImage struct {
	ID       string             `json:"id"`
	Image    string             `json:"image"`
	Profiles []string           `json:"profiles"`
	Issues   []pluginUsageIssue `json:"issues"`
}

type pluginUsage struct {
	Images  []pluginUsageImage `json:"images"`
	Unknown []json.RawMessage  `json:"unknown"`
}

func fetchPluginUsage() (pluginUsage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), pluginUsageTimeout)
	defer cancel()
	var usage pluginUsage
	err := workerRequest(ctx, http.MethodGet, "plugins", nil, &usage)
	return usage, err
}

// usageOf returns the Worker entry that holds the image, matching by ID or tag.
func (u pluginUsage) usageOf(id, image string) (profiles []string, issues []pluginUsageIssue) {
	profiles, issues = []string{}, []pluginUsageIssue{}
	for _, entry := range u.Images {
		if id != "" && entry.ID == id || image != "" && entry.Image == image && entry.ID == "" {
			profiles = append(profiles, entry.Profiles...)
			issues = append(issues, entry.Issues...)
		}
	}
	return
}

// ---- apc ----

func runAPC(ctx context.Context, args ...string) ([]byte, error) {
	path, err := apcBinary()
	if err != nil {
		return nil, fmt.Errorf("apc is not installed: %w", err)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return data, errors.New(message)
		}
		return data, fmt.Errorf("apc %s: %w", args[0], err)
	}
	return data, nil
}

func listAPCImages(ctx context.Context, host bool) ([]map[string]any, error) {
	args := []string{"list", "--json"}
	if host {
		args = append(args, "--host")
	}
	data, err := runAPC(ctx, args...)
	if err != nil {
		return nil, err
	}
	var items []map[string]any
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, fmt.Errorf("apc list returned invalid JSON: %w", err)
	}
	return items, nil
}

func pluginList(out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	items, err := listAPCImages(ctx, true)
	if err != nil {
		return err
	}
	usage, usageErr := fetchPluginUsage()
	if usageErr != nil {
		fmt.Fprintln(os.Stderr, "lumiqot: Worker usage is unavailable:", usageErr)
	}
	possible := len(usage.Unknown) > 0
	for _, item := range items {
		id, _ := item["id"].(string)
		image, _ := item["image"].(string)
		if id == "" && image == "" {
			continue // a host installation
		}
		profiles, issues := usage.usageOf(id, image)
		item["profiles"], item["issues"] = profiles, issues
		// usageKnown is false when Worker could not say what runs: do not treat
		// empty lists as "unused".
		item["usageKnown"] = usageErr == nil && !possible
	}
	return json.NewEncoder(out).Encode(items)
}

func pluginInspect(args []string, out io.Writer) error {
	version := ""
	var identity string
	machine := false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--json":
			machine = true
		case args[i] == "--version" && i+1 < len(args):
			i++
			version = args[i]
		case identity == "" && pluginIdentityPattern.MatchString(args[i]):
			identity = args[i]
		default:
			return errUsage
		}
	}
	if identity == "" || !machine || version != "" && !pluginRefPattern.MatchString(version) {
		return errUsage
	}
	command := []string{"inspect"}
	if version != "" {
		command = append(command, "--version", version)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	data, err := runAPC(ctx, append(command, identity)...)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	return err
}

// ---- remove ----

func pluginRemove(args []string, out io.Writer) error {
	var dryRun, force, keepLatest, machine bool
	target := ""
	for _, arg := range args {
		switch {
		case arg == "--dry-run":
			dryRun = true
		case arg == "--force":
			force = true
		case arg == "--keep-latest":
			keepLatest = true
		case arg == "--json":
			machine = true
		case target == "" && arg != "" && !strings.HasPrefix(arg, "-"):
			target = arg
		default:
			return errUsage
		}
	}
	if target == "" || !machine {
		return errUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	images, err := listAPCImages(ctx, false)
	if err != nil {
		return err
	}
	affected := pluginRemovalTargets(images, target, keepLatest)
	usage, usageErr := fetchPluginUsage()
	switch {
	case usageErr != nil && !force:
		return pluginRefusal("worker_unreachable", fmt.Sprintf("Cannot check whether Worker uses the image (%v). Start Worker or pass --force.", usageErr), nil)
	case usageErr == nil && len(usage.Unknown) > 0 && !force:
		return pluginRefusal("usage_unknown", "Worker has Issues whose plugin image cannot be determined, so any image may be needed. Pass --force to remove anyway.", nil)
	}
	if usageErr == nil {
		var busy []map[string]any
		var parts []string
		for _, image := range affected {
			id, _ := image["id"].(string)
			tag, _ := image["image"].(string)
			profiles, issues := usage.usageOf(id, tag)
			if len(profiles) == 0 && len(issues) == 0 {
				continue
			}
			busy = append(busy, map[string]any{"image": tag, "id": id, "profiles": profiles, "issues": issues})
			var users []string
			for _, p := range profiles {
				users = append(users, "Profile "+p)
			}
			for _, i := range issues {
				users = append(users, fmt.Sprintf("Issue %s#%d (%s)", i.Repo, i.Number, i.State))
			}
			parts = append(parts, fmt.Sprintf("%s is used by %s", tag, strings.Join(users, ", ")))
		}
		if len(busy) > 0 {
			return pluginRefusal("plugin_in_use", strings.Join(parts, "; ")+".", busy)
		}
	}
	command := []string{"remove", "--json"}
	if dryRun {
		command = append(command, "--dry-run")
	}
	if keepLatest {
		command = append(command, "--keep-latest")
	}
	data, err := runAPC(ctx, append(command, target)...)
	if len(data) > 0 {
		out.Write(data)
	}
	return err
}

// pluginRemovalTargets predicts which images apc remove deletes for target: an
// image by tag, full or short ID, otherwise every image of an identity (but the
// newest with keepLatest).
func pluginRemovalTargets(images []map[string]any, target string, keepLatest bool) []map[string]any {
	var matched []map[string]any
	for _, image := range images {
		id, _ := image["id"].(string)
		tag, _ := image["image"].(string)
		short := strings.TrimPrefix(id, "sha256:")
		bare := strings.TrimPrefix(target, "sha256:")
		if tag == target || id == target || len(bare) >= 4 && strings.HasPrefix(short, bare) {
			matched = append(matched, image)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	for _, image := range images {
		if identity, _ := image["identity"].(string); identity == target {
			matched = append(matched, image)
		}
	}
	if keepLatest && len(matched) > 0 {
		created := func(m map[string]any) time.Time {
			s, _ := m["created"].(string)
			t, _ := time.Parse(time.RFC3339Nano, s)
			return t
		}
		sort.SliceStable(matched, func(i, j int) bool { return created(matched[i]).After(created(matched[j])) })
		matched = matched[1:]
	}
	return matched
}

func pluginRefusal(code, message string, images []map[string]any) error {
	body := map[string]any{"error": code, "message": message}
	if images != nil {
		body["images"] = images
	}
	data, _ := json.Marshal(body)
	return &exitCodeError{Code: exitPluginInUse, Message: string(data)}
}

// ---- background install job ----

type pluginJob struct {
	Action    string          `json:"action"`
	Identity  string          `json:"identity"`
	Version   string          `json:"version,omitempty"`
	Update    bool            `json:"update,omitempty"`
	State     string          `json:"state"` // running, succeeded, failed, cancelled
	Status    string          `json:"status"`
	Log       []string        `json:"log"`
	Result    json.RawMessage `json:"result,omitempty"`
	StartedAt time.Time       `json:"startedAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

func pluginStateDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".local/state/lumiqot/plugin")
	return dir, os.MkdirAll(dir, 0700)
}

func writePluginJob(dir string, job pluginJob) error {
	job.UpdatedAt = time.Now().UTC()
	if job.Log == nil {
		job.Log = []string{}
	}
	data, err := json.Marshal(job)
	if err != nil {
		return err
	}
	temp := filepath.Join(dir, "job.json.tmp")
	if err = os.WriteFile(temp, data, 0600); err != nil {
		return err
	}
	return os.Rename(temp, filepath.Join(dir, "job.json"))
}

func readPluginJob(dir string) *pluginJob {
	data, err := os.ReadFile(filepath.Join(dir, "job.json"))
	var job pluginJob
	if err != nil || json.Unmarshal(data, &job) != nil {
		return nil
	}
	return &job
}

// currentPluginJob turns a job whose unit disappeared into a failure.
func currentPluginJob(ctx context.Context, dir string) (*pluginJob, error) {
	job := readPluginJob(dir)
	if job != nil && job.State == "running" {
		state, err := readUnitState(ctx, pluginJobUnit)
		if err != nil {
			return job, err
		}
		if state.active != "active" && state.active != "activating" {
			job.State = "failed"
			job.Status = "Installation was interrupted. Retry it."
		}
	}
	return job, nil
}

func lockPlugin(dir string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Join(dir, "control.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, errors.New("Another plugin operation is being started. Try again.")
	}
	return lock, nil
}

func pluginInstall(args []string, out io.Writer) error {
	job := pluginJob{Action: "install", State: "running", Status: "Starting…"}
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--update":
			job.Update = true
		case args[i] == "--version" && i+1 < len(args):
			i++
			job.Version = args[i]
		case job.Identity == "" && pluginIdentityPattern.MatchString(args[i]):
			job.Identity = args[i]
		default:
			return errUsage
		}
	}
	if job.Identity == "" || job.Version != "" && !pluginRefPattern.MatchString(job.Version) {
		return errUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir, err := pluginStateDir()
	if err != nil {
		return err
	}
	lock, err := lockPlugin(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	current, err := currentPluginJob(ctx, dir)
	if err != nil {
		return err
	}
	if current != nil && current.State == "running" {
		return errors.New("Wait for the current plugin installation or cancel it first.")
	}
	job.StartedAt = time.Now().UTC()
	if err := writePluginJob(dir, job); err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	// A transient user service survives the caller (Electron, SSH, Host exec) and
	// lets systemd stop apc with all its children on cancellation.
	command := []string{"--user", "--collect", "--unit=" + pluginJobUnit, "--property=Type=exec",
		"--setenv=HOME=" + os.Getenv("HOME"), "--setenv=PATH=" + os.Getenv("PATH"), "--", executable, "plugin", "_run", job.Identity}
	if job.Version != "" {
		command = append(command, "--version", job.Version)
	}
	if job.Update {
		command = append(command, "--update")
	}
	if output, err := exec.CommandContext(ctx, "systemd-run", command...).CombinedOutput(); err != nil {
		job.State, job.Status = "failed", strings.TrimSpace(string(output))
		_ = writePluginJob(dir, job)
		return fmt.Errorf("Could not start plugin installation: %w: %s", err, output)
	}
	return pluginStatus(out, true)
}

// runPluginJob runs inside the transient unit: apc install --json with stderr
// kept as a rolling log and stdout as the final result.
func runPluginJob(args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	job := pluginJob{Action: "install", Identity: args[0], State: "running", Status: "Installing…", StartedAt: time.Now().UTC()}
	for i := 1; i < len(args); i++ {
		switch {
		case args[i] == "--update":
			job.Update = true
		case args[i] == "--version" && i+1 < len(args):
			i++
			job.Version = args[i]
		default:
			return errUsage
		}
	}
	dir, err := pluginStateDir()
	if err != nil {
		return err
	}
	if previous := readPluginJob(dir); previous != nil && previous.Identity == job.Identity {
		job.StartedAt = previous.StartedAt
	}
	path, err := apcBinary()
	if err != nil {
		job.State, job.Status = "failed", "apc is not installed: "+err.Error()
		return errors.Join(err, writePluginJob(dir, job))
	}
	command := []string{"install", "--json"}
	if job.Update {
		command = append(command, "--update")
	}
	if job.Version != "" {
		command = append(command, "--version", job.Version)
	}
	cmd := exec.Command(path, append(command, job.Identity)...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := writePluginJob(dir, job); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		job.State, job.Status = "failed", err.Error()
		return errors.Join(err, writePluginJob(dir, job))
	}
	lastWrite := time.Now()
	scanner := bufio.NewScanner(stderr)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	scanner.Split(scanProgressLines)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		job.Log = append(job.Log, line)
		if len(job.Log) > pluginLogLines {
			job.Log = job.Log[len(job.Log)-pluginLogLines:]
		}
		job.Status = line
		if time.Since(lastWrite) >= 250*time.Millisecond {
			_ = writePluginJob(dir, job)
			lastWrite = time.Now()
		}
	}
	_, _ = io.Copy(io.Discard, stderr)
	waitErr := cmd.Wait()
	if waitErr == nil {
		result := bytes.TrimSpace(stdout.Bytes())
		if !json.Valid(result) {
			waitErr = errors.New("apc install did not print a JSON result")
		} else {
			job.Result = append(json.RawMessage(nil), result...)
		}
	}
	if waitErr != nil {
		job.State, job.Status = "failed", waitErr.Error()
		if len(job.Log) > 0 {
			job.Status = job.Log[len(job.Log)-1]
		}
	} else {
		job.State, job.Status = "succeeded", "Completed."
	}
	if err := writePluginJob(dir, job); err != nil {
		return err
	}
	return waitErr
}

// scanProgressLines also splits at carriage returns that Docker progress uses.
func scanProgressLines(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func pluginReportOf(job *pluginJob) any {
	if job == nil {
		return map[string]any{"state": "idle"}
	}
	return job
}

func pluginStatus(out io.Writer, machine bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dir, err := pluginStateDir()
	if err != nil {
		return err
	}
	job, err := currentPluginJob(ctx, dir)
	if err != nil {
		return err
	}
	if machine {
		return json.NewEncoder(out).Encode(pluginReportOf(job))
	}
	if job == nil {
		_, err = fmt.Fprintln(out, "No plugin operation.")
		return err
	}
	fmt.Fprintf(out, "%s %s: %s\n", job.Action, job.Identity, job.State)
	for _, line := range job.Log {
		fmt.Fprintln(out, "  "+line)
	}
	if job.State != "running" && len(job.Result) > 0 {
		fmt.Fprintf(out, "result: %s\n", job.Result)
	} else if job.State == "failed" || job.State == "cancelled" {
		fmt.Fprintln(out, job.Status)
	}
	return nil
}

func pluginCancel(out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir, err := pluginStateDir()
	if err != nil {
		return err
	}
	lock, err := lockPlugin(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	job, err := currentPluginJob(ctx, dir)
	if err != nil {
		return err
	}
	if job != nil && job.State == "running" {
		if _, err := systemctl(ctx, "stop", pluginJobUnit); err != nil {
			return err
		}
		job.State, job.Status = "cancelled", "Cancelled. You can retry the installation."
		if err := writePluginJob(dir, *job); err != nil {
			return err
		}
	}
	return pluginStatus(out, true)
}
