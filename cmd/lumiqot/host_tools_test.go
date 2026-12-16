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
	if err != nil || len(entries) != 4 {
		t.Fatalf("host tools: %v, %v", entries, err)
	}
	for _, name := range []string{"taskdex", "issuedex", "sessiondex", "ghm"} {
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
