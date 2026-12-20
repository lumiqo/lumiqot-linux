package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnableAgentTrailHooks(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	get := func() string {
		t.Helper()
		out, _ := exec.Command("git", "config", "--global", "--get", "core.hooksPath").Output()
		return strings.TrimSpace(string(out))
	}
	want := filepath.Join(root, "current", "libexec", "lumiqot", "agent-trail-hooks")
	for range 2 {
		if err := enableAgentTrailHooks(t.Context(), root); err != nil {
			t.Fatal(err)
		}
		if got := get(); got != want {
			t.Fatalf("core.hooksPath = %q, want %q", got, want)
		}
	}
	// A path chosen by the user is kept.
	if out, err := exec.Command("git", "config", "--global", "core.hooksPath", "/user/hooks").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if err := enableAgentTrailHooks(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	if got := get(); got != "/user/hooks" {
		t.Fatalf("user core.hooksPath replaced: %q", got)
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
		if info, err := os.Stat(dir); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
			t.Fatalf("%v %v", info, err)
		}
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
