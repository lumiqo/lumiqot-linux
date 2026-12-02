package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnvironmentTemplateLifecycle(t *testing.T) {
	home := t.TempDir()
	path := environmentTemplatePath(home)
	output := filepath.Join(home, ".local", "share", "lumiqot", "docs", "ENVIRONMENT.md")
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := installEnvironmentTemplate(home); err != nil {
		t.Fatal(err)
	}
	if read(path) != string(defaultEnvironmentTemplate) {
		t.Fatal("bundled template was not installed")
	}
	status := statusHistory{SchemaVersion: 1, statusSnapshot: statusSnapshot{
		Components: map[string]json.RawMessage{
			"environment": json.RawMessage(`{"state":"available","value":{"managedBin":"/fixture/bin","versions":{"node":"v24.10.0","uv":"uv 0.13.9"},"aptPackages":"git 1.2.3\n"}}`),
		},
	}}
	if err := updateEnvironment(home, status); err != nil {
		t.Fatal(err)
	}
	got := read(output)
	for _, want := range []string{"# Lumiqot CLI environment", "node: v24.10.0", "uv: uv 0.13.9", "```text\ngit 1.2.3\n```"} {
		if !strings.Contains(got, want) {
			t.Fatalf("rendered document missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "LUMIQOT-AUTO-UPDATE") {
		t.Fatal("template marker leaked into the rendered document")
	}
	before, _ := os.Stat(output)
	if err := updateEnvironment(home, status); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(output)
	if !os.SameFile(before, after) {
		t.Fatal("unchanged output was unnecessarily replaced")
	}

	write(agentsUpdateMarker + " previous release */ -}}\nOld environment\n")
	if err := updateEnvironment(home, status); err != nil || read(path) != string(defaultEnvironmentTemplate) {
		t.Fatalf("managed template was not updated: %v", err)
	}
	write("{{ .home }} {{ .schemaVersion }} {{ .components.environment.value.versions.node }}")
	if err := installEnvironmentTemplate(home); err != nil {
		t.Fatal(err)
	}
	if err := updateEnvironment(home, status); err != nil || read(output) != home+" 1 v24.10.0" {
		t.Fatalf("custom template or its data was not preserved: %v", err)
	}
	previous := read(output)
	for _, broken := range []string{"{{", "{{ .misspelledField }}"} {
		write(broken)
		if err := updateEnvironment(home, status); err == nil {
			t.Fatalf("invalid template %q was accepted", broken)
		}
		if read(output) != previous {
			t.Fatal("failed rendering replaced the previous document")
		}
	}
}

func TestEnvironmentUnavailable(t *testing.T) {
	for _, components := range []map[string]json.RawMessage{
		nil,
		{},
		{"environment": json.RawMessage(`{"state":"unavailable"}`)},
		{"environment": json.RawMessage(`{"state":"available","value":{"managedBin":"/missing","versions":{},"aptPackages":""}}`)},
	} {
		home := t.TempDir()
		if err := updateEnvironment(home, statusHistory{SchemaVersion: 1, statusSnapshot: statusSnapshot{Components: components}}); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(home, ".local", "share", "lumiqot", "docs", "ENVIRONMENT.md"))
		if err != nil || !strings.Contains(string(data), "Managed version information is unavailable.") || !strings.Contains(string(data), "Package information is unavailable.") {
			t.Fatalf("missing environment facts were not handled: %s, %v", data, err)
		}
	}
}

func TestEnvironmentMigratesManagerSymlink(t *testing.T) {
	for _, dangling := range []bool{false, true} {
		home := t.TempDir()
		output := filepath.Join(home, ".local", "share", "lumiqot", "docs", "ENVIRONMENT.md")
		target := filepath.Join(t.TempDir(), "ENVIRONMENT.md")
		if !dangling {
			if err := os.WriteFile(target, []byte("Manager-owned document"), 0644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.MkdirAll(filepath.Dir(output), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, output); err != nil {
			t.Fatal(err)
		}
		if err := writeAgentsFile(environmentTemplatePath(home), []byte("{{"), false); err != nil {
			t.Fatal(err)
		}
		if err := updateEnvironment(home, statusHistory{SchemaVersion: 1}); err == nil {
			t.Fatal("invalid custom template was accepted during migration")
		}
		if link, err := os.Readlink(output); err != nil || link != target {
			t.Fatalf("failed migration replaced the original symlink: %q, %v", link, err)
		}
		if err := os.Remove(environmentTemplatePath(home)); err != nil {
			t.Fatal(err)
		}
		if err := updateEnvironment(home, statusHistory{SchemaVersion: 1}); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(output)
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("old symlink was not replaced: %v", err)
		}
		data, err := os.ReadFile(target)
		if dangling && !os.IsNotExist(err) || !dangling && (err != nil || string(data) != "Manager-owned document") {
			t.Fatalf("migration changed the Manager-owned target: %q, %v", data, err)
		}
	}
}

func TestStatusEnvironment(t *testing.T) {
	bin := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+text+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("node", "printf 'v24.10.0\\n'")
	write("go", "[ \"$1\" = version ] || exit 1\nprintf 'go version go1.27.3 linux/amd64\\n'")
	write("dpkg-query", "printf 'installed\\tgit 1.2.3\\nconfig-files\\tremoved 4.5.6\\n'")
	t.Setenv("PATH", bin)
	value, err := statusEnvironment(context.Background(), bin)
	if err != nil {
		t.Fatal(err)
	}
	got := value.(environmentStatus)
	if got.ManagedBin != bin || got.Versions["node"] != "v24.10.0" || got.Versions["go"] != "go version go1.27.3 linux/amd64" || len(got.Versions) != 2 || got.AptPackages != "git 1.2.3\n" {
		t.Fatalf("unexpected managed environment facts: %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := statusEnvironment(ctx, bin); err == nil {
		t.Fatal("cancelled probe was reported as available")
	}
}
