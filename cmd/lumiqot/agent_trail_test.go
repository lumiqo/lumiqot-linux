package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnableAgentTrailHooks(t *testing.T) {
	home, root := t.TempDir(), filepath.Join(t.TempDir(), "it's here")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	get := func(key string) string {
		out, _ := exec.Command("git", "config", "--global", "--get-all", key).Output()
		return strings.TrimSpace(string(out))
	}
	enable := func() {
		t.Helper()
		if err := enableAgentTrailHooks(t.Context(), root); err != nil {
			t.Fatal(err)
		}
	}
	// The value set by earlier releases is removed.
	git("config", "--global", "core.hooksPath", legacyAgentTrailHooks(root))
	for range 2 {
		enable()
		if got := get("core.hooksPath"); got != "" {
			t.Fatalf("core.hooksPath = %q", got)
		}
		if commit, rewrite := get("hook.agent-trail-commit.event"), get("hook.agent-trail-rewrite.event"); commit != "post-commit" || rewrite != "post-rewrite" {
			t.Fatalf("events = %q, %q", commit, rewrite)
		}
	}
	// A path chosen by the user and an opt-out are kept.
	git("config", "--global", "core.hooksPath", "/user/hooks")
	git("config", "--global", "hook.agent-trail-commit.enabled", "false")
	enable()
	if path, enabled := get("core.hooksPath"), get("hook.agent-trail-commit.enabled"); path != "/user/hooks" || enabled != "false" {
		t.Fatalf("user settings replaced: %q, %q", path, enabled)
	}
	git("config", "--global", "--unset", "core.hooksPath")
	git("config", "--global", "--unset", "hook.agent-trail-commit.enabled")

	if !gitRunsConfiguredHooks(git("version")) {
		t.Skip("Git 2.54 or newer required to run the hooks")
	}
	repo, log := filepath.Join(home, "repo"), filepath.Join(home, "log")
	git("init", "-q", repo)
	commit := func(args ...string) {
		t.Helper()
		git(append([]string{"-C", repo, "-c", "user.name=a", "-c", "user.email=a@example.invalid", "commit", "-q", "--allow-empty", "-m", "test"}, args...)...)
	}
	commit() // agent-trail is not installed: nothing runs, nothing fails
	bin := filepath.Join(root, "current", "libexec", "lumiqot", "agent-trail")
	if err := os.MkdirAll(filepath.Dir(bin), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$*\" >> '"+log+"'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	commit("--amend")
	got, err := os.ReadFile(log)
	if err != nil || string(got) != "git-hook post-commit\ngit-hook post-rewrite amend\n" {
		t.Fatalf("hook calls = %q, %v", got, err)
	}
}

func TestGitRunsConfiguredHooks(t *testing.T) {
	for version, want := range map[string]bool{
		"git version 2.43.0": false, "git version 2.53.1": false, "git version 2.54.0": true,
		"git version 2.56.1": true, "git version 3.0.0": true, "": false,
	} {
		if got := gitRunsConfiguredHooks(version); got != want {
			t.Errorf("gitRunsConfiguredHooks(%q) = %v", version, got)
		}
	}
}

func TestEnableAgentTrailRecording(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", "")
	dir := filepath.Join(home, ".local", "state", "agent-trail")
	for range 2 {
		if err := enableAgentTrailRecording(home); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{dir, filepath.Join(dir, "runs")} {
			if info, err := os.Stat(path); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
				t.Fatalf("%s: %v %v", path, info, err)
			}
		}
	}
	// A regular file in place of runs/ turns off only task runs.
	runs := filepath.Join(dir, "runs")
	if err := os.Remove(runs); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runs, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := enableAgentTrailRecording(home); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(runs); err != nil || info.IsDir() {
		t.Fatalf("runs opt-out replaced: %v %v", info, err)
	}
	if err := os.Remove(runs); err != nil {
		t.Fatal(err)
	}
	// A regular file in its place means the user turned recording off.
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := enableAgentTrailRecording(home); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || info.IsDir() {
		t.Fatalf("opt-out replaced: %v %v", info, err)
	}
}
