package main

import (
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
const chatMaxLifetime = "1h"

type chatPlugin struct {
	ID        string                    `json:"id"`
	Image     string                    `json:"image"`
	Identity  string                    `json:"identity"`
	Name      string                    `json:"name,omitempty"`
	Version   string                    `json:"version,omitempty"`
	Mounts    []string                  `json:"mounts"`
	Harnesses []string                  `json:"harnesses"`
	Skills    []string                  `json:"skills"`
	MCP       map[string]map[string]any `json:"mcpServers"`
}

func inspectChatPlugin(ctx context.Context, image string) (chatPlugin, error) {
	var p chatPlugin
	data, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", `{{.Id}} {{.Os}}/{{.Architecture}} {{json .Config.Labels}}`, "--", image).Output()
	if err != nil {
		return p, fmt.Errorf("inspect Agent Plugin: %w", err)
	}
	fields := strings.SplitN(strings.TrimSpace(string(data)), " ", 3)
	if len(fields) != 3 || !chatImageID.MatchString(fields[0]) || fields[1] != "linux/amd64" {
		return p, errors.New("Chat requires a linux/amd64 Agent Plugin image")
	}
	var labels map[string]string
	if json.Unmarshal([]byte(fields[2]), &labels) != nil || labels["org.lumiqot.agent-plugin.root"] != "/opt/plugin" ||
		json.Unmarshal([]byte(labels["org.lumiqot.agent-plugin.metadata"]), &p) != nil || p.Identity == "" {
		return p, errors.New("image has no current Agent Plugin metadata")
	}
	if len(p.Harnesses) > 0 && !slices.Contains(p.Harnesses, "pi") {
		return p, errors.New("Agent Plugin is not compatible with Pi")
	}
	p.ID, p.Image = fields[0], image
	_, err = chatMountPaths(p.Mounts, false)
	return p, err
}

func chatRelative(path string) bool {
	return path != "." && filepath.IsLocal(path) && filepath.Clean(path) == path && !strings.ContainsAny(path, "=,\"\\\x00\r\n")
}

func chatWithin(path, parent string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && filepath.IsLocal(rel)
}

func chatProtected(home, path string) error {
	var protected []string
	for _, rel := range []string{".aws", ".claude", ".claude.json", ".codex", ".config", ".docker", ".git-credentials", ".gnupg", ".kube", ".local/bin", ".local/heads", ".local/share/lumiqot", ".local/state/lumiqot", ".netrc", ".pi", ".ssh"} {
		protected = append(protected, filepath.Join(home, rel))
	}
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); filepath.IsAbs(dir) {
		protected = append(protected, dir)
	}
	for _, dir := range protected {
		real, _ := filepath.EvalSymlinks(dir)
		if chatWithin(path, dir) || chatWithin(dir, path) || real != "" && (chatWithin(path, real) || chatWithin(real, path)) {
			return fmt.Errorf("mount %q overlaps protected %q", path, dir)
		}
	}
	return nil
}

func chatMountPath(home, rel string, create bool) (string, error) {
	if !chatRelative(rel) {
		return "", fmt.Errorf("invalid home-relative mount %q", rel)
	}
	if err := chatProtected(home, filepath.Join(home, rel)); err != nil {
		return "", err
	}
	return chatDirectories(home, rel, create)
}

// Check every component, including ones above a missing directory. Do not follow
// symlinks or let a plugin's mount retarget a protected host directory.
func chatDirectories(root, rel string, create bool) (string, error) {
	path := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			if !create {
				continue
			}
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

func chatMountPaths(mounts []string, create bool) ([]string, error) {
	home, err := chatHome()
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(mounts))
	for _, m := range mounts {
		path, err := chatMountPath(home, m, create)
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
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
		result := []chatPlugin{}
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
			if tag, ok := image["image"].(string); ok {
				p.Image = tag
			}
			result = append(result, chatPlugin{ID: p.ID, Image: p.Image, Identity: p.Identity, Name: p.Name, Version: p.Version})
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

func chatMCP(p chatPlugin, home string) ([]byte, error) {
	expand := strings.NewReplacer("${PLUGIN_ROOT}", "/opt/plugin", "${HOME}", home)
	var substitute func(any) any
	substitute = func(value any) any {
		switch v := value.(type) {
		case string:
			return expand.Replace(v)
		case []any:
			for i := range v {
				v[i] = substitute(v[i])
			}
		case map[string]any:
			for k, x := range v {
				v[k] = substitute(x)
			}
		}
		return value
	}
	for name, server := range p.MCP {
		if server == nil {
			return nil, fmt.Errorf("invalid MCP server %q", name)
		}
		substitute(server)
		if command, ok := server["command"].(string); ok && strings.HasPrefix(command, "./") {
			server["command"] = filepath.Join("/opt/plugin", command)
		}
		if cwd, ok := server["cwd"].(string); ok && !filepath.IsAbs(cwd) {
			server["cwd"] = filepath.Join("/opt/plugin", cwd)
		}
	}
	return json.Marshal(map[string]any{"mcpServers": p.MCP})
}

// Never copy all host credentials or allow a plugin to refresh host OAuth.
// As in Isolator, refresh on the host with enough time to cover the container lifetime.
func prepareChatPi(ctx context.Context, hostPi, state, provider string) error {
	if provider == "" {
		return nil
	}
	write := func(name string, v any) error {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(state, name), data, 0600)
	}
	if data, err := os.ReadFile(filepath.Join(hostPi, "models.json")); err == nil {
		var models struct {
			Providers map[string]json.RawMessage `json:"providers"`
		}
		if json.Unmarshal(data, &models) == nil && models.Providers[provider] != nil {
			if err := write("models.json", map[string]any{"providers": map[string]json.RawMessage{provider: models.Providers[provider]}}); err != nil {
				return err
			}
		}
	}
	readAuth := func() (map[string]json.RawMessage, error) {
		var credentials map[string]map[string]json.RawMessage
		data, err := os.ReadFile(filepath.Join(hostPi, "auth.json"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if json.Unmarshal(data, &credentials) != nil {
			return nil, errors.New("invalid host Pi auth.json")
		}
		return credentials[provider], nil
	}
	entry, err := readAuth()
	if err != nil || entry == nil {
		return err
	}
	if string(entry["type"]) == `"oauth"` {
		cmd := exec.CommandContext(ctx, "pi", "auth", "print-bearer-token", "--provider", provider, "--min-expiry", "4500s")
		cmd.Dir = hostPi // do not load settings from the Chat workspace into the host-side auth helper
		cmd.WaitDelay = time.Second
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("Pi host OAuth preparation failed: %w", err)
		}
		entry, err = readAuth()
		if err != nil {
			return err
		}
		if string(entry["type"]) != `"oauth"` {
			return errors.New("prepared OAuth credentials are missing")
		}
		entry["refresh"] = json.RawMessage(`""`)
	}
	return write("auth.json", map[string]any{provider: entry})
}

func runChatPlugin(prep context.Context, p chatPlugin, cwd, file, provider string) error {
	home, err := chatHome()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(cwd) {
		return errors.New("plugin workspace must be an absolute directory")
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(home, cwd)
	if err != nil || !chatRelative(rel) || strings.HasPrefix(rel, ".") {
		return errors.New("choose a work directory below home (not home itself or a hidden directory) for an Agent Plugin")
	}
	if err := chatProtected(home, cwd); err != nil {
		return err
	}
	root, err := chatDirectories(home, filepath.Join(chatSessionRoot, strings.TrimPrefix(p.ID, "sha256:")), true)
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if file == "" {
		dir, err = os.MkdirTemp(root, "chat-")
		if err != nil {
			return err
		}
		defer func() {
			if os.Remove(dir) == nil {
				_ = os.Remove(dir + ".provider")
			}
		}() // remove an empty session directory after a failed or unused launch
	} else {
		resolved, err := filepath.EvalSymlinks(file)
		if err != nil || resolved != file || filepath.Dir(dir) != root || !strings.HasPrefix(filepath.Base(dir), "chat-") || filepath.Ext(file) != ".jsonl" {
			return errors.New("stored session does not belong to this Agent Plugin image")
		}
		value, err := os.ReadFile(dir + ".provider")
		if err != nil {
			return fmt.Errorf("load stored session provider: %w", err)
		}
		provider = string(value)
		if provider != "" && !chatProviderID.MatchString(provider) {
			return errors.New("invalid stored provider")
		}
	}
	paths, err := chatMountPaths(p.Mounts, true)
	if err != nil {
		return err
	}
	state, err := os.MkdirTemp("/tmp", "lumiqot-chat-state-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(state)
	hostPi := os.Getenv("PI_CODING_AGENT_DIR")
	if hostPi == "" {
		hostPi = filepath.Join(home, ".pi", "agent")
	}
	if provider == "" && file == "" {
		var settings struct {
			DefaultProvider string `json:"defaultProvider"`
		}
		if data, err := os.ReadFile(filepath.Join(hostPi, "settings.json")); err == nil {
			_ = json.Unmarshal(data, &settings)
		}
		if chatProviderID.MatchString(settings.DefaultProvider) {
			provider = settings.DefaultProvider
		}
	}
	if file == "" {
		if err := os.WriteFile(dir+".provider", []byte(provider), 0600); err != nil {
			return err
		}
	}
	if err := prepareChatPi(prep, hostPi, state, provider); err != nil {
		return err
	}
	args := []string{"run", "--network", "bridge", "--image", p.ID, "--tools-image", "lumiqot-ai:latest", "--cwd", cwd, "--mount-rw", cwd, "--mount-rw", dir, "--state-dir", state, "--timeout", chatMaxLifetime}
	if len(p.MCP) != 0 {
		data, err := chatMCP(p, "/home/agent")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(state, "mcp.json"), data, 0600); err != nil {
			return err
		}
	}
	for i, m := range p.Mounts {
		args = append(args, "--mount-home-rw", m+"="+paths[i])
	}
	args = append(args, "--", "env", "PI_CODING_AGENT_DIR="+state, "/opt/lumiqot-ai/bin/pi", "--mode", "rpc", "--offline", "--no-approve", "--no-extensions", "--session-dir", dir)
	if provider != "" {
		args = append(args, "--provider", provider)
	}
	if len(p.MCP) != 0 {
		args = append(args, "--extension", "builtin:mcp")
	}
	if file != "" {
		args = append(args, "--session", file)
	}
	for _, skill := range p.Skills {
		if !chatRelative(skill) || filepath.Base(skill) != skill {
			return fmt.Errorf("invalid plugin skill %q", skill)
		}
		args = append(args, "--skill", filepath.Join("/opt/plugin/skills", skill))
	}
	if err := prep.Err(); err != nil {
		return err
	}
	binary, err := installedCLIPath("../libexec/lumiqot/lumiqo-isolator")
	if err != nil {
		return err
	}
	cmd := exec.Command(binary, args...)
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
	case err := <-exited:
		return err
	case <-signals:
		_ = cmd.Process.Signal(syscall.SIGTERM)
		return <-exited
	}
}
