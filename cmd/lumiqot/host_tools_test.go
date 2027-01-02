package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinkHostTools(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	t.Setenv("PATH", bin+":"+t.TempDir())
	for i := 0; i < 2; i++ {
		if err := linkHostTools(home, root); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(bin)
	if err != nil || len(entries) != 14 {
		t.Fatalf("host tools: %v, %v", entries, err)
	}
	for _, name := range []string{"artifactdex", "taskdex", "testdex", "issuedex", "sessiondex", "ghm", "gh", "gt", "apc", "kakiko", "adopt", "forkwork", "lumiqot-notify", "lumiqot-pwa"} {
		got, err := os.Readlink(filepath.Join(bin, name))
		if err != nil || got != filepath.Join(root, "current", "libexec", "lumiqot", name) {
			t.Fatalf("%s: %q, %v", name, got, err)
		}
	}
	path := filepath.Join(bin, "taskdex")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("user-install", path); err != nil {
		t.Fatal(err)
	}
	if err := linkHostTools(home, root); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(path); err != nil || got != "user-install" {
		t.Fatalf("user link: %q, %v", got, err)
	}
}

func TestLinkHostToolsMigratesManagedGT(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	gt := filepath.Join(bin, "gt")
	gh := filepath.Join(bin, "gh")
	if err := os.Symlink(filepath.Join(home, ".local/share/lumiqot/worker/managed-gitea/bin/gt"), gt); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("custom-gh", gh); err != nil {
		t.Fatal(err)
	}
	if err := linkHostTools(home, root); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{gt: filepath.Join(root, "current/libexec/lumiqot/gt"), gh: "custom-gh"} {
		if got, err := os.Readlink(path); err != nil || got != want {
			t.Fatalf("%s: %q, %v", path, got, err)
		}
	}
}

// The mise and just launchers are linked only when the runner is installed
// elsewhere, in PATH or as a mise shim.
func TestLinkHostToolsTaskRunners(t *testing.T) {
	home, root, tools := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	shims := filepath.Join(home, ".local", "share", "mise", "shims")
	t.Setenv("PATH", bin+":"+tools)
	for _, path := range []string{filepath.Join(tools, "mise"), filepath.Join(shims, "just"), filepath.Join(tools, "just")} {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tools, "mise"), nil, 0755); err != nil {
		t.Fatal(err)
	}
	// Not executable.
	if err := os.WriteFile(filepath.Join(tools, "just"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := linkHostTools(home, root); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(filepath.Join(bin, "mise")); err != nil || got != filepath.Join(root, "current/libexec/lumiqot/mise") {
		t.Fatalf("mise: %q, %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(bin, "just")); !os.IsNotExist(err) {
		t.Fatalf("just linked without a real just: %v", err)
	}
	if err := os.WriteFile(filepath.Join(shims, "just"), nil, 0755); err != nil {
		t.Fatal(err)
	}
	if err := linkHostTools(home, root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Readlink(filepath.Join(bin, "just")); err != nil {
		t.Fatal(err)
	}
}
