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
			"environment": json.RawMessage(`{"state":"available","value":{"managedBin":"/fixture/bin","versions":{"uv":"uv 0.13.9"},"languages":[{"id":"node","name":"JavaScript / TypeScript (Node.js)","state":"installed","version":"v24.10.0","path":"/fixture/bin/node","source":"manager","installations":[]}],"policy":{"nodeMajor":24,"goMajor":1,"minimumReleaseAgeDays":7},"inventoryError":"","commands":[{"name":"git","path":"/usr/bin/git"},{"name":"fd","path":"/usr/bin/fdfind"},{"name":"docker","path":""}],"aptPackages":"git 1.2.3\n"}}`),
		},
	}}
	if err := updateEnvironment(home, status); err != nil {
		t.Fatal(err)
	}
	got := read(output)
	for _, want := range []string{"# Lumiqot environment", "Current version: `v24.10.0`", "Node.js 24.x", "at least 7 days ago", "uv: uv 0.13.9", "On PATH: `git`, `fd`.", "Not found: `docker`.", "dpkg -s PACKAGE"} {
		if !strings.Contains(got, want) {
			t.Fatalf("rendered document missing %q: %s", want, got)
		}
	}
	if !strings.HasPrefix(got, "# Lumiqot environment\n") {
		t.Fatalf("rendered document does not start with its heading: %q", got[:min(len(got), 40)])
	}
	if strings.Contains(got, "git 1.2.3") || strings.Contains(got, "apt packages") {
		t.Fatal("rendered document still lists apt packages")
	}
	if strings.Count(got, "7 days ago") != 1 {
		t.Fatalf("release policy should be stated once: %s", got)
	}
	if strings.Contains(got, "LUMIQOT-AUTO-UPDATE") {
		t.Fatal("template marker leaked into the rendered document")
	}
	if strings.Contains(got, "python-analysis") {
		t.Fatal("rendered document advertises the retired analysis environment")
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
	write("{{ .home }} {{ .schemaVersion }} {{ .components.environment.value.versions.uv }}")
	if err := installEnvironmentTemplate(home); err != nil {
		t.Fatal(err)
	}
	if err := updateEnvironment(home, status); err != nil || read(output) != home+" 1 uv 0.13.9" {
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
		{"environment": json.RawMessage(`{"state":"available","value":{"managedBin":"/missing","versions":{},"languages":[],"policy":null,"inventoryError":"","aptPackages":""}}`)},
	} {
		home := t.TempDir()
		if err := updateEnvironment(home, statusHistory{SchemaVersion: 1, statusSnapshot: statusSnapshot{Components: components}}); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(home, ".local", "share", "lumiqot", "docs", "ENVIRONMENT.md"))
		if err != nil || !strings.Contains(string(data), "Shared tool version information is unavailable.") || !strings.Contains(string(data), "command -v CMD") || strings.Contains(string(data), "On PATH:") {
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
	t.Setenv("HOME", t.TempDir())
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+text+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("node", "printf 'v24.10.0\\n'")
	write("go", "[ \"$1\" = version ] || exit 1\nprintf 'go version go1.27.3 linux/amd64\\n'")
	write("dpkg-query", "printf 'installed\\tgit 1.2.3\\nconfig-files\\tremoved 4.5.6\\n'")
	write("fdfind", "exit 0")
	t.Setenv("PATH", bin)
	value, err := statusEnvironment(context.Background(), bin)
	if err != nil {
		t.Fatal(err)
	}
	got := value.(environmentStatus)
	if got.ManagedBin != bin || got.Languages[1].Version != "v24.10.0" || got.Languages[2].Version != "go version go1.27.3 linux/amd64" || got.Languages[2].Source != "manager" || got.Languages[6].State != "missing" || got.AptPackages != "git 1.2.3\n" || len(got.Commands) != len(commonCommands) || got.Commands[0].Name != "git" || got.Commands[0].Path != "" || got.Commands[6].Name != "fd" || got.Commands[6].Path != filepath.Join(bin, "fdfind") {
		t.Fatalf("unexpected managed environment facts: %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := statusEnvironment(ctx, bin); err == nil {
		t.Fatal("cancelled probe was reported as available")
	}
}

func TestRuntimeInventoryAndProbeFailures(t *testing.T) {
	bin := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("mise", `case "$1" in
ls) printf '{"dotnet":[{"version":"10.0.100","install_path":"/user/mise/dotnet/10.0.100","installed":true}]}' ;;
*) printf 'mise fixture\n' ;;
esac`)
	write("java", `[ "$1" = -version ] || exit 1
[ "$PWD" = / ] && [ "$MISE_AUTO_INSTALL" = 0 ] && [ "$GOTOOLCHAIN" = local ] || exit 2
printf 'openjdk version "1.8.0"\n' >&2`)
	write("ruby", "exit 42")
	if err := os.WriteFile(filepath.Join(filepath.Dir(bin), "runtime-policy.json"), []byte(`{"nodeMajor":26,"goMajor":1,"minimumReleaseAgeDays":9}`), 0600); err != nil {
		t.Fatal(err)
	}
	read := func() environmentStatus {
		t.Helper()
		value, err := statusEnvironment(context.Background(), bin)
		if err != nil {
			t.Fatal(err)
		}
		return value.(environmentStatus)
	}
	got := read()
	if got.InventoryError != "" || got.Policy == nil || got.Policy.NodeMajor != 26 || got.Policy.MinimumReleaseAgeDays != 9 || got.Languages[4].State != "installed" || got.Languages[4].Version != `openjdk version "1.8.0"` || got.Languages[5].State != "not-selected" || got.Languages[5].Installations[0].Version != "10.0.100" || got.Languages[6].State != "error" {
		t.Fatalf("unexpected inventory or probe states: %+v", got)
	}
	write("mise", "printf 'not JSON\\n'")
	got = read()
	if got.InventoryError == "" || got.Languages[1].State != "unknown" || got.Languages[6].State != "error" {
		t.Fatalf("failed inventory was confused with absent runtimes: %+v", got)
	}
}

func TestRuntimeGuidanceByStateAndOwner(t *testing.T) {
	for _, tc := range []struct {
		name, id, state, source, want, absent string
	}{
		{"managed", "go", "installed", "manager", "Manager controls this shared installation", "### Not detected"},
		{"missing", "ruby", "missing", "", "### Not detected\n\nUnless the user or project specifies another method, install these with the\ncommand shown and record the selected version in the project. Install rustup\nfrom `https://rustup.rs` first if it is missing.\n\n- Fixture runtime: `mise use ruby@VERSION`\n", "### Fixture runtime"},
		{"unselected", "dotnet", "not-selected", "mise", "no executable is currently selected", "### Not detected"},
		{"broken", "java", "error", "external", "version check failed", "### Not detected"},
		{"unknown", "node", "unknown", "", "installed-version inventory failed", "### Not detected"},
		{"external", "go", "installed", "external", "installer could not be identified", "Manager controls this shared installation"},
		{"mise rust", "rust", "installed", "mise", "mise use rust@VERSION", "rustup toolchain install"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			component, err := json.Marshal(statusComponent{State: "available", Value: environmentStatus{
				Versions:  map[string]string{},
				Languages: []languageStatus{{ID: tc.id, Name: "Fixture runtime", State: tc.state, Source: tc.source, Version: "1.2.3", Path: "/fixture/runtime"}},
			}})
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			if err := updateEnvironment(home, statusHistory{SchemaVersion: 1, statusSnapshot: statusSnapshot{Components: map[string]json.RawMessage{"environment": component}}}); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(home, ".local", "share", "lumiqot", "docs", "ENVIRONMENT.md"))
			if err != nil || !strings.Contains(string(data), tc.want) || strings.Contains(string(data), tc.absent) {
				t.Fatalf("incorrect guidance: %s (%v)", data, err)
			}
		})
	}
}

func TestRuntimeSource(t *testing.T) {
	root := t.TempDir()
	managed := filepath.Join(root, "managed-go")
	if err := os.WriteFile(managed, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "go")
	if err := os.Symlink(managed, alias); err != nil {
		t.Fatal(err)
	}
	if got := runtimeSource(alias, managed, nil); got != "manager" {
		t.Fatalf("Manager symlink source = %q", got)
	}
	userBin := filepath.Join(root, "user-install", "bin", "go")
	if got := runtimeSource(userBin, managed, []runtimeInstallation{{Path: filepath.Join(root, "user-install")}}); got != "mise" {
		t.Fatalf("user mise installation source = %q", got)
	}
	if got := runtimeSource(filepath.Join(root, ".cargo", "bin", "rustc"), managed, nil); got != "rustup" {
		t.Fatalf("rustup source = %q", got)
	}
}
