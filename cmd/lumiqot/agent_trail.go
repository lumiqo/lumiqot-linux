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

// agentTrailHooks is the hook directory shipped with every release. The
// current symlink keeps the configured path valid across release switches.
func agentTrailHooks(root string) string {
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

// enableAgentTrailHooks sets the global core.hooksPath to the agent-trail
// hooks (https://github.com/lumiqo/agent-trail) unless any core.hooksPath is
// already configured, so a user's own setting is never replaced. The hooks
// still run each repository's own .git/hooks.
func enableAgentTrailHooks(ctx context.Context, root string) error {
	var env []string
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GIT_") {
			env = append(env, value)
		}
	}
	git := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir, cmd.Env, cmd.Stderr = "/", env, os.Stderr
		return cmd
	}
	// Without a repository, this reads the system and global configuration.
	if err := git("config", "--get", "core.hooksPath").Run(); err == nil {
		return nil
	} else if exit := (*exec.ExitError)(nil); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return fmt.Errorf("read Git core.hooksPath: %w", err)
	}
	if err := git("config", "--global", "core.hooksPath", agentTrailHooks(root)).Run(); err != nil {
		return fmt.Errorf("set Git core.hooksPath: %w", err)
	}
	return nil
}
