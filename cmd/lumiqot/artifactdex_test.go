package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallArtifactTimer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	old := userSystemctl
	t.Cleanup(func() { userSystemctl = old })
	userSystemctl = filepath.Join(dir, "systemctl")
	if err := os.WriteFile(userSystemctl, []byte(`#!/bin/sh
echo "$*" >> "$XDG_CONFIG_HOME/calls"
`), 0755); err != nil {
		t.Fatal(err)
	}
	if err := enableArtifactScan(t.Context()); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string][]string{
		"calls": {"--user enable --now -- lumiqot-artifactdex.timer"},
		"systemd/user/lumiqot-artifactdex.service": {"Type=oneshot", "/current/bin/lumiqot artifactdex scan"},
		"systemd/user/lumiqot-artifactdex.timer":   {"OnActiveSec=1s", "OnUnitActiveSec=60s", "WantedBy=timers.target"},
	} {
		b, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range want {
			if !strings.Contains(string(b), line) {
				t.Errorf("%s missing %s", path, line)
			}
		}
	}
}
