package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// legacyAgentTrailHooks is the hook directory that releases before Git 2.54
// support set as the global core.hooksPath. It no longer exists.
func legacyAgentTrailHooks(root string) string {
	return filepath.Join(root, "current", "libexec", "lumiqot", "agent-trail-hooks")
}

// enableAgentTrailRecording creates ~/.local/state/agent-trail and runs/ in
// it, whose existence makes agent-trail record to events.jsonl and runs/;
// Sessiondex reads the events and Taskdex the runs. Replacing the directory with a regular file keeps
// recording off across restarts.
func enableAgentTrailRecording(home string) error {
	state := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		state = filepath.Join(home, ".local", "state")
	}
	if err := os.MkdirAll(state, 0700); err != nil {
		return err
	}
	dir := filepath.Join(state, "agent-trail")
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	// runs/ turns on recording of mise and just task runs, which Taskdex
	// shows. Skipped when recording is turned off with a file in place of
	// agent-trail; a file in place of runs/ turns off only task runs.
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return nil
	}
	if err := os.Mkdir(filepath.Join(dir, "runs"), 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

// enableAgentTrailHooks defines the agent-trail hooks
// (https://github.com/lumiqo/agent-trail) in the global Git configuration. Git
// runs them next to each repository's own hooks. It also removes the
// core.hooksPath that earlier releases set, which broke tools that install
// hooks, such as git-lfs. A user's own core.hooksPath and
// hook.NAME.enabled=false are kept.
func enableAgentTrailHooks(ctx context.Context, root string) error {
	var env []string
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GIT_") {
			env = append(env, value)
		}
	}
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir, cmd.Env, cmd.Stderr = "/", env, os.Stderr
		out, err := cmd.Output()
		return strings.TrimSuffix(string(out), "\n"), err
	}
	// get returns "" for an unset key.
	get := func(key string) (string, error) {
		value, err := git("config", "--global", "--get-all", key)
		if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == 1 {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("read Git %s: %w", key, err)
		}
		return value, nil
	}
	hooksPath, err := get("core.hooksPath")
	if err != nil {
		return err
	}
	if hooksPath == legacyAgentTrailHooks(root) {
		if _, err := git("config", "--global", "--unset", "core.hooksPath"); err != nil {
			return fmt.Errorf("remove Git core.hooksPath: %w", err)
		}
	}
	version, err := git("version")
	if err != nil {
		return fmt.Errorf("read Git version: %w", err)
	}
	if !gitRunsConfiguredHooks(version) {
		fmt.Fprintf(os.Stderr, "warning: %s ignores hooks in its configuration; agent-trail does not record commits until Git is 2.54 or newer\n", version)
	}
	bin := "'" + strings.ReplaceAll(filepath.Join(root, "current", "libexec", "lumiqot", "agent-trail"), "'", `'\''`) + "'"
	for _, hook := range [][2]string{{"agent-trail-commit", "post-commit"}, {"agent-trail-rewrite", "post-rewrite"}} {
		// Git appends the hook's arguments. Stay silent if agent-trail is gone.
		command := "test ! -x " + bin + " || " + bin + " git-hook " + hook[1]
		for _, setting := range [][2]string{{"command", command}, {"event", hook[1]}} {
			key := "hook." + hook[0] + "." + setting[0]
			current, err := get(key)
			if err != nil {
				return err
			}
			if current == setting[1] {
				continue
			}
			if _, err := git("config", "--global", "--replace-all", key, setting[1]); err != nil {
				return fmt.Errorf("set Git %s: %w", key, err)
			}
		}
	}
	return nil
}

func gitRunsConfiguredHooks(version string) bool {
	var major, minor int
	if n, _ := fmt.Sscanf(version, "git version %d.%d", &major, &minor); n != 2 {
		return false
	}
	return major > 2 || major == 2 && minor >= 54
}
