package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RunIDPattern matches run IDs such as run-3 (direct) or issue-12 (legacy root Issue runs).
var RunIDPattern = regexp.MustCompile(`^(run|issue)-[0-9]{1,15}$`)

// Entry describes one registered workflow.
type Entry struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	WorkflowID  string    `json:"workflow_id"`
	Status      string    `json:"status"`
	Unit        string    `json:"unit"`
	Service     string    `json:"service"`
	CreatedAt   time.Time `json:"created_at"`
}

// serviceState asks systemd for the unit's state; tests replace it.
var serviceState = func(ctx context.Context, unit string) string {
	out, _ := exec.CommandContext(ctx, "/usr/bin/systemctl", "is-active", unit).Output()
	if state := strings.TrimSpace(string(out)); state != "" {
		return state
	}
	return "unknown"
}

// journal runs journalctl for a unit; tests replace it.
var journal = func(ctx context.Context, unit string, lines int) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "journalctl", "-u", unit, "--no-pager", "-o", "short-iso", "-n", strconv.Itoa(lines))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("journalctl: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// List returns the installed workflow registrations, ordered by name.
func List(ctx context.Context, home string) ([]Entry, error) {
	root := filepath.Join(home, ".local", "share", "lumiqot", "script-workflows")
	dirs, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []Entry{}, nil
	} else if err != nil {
		return nil, err
	}
	entries := []Entry{}
	for _, dir := range dirs {
		if !dir.IsDir() || strings.HasPrefix(dir.Name(), ".") {
			continue
		}
		r, err := load(filepath.Join(root, dir.Name()))
		if err != nil || r.Status == "retired" {
			continue
		}
		entries = append(entries, Entry{
			Name: r.Name, Description: r.Description, WorkflowID: r.WorkflowID, Status: r.Status,
			Unit: r.unit(), Service: serviceState(ctx, r.unit()), CreatedAt: r.CreatedAt,
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, nil
}

func installed(home, name string) (registration, string, error) {
	if !namePattern.MatchString(name) {
		return registration{}, "", errors.New("invalid workflow name")
	}
	dir := filepath.Join(home, ".local", "share", "lumiqot", "script-workflows", name)
	r, err := load(dir)
	if errors.Is(err, os.ErrNotExist) {
		return r, dir, fmt.Errorf("workflow %q is not installed", name)
	} else if err != nil {
		return r, dir, err
	}
	if r.Status != "installing" && r.Status != "installed" {
		return r, dir, fmt.Errorf("workflow %q is %s", name, r.Status)
	}
	return r, dir, nil
}

// Control runs a control command (submit, runs, status) of the installed script's SDK
// and returns its JSON output. It reads and writes only the workflow's SQLite state.
func Control(ctx context.Context, home, name string, args []string, stdin io.Reader) ([]byte, error) {
	if os.Geteuid() == 0 || !filepath.IsAbs(home) {
		return nil, errors.New("run workflow commands as the non-root Lumiqot user")
	}
	r, dir, err := installed(home, name)
	if err != nil {
		return nil, err
	}
	if _, err := registeredSource(dir, r.Digest); err != nil {
		return nil, err
	}
	return runControl(ctx, home, r, dir, filepath.Join(dir, "program"), args, stdin, nil)
}

// runControl runs a control command with program as the script directory.
func runControl(ctx context.Context, home string, r registration, dir, program string, args []string, stdin io.Reader, env []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, r.UVPath, append([]string{"run", "--locked", "--no-config", "--script", "workflow.py"}, args...)...)
	cmd.Dir = program
	cmd.Env = append(os.Environ(),
		"LUMIQOT_WORKFLOW_CONFIG="+filepath.Join(dir, recordName),
		"LUMIQOT_WORKFLOW_STATE_DIR="+r.StateDir,
		"PATH="+workflowPath(home), "UV_CACHE_DIR="+uvCache(home))
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		// A script installed with an SDK from before direct runs starts the service instead
		// of handling control commands, and exits without printing JSON.
		if !json.Valid(stdout.Bytes()) && !strings.HasPrefix(message, "error:") {
			message += "\n(" + oldSDKHint + ")"
		}
		return nil, errors.New(message)
	}
	return stdout.Bytes(), nil
}

const oldSDKHint = "workflow may use an older SDK without direct runs; install or submit the script again to upgrade it"

// Logs writes the last lines of the workflow service journal. With a run ID it keeps
// only entries about that run.
func Logs(ctx context.Context, home, name, runID string, lines int, out io.Writer) error {
	r, _, err := installed(home, name)
	if err != nil {
		return err
	}
	if runID != "" && !RunIDPattern.MatchString(runID) {
		return errors.New("run IDs look like run-1")
	}
	fetch := lines
	if runID != "" {
		fetch = 20000
	}
	data, err := journal(ctx, r.unit(), fetch)
	if err != nil {
		return err
	}
	var kept []string
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if runID == "" || strings.Contains(line, " run="+runID+" ") {
			kept = append(kept, line)
		}
	}
	if len(kept) > lines {
		kept = kept[len(kept)-lines:]
	}
	for _, line := range kept {
		if line != "" {
			fmt.Fprintln(out, line)
		}
	}
	return nil
}
