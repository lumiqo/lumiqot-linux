package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

var chatImageID = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var chatProviderID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

const chatSessionRoot = ".local/share/lumiqot/chat-plugin-sessions"
const chatStatePrefix = "lumiqot-chat-state-"
const chatToolsImage = "lumiqot-ai:latest"

// chatStateRoot holds the temporary Pi states. Tests replace it.
var chatStateRoot = "/tmp"

// exitChatExpired is the Isolator's status for a container that reached its
// lifetime. The Host offers to continue such a session.
const exitChatExpired = 124

// chatLifetime bounds a container. Its OAuth token cannot be refreshed inside,
// so the Isolator requires one that outlives the container by 15 minutes, and
// OpenAI issues tokens of one hour.
func chatLifetime(provider string) string {
	if provider == "openai" {
		return "40m"
	}
	return "1h"
}

// chatPlugin is the output of lumiqo-isolator plugin inspect.
type chatPlugin struct {
	ID        string                    `json:"id"`
	Identity  string                    `json:"identity"`
	Name      string                    `json:"name"`
	Version   string                    `json:"version"`
	Harnesses []string                  `json:"harnesses"`
	Skills    []string                  `json:"skills"`
	MCP       map[string]map[string]any `json:"mcpServers"`
	Warnings  []string                  `json:"warnings"`
	Protected []string                  `json:"protected"`
}

var chatIsolator = func() (string, error) {
	return installedCLIPath("../libexec/lumiqot/lumiqo-isolator")
}

func inspectChatPlugin(ctx context.Context, image string) (chatPlugin, error) {
	var p chatPlugin
	binary, err := chatIsolator()
	if err != nil {
		return p, err
	}
	cmd := exec.CommandContext(ctx, binary, "plugin", "inspect", image)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	data, err := cmd.Output()
	if err != nil {
		return p, fmt.Errorf("inspect Agent Plugin: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if json.Unmarshal(data, &p) != nil || !chatImageID.MatchString(p.ID) {
		return p, errors.New("inspect Agent Plugin: unexpected output")
	}
	if len(p.Harnesses) > 0 && !slices.Contains(p.Harnesses, "pi") {
		return p, errors.New("Agent Plugin is not compatible with Pi")
	}
	return p, nil
}

func chatRelative(path string) bool {
	return path != "." && filepath.IsLocal(path) && filepath.Clean(path) == path && !strings.ContainsAny(path, "=,\"\\\x00\r\n")
}

func chatWithin(path, parent string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && filepath.IsLocal(rel)
}

// protects reports whether path overlaps what the Isolator keeps from plugins.
func (p chatPlugin) protects(path string) error {
	for _, dir := range p.Protected {
		if chatWithin(path, dir) || chatWithin(dir, path) {
			return fmt.Errorf("%q overlaps protected %q", path, dir)
		}
	}
	return nil
}

// chatDirectories creates the directories of rel below root without following
// symlinks.
func chatDirectories(root, rel string) (string, error) {
	path := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return "", err
			}
			info, err = os.Lstat(path)
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s is not a directory or is a symlink", path)
		}
	}
	return path, nil
}

func chatHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(home)
}

// The local apc image inventory is the source of truth for Chat. There is
// no second approval record, including for images with home mounts.
func installedChatImage(row map[string]any) string {
	id, _ := row["id"].(string)
	if row["missingMetadata"] == true || !chatImageID.MatchString(id) {
		return ""
	}
	return id
}

func requireInstalledChatImage(ctx context.Context, id string) error {
	images, err := listAPCImages(ctx, false)
	if err != nil {
		return err
	}
	for _, row := range images {
		if installedChatImage(row) == id {
			return nil
		}
	}
	return errors.New("Agent Plugin image is not installed in apc")
}

// chatListed is an entry of plugin chat list.
type chatListed struct {
	ID       string `json:"id"`
	Image    string `json:"image"`
	Identity string `json:"identity"`
	Name     string `json:"name,omitempty"`
	Version  string `json:"version,omitempty"`
}

func chatPluginCommand(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	switch args[0] {
	case "list":
		if len(args) != 2 || args[1] != "--json" {
			return errUsage
		}
		images, err := listAPCImages(ctx, false)
		if err != nil {
			return err
		}
		result := []chatListed{}
		seen := map[string]bool{}
		for _, image := range images {
			id := installedChatImage(image)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			p, err := inspectChatPlugin(ctx, id)
			if err != nil {
				continue
			}
			tag, ok := image["image"].(string)
			if !ok {
				tag = id
			}
			result = append(result, chatListed{ID: p.ID, Image: tag, Identity: p.Identity, Name: p.Name, Version: p.Version})
		}
		return json.NewEncoder(out).Encode(result)
	case "_run":
		if len(args) != 5 || !chatImageID.MatchString(args[1]) || args[4] != "" && !chatProviderID.MatchString(args[4]) {
			return errUsage
		}
		if err := requireInstalledChatImage(ctx, args[1]); err != nil {
			return err
		}
		p, err := inspectChatPlugin(ctx, args[1])
		if err != nil {
			return err
		}
		return runChatPlugin(ctx, p, args[2], args[3], args[4])
	}
	return errUsage
}

// chatMCP writes Pi's MCP configuration and returns how many servers it has.
func chatMCP(p chatPlugin, state string) (int, error) {
	servers := map[string]map[string]any{}
	for name, server := range p.MCP {
		if server["type"] == "sse" {
			p.Warnings = append(p.Warnings, fmt.Sprintf("plugin MCP server %q ignored: Pi does not support the sse transport", name))
			continue
		}
		servers[name] = server
	}
	for _, warning := range p.Warnings {
		fmt.Fprintln(os.Stderr, "lumiqot:", warning)
	}
	if len(servers) == 0 {
		return 0, nil
	}
	data, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		return 0, err
	}
	return len(servers), os.WriteFile(filepath.Join(state, "mcp.json"), data, 0600)
}

// chatWorkspace resolves the work directory of a container chat.
func chatWorkspace(cwd string) (string, error) {
	home, err := chatHome()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(cwd) {
		return "", errors.New("the work directory must be absolute")
	}
	if cwd, err = filepath.EvalSymlinks(cwd); err != nil {
		return "", err
	}
	rel, err := filepath.Rel(home, cwd)
	if err != nil || !chatRelative(rel) || strings.HasPrefix(rel, ".") {
		return "", errors.New("choose a work directory below home (not home itself or a hidden directory)")
	}
	return cwd, nil
}

// chatSession is the directory of a stored container chat. Its settings are in
// a file beside the directory, where the container cannot change them.
type chatSession struct {
	dir, settings string
	file          string // empty for a new chat
}

// openChatSession creates a session directory below home/root, or checks that
// file belongs to one.
func openChatSession(root, extension, file string) (chatSession, error) {
	home, err := chatHome()
	if err != nil {
		return chatSession{}, err
	}
	if root, err = chatDirectories(home, root); err != nil {
		return chatSession{}, err
	}
	reapChats(root, extension, time.Now())
	dir := filepath.Dir(file)
	if file == "" {
		if dir, err = os.MkdirTemp(root, "chat-"); err != nil {
			return chatSession{}, err
		}
	} else {
		resolved, err := filepath.EvalSymlinks(file)
		if err != nil || resolved != file || filepath.Dir(dir) != root || !strings.HasPrefix(filepath.Base(dir), "chat-") || filepath.Ext(file) != ".jsonl" {
			return chatSession{}, errors.New("the stored session does not belong to this kind of chat")
		}
	}
	return chatSession{dir, dir + extension, file}, nil
}

// reapChats removes what launchers that were killed left behind: empty session
// directories below root, and the temporary Pi states with their credentials.
func reapChats(root, extension string, now time.Time) {
	sessions, _ := filepath.Glob(filepath.Join(root, "chat-*"))
	for _, dir := range sessions {
		// An unused live session also has an empty directory; none lives this long.
		info, err := os.Lstat(dir)
		if err == nil && info.IsDir() && now.Sub(info.ModTime()) > 2*time.Hour && os.Remove(dir) == nil {
			_ = os.Remove(dir + extension)
		}
	}
	states, _ := filepath.Glob(filepath.Join(chatStateRoot, chatStatePrefix+"*"))
	for _, dir := range states {
		reapChatState(dir, now)
	}
}

func reapChatState(dir string, now time.Time) {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return
	}
	defer f.Close()
	// The Isolator locks the state while it runs. Its launcher needs less than
	// a minute from creating the directory to starting it.
	info, err := f.Stat()
	if err != nil || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || now.Sub(info.ModTime()) < 2*time.Minute ||
		syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return
	}
	_ = os.RemoveAll(dir)
}

// discardUnused removes a new session that stored nothing.
func (s chatSession) discardUnused() {
	if s.file == "" && os.Remove(s.dir) == nil {
		_ = os.Remove(s.settings)
	}
}

func runChatPlugin(prep context.Context, p chatPlugin, cwd, file, provider string) error {
	cwd, err := chatWorkspace(cwd)
	if err != nil {
		return err
	}
	session, err := openChatSession(filepath.Join(chatSessionRoot, strings.TrimPrefix(p.ID, "sha256:")), ".provider", file)
	if err != nil {
		return err
	}
	defer session.discardUnused()
	if file != "" {
		value, err := os.ReadFile(session.settings)
		if err != nil {
			return fmt.Errorf("load stored session provider: %w", err)
		}
		provider = string(value)
		if provider != "" && !chatProviderID.MatchString(provider) {
			return errors.New("invalid stored provider")
		}
	} else {
		if provider == "" {
			provider = hostDefaultProvider()
		}
		if err := os.WriteFile(session.settings, []byte(provider), 0600); err != nil {
			return err
		}
	}
	return chatLaunch{cwd: cwd, session: session, plugin: &p, tools: chatToolsImage, network: "bridge", provider: provider}.run(prep)
}

func hostDefaultProvider() string {
	hostPi := os.Getenv("PI_CODING_AGENT_DIR")
	if hostPi == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		hostPi = filepath.Join(home, ".pi", "agent")
	}
	var settings struct {
		DefaultProvider string `json:"defaultProvider"`
	}
	if data, err := os.ReadFile(filepath.Join(hostPi, "settings.json")); err == nil {
		_ = json.Unmarshal(data, &settings)
	}
	if !chatProviderID.MatchString(settings.DefaultProvider) {
		return ""
	}
	return settings.DefaultProvider
}

// chatLaunch is a Pi RPC session in a container.
type chatLaunch struct {
	cwd      string
	session  chatSession
	plugin   *chatPlugin // replaces image
	image    string      // empty: the Isolator's configured image
	tools    string      // empty: the AI tools of the image
	network  string
	provider string
	model    string // new sessions only; a stored one keeps its own
	thinking string
	gpu      bool
}

// run serves the session on the standard streams until it ends. prep bounds the
// preparation only.
func (l chatLaunch) run(prep context.Context) error {
	state, err := os.MkdirTemp(chatStateRoot, chatStatePrefix)
	if err != nil {
		return err
	}
	defer os.RemoveAll(state)
	args := []string{"run", "--network", l.network}
	image := l.image
	if l.plugin != nil {
		if err := l.plugin.protects(l.cwd); err != nil {
			return err
		}
		args = append(args, "--plugin")
		image = l.plugin.ID
	}
	if image != "" {
		args = append(args, "--image", image)
	}
	binary := "pi"
	if l.tools != "" {
		args = append(args, "--tools-image", l.tools)
		binary = "/opt/lumiqot-ai/bin/pi"
	}
	if l.gpu {
		args = append(args, "--gpu")
	}
	args = append(args, "--cwd", l.cwd, "--mount-rw", l.cwd, "--mount-rw", l.session.dir, "--state-dir", state, "--harness", "pi", "--timeout", chatLifetime(l.provider))
	if l.provider != "" {
		args = append(args, "--pi-provider", l.provider)
		// Pi accepts --provider only with --model, which the client may select later.
		settings, err := json.Marshal(map[string]string{"defaultProvider": l.provider})
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(state, "settings.json"), settings, 0600); err != nil {
			return err
		}
	}
	args = append(args, "--", binary, "--mode", "rpc", "--offline", "--no-approve", "--no-extensions", "--session-dir", l.session.dir)
	if l.session.file != "" {
		args = append(args, "--session", l.session.file)
	} else {
		if l.provider != "" && l.model != "" {
			args = append(args, "--provider", l.provider, "--model", l.model)
		}
		if l.thinking != "" {
			args = append(args, "--thinking", l.thinking)
		}
	}
	if l.plugin != nil {
		servers, err := chatMCP(*l.plugin, state)
		if err != nil {
			return err
		}
		if servers != 0 {
			args = append(args, "--extension", "builtin:mcp")
		}
		for _, skill := range l.plugin.Skills {
			args = append(args, "--skill", filepath.Join("/opt/plugin/skills", skill))
		}
	}
	if err := prep.Err(); err != nil {
		return err
	}
	isolator, err := chatIsolator()
	if err != nil {
		return err
	}
	cmd := exec.Command(isolator, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err = <-exited:
	case <-signals:
		_ = cmd.Process.Signal(syscall.SIGTERM)
		err = <-exited
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == exitChatExpired {
		return &exitCodeError{Code: exitChatExpired}
	}
	return err
}
