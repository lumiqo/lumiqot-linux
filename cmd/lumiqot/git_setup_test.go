package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lumiqo/lumiqot-linux/internal/gitidentity"
)

func TestGitIdentitySetup(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("setup runs as the unprivileged managed user")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = home
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	config := filepath.Join(home, ".config", "git")
	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "special")
	if err := os.WriteFile(filepath.Join(config, "config"), []byte("[includeIf \"gitdir:"+home+"/special/\"]\npath = special\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "special"), []byte("[user]\nname = Conditional\nemail = conditional@example.test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := gitidentity.SeedGlobal(t.Context()); err != nil {
		t.Fatal(err)
	}
	git("-C", "special", "commit", "--allow-empty", "-m", "existing conditional settings")
	if got := git("-C", "special", "log", "-1", "--format=%an <%ae>"); got != "Conditional <conditional@example.test>" {
		t.Fatal(got)
	}
	git("init", "-q")
	git("commit", "--allow-empty", "-m", "new setup")
	if got := git("log", "-1", "--format=%an <%ae> / %cn <%ce>"); got != "lumiqo <lumiqo@localhost.invalid> / lumiqo <lumiqo@localhost.invalid>" {
		t.Fatal(got)
	}
	git("config", "--global", "user.name", "Existing")
	git("config", "--file", filepath.Join(config, "config"), "--unset", "user.email")
	for range 2 {
		if err := gitidentity.SeedGlobal(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := git("config", "--global", "--get", "user.name"); got != "Existing" {
		t.Fatal(got)
	}
	if got := git("config", "--get-all", "user.email"); got != "lumiqo@localhost.invalid" {
		t.Fatal(got)
	}
}

func TestRemoveLegacyGitLauncher(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(bin, "git")
	for _, c := range []struct {
		target  string
		removed bool
	}{
		{packageRoot + "/current/libexec/lumiqot/git-bin/git", true},
		{"/usr/local/bin/git", false},
	} {
		if err := os.Symlink(c.target, link); err != nil {
			t.Fatal(err)
		}
		if err := removeLegacyGitLauncher(home); err != nil {
			t.Fatal(err)
		}
		_, err := os.Lstat(link)
		if removed := errors.Is(err, os.ErrNotExist); removed != c.removed {
			t.Fatalf("%s: removed = %v", c.target, removed)
		}
		os.Remove(link)
	}
	if err := os.WriteFile(link, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := removeLegacyGitLauncher(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(link); err != nil {
		t.Fatal("removed a user-supplied git file")
	}
	os.Remove(link)
	if err := removeLegacyGitLauncher(home); err != nil {
		t.Fatal(err)
	}
}
