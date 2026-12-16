package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinkHostTools(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	for i := 0; i < 2; i++ {
		if err := linkHostTools(home, root); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(bin)
	if err != nil || len(entries) != 6 {
		t.Fatalf("host tools: %v, %v", entries, err)
	}
	for _, name := range []string{"taskdex", "issuedex", "sessiondex", "ghm", "gh", "gt"} {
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
