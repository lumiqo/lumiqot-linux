package workflow

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type archiveFile struct {
	name, contents string
	kind           byte
	mode           int64
}

func archive(t *testing.T, files ...archiveFile) []byte {
	t.Helper()
	var output bytes.Buffer
	gz := gzip.NewWriter(&output)
	tarball := tar.NewWriter(gz)
	for _, file := range files {
		header := &tar.Header{Name: file.name, Mode: file.mode, Typeflag: file.kind, Size: int64(len(file.contents))}
		if file.kind == tar.TypeSymlink || file.kind == tar.TypeLink {
			header.Linkname = "../../outside"
		}
		if err := tarball.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tarball.Write([]byte(file.contents)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarball.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestGitHubPackageCLI(t *testing.T) {
	dir := t.TempDir()
	source := "lumiqo/example"
	revision := strings.Repeat("a", 40)
	tarPath := filepath.Join(dir, "package.tgz")
	if err := os.WriteFile(tarPath, archive(t,
		archiveFile{"example-sha/.lumiqo/workflow.yaml", "version: 1\nname: example\n", tar.TypeReg, 0644},
		archiveFile{"example-sha/scripts/start", "program", tar.TypeReg, 0755},
	), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("TEST_ARCHIVE", tarPath)
	script := `#!/bin/sh
case "$*" in
  "api --hostname github.com repos/lumiqo/example/commits/feature%2Ftest"|"api --hostname github.com repos/lumiqo/example/commits/HEAD") printf '{"sha":"` + revision + `"}';;
  "api --hostname github.com repos/lumiqo/example/tarball/` + revision + `") cat "$TEST_ARCHIVE";;
  *) exit 19;;
esac
`
	writeFile(t, filepath.Join(dir, "gh"), script, 0755)
	for _, ref := range []string{"", "feature/test"} {
		got, err := resolveRevision(t.Context(), source, ref)
		if err != nil || got != revision {
			t.Fatalf("resolveRevision(%q) = %q, %v", ref, got, err)
		}
	}
	dest := t.TempDir()
	if err := downloadPackage(t.Context(), source, revision, dest); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dest, "scripts/start")); err != nil || info.Mode().Perm() != 0755 {
		t.Fatalf("executable info: %v, %v", info, err)
	}
}

func TestArchiveRejectsUnsafeEntries(t *testing.T) {
	for _, bad := range []archiveFile{
		{"root/../outside", "escape", tar.TypeReg, 0644},
		{"/root/absolute", "escape", tar.TypeReg, 0644},
		{"root/.Git/config", "escape", tar.TypeReg, 0644},
		{"root/link", "", tar.TypeSymlink, 0777},
		{"root/hardlink", "", tar.TypeLink, 0777},
		{"other/extra", "second root", tar.TypeReg, 0644},
		{"root/file", "duplicate", tar.TypeReg, 0644},
	} {
		t.Run(bad.name, func(t *testing.T) {
			data := archive(t, archiveFile{"root/file", "valid", tar.TypeReg, 0644}, bad)
			if err := extractPackage(bytes.NewReader(data), t.TempDir()); err == nil {
				t.Fatal("accepted unsafe archive")
			}
		})
	}
}

func TestManifestValidation(t *testing.T) {
	const base = `version: 1
name: demo
parameters:
  target:
    required: true
  mode:
    default: weekly
repositories:
  tasks:
    template: tasks
services:
  - name: poll
    command: [node, "argument with spaces", "$HOME", ";", ""]
`
	program := t.TempDir()
	if err := os.Mkdir(filepath.Join(program, "tasks"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(program, ".lumiqo/workflow.yaml")
	writeFile(t, file, base, 0600)
	for _, params := range []map[string]string{nil, {"target": ""}, {"target": "owner/repo", "unknown": "x"}} {
		if _, _, err := readManifest(program, params); err == nil {
			t.Fatalf("accepted invalid parameters %v", params)
		}
	}
	params := map[string]string{"target": "arbitrary/existing-repo"}
	m, effective, err := readManifest(program, params)
	if err != nil || effective["mode"] != "weekly" || effective["target"] != params["target"] || m.Services[0].Command[3] != ";" {
		t.Fatalf("manifest = %+v, %v, %v", m, effective, err)
	}
	for label, bad := range map[string]string{
		"version":           strings.Replace(base, "version: 1", "version: 2", 1),
		"version type":      strings.Replace(base, "version: 1", "version: 1.0", 1),
		"boolean type":      strings.Replace(base, "required: true", "required: 'yes'", 1),
		"default type":      strings.Replace(base, "default: weekly", "default: 8", 1),
		"unknown":           base + "other: true\n",
		"duplicate":         base + "version: 1\n",
		"duplicate service": base + "  - name: poll\n    command: [node]\n",
		"bad suffix":        strings.Replace(base, "  tasks:", "  A/B:", 1),
		"escape":            strings.Replace(base, "template: tasks", "template: ../outside", 1),
		"command scalar":    strings.Replace(base, "command: [node, \"argument with spaces\", \"$HOME\", \";\", \"\"]", "command: 'node app.js'", 1),
		"command type":      base + "setup: [[true]]\n",
		"relative escape":   base + "setup: [[../run]]\n",
		"extra document":    base + "---\nversion: 1\n",
	} {
		t.Run(label, func(t *testing.T) {
			writeFile(t, file, bad, 0600)
			if _, _, err := readManifest(program, params); err == nil {
				t.Fatal("accepted invalid manifest")
			}
		})
	}
}

func TestInitialCommitPreservesTemplateBytes(t *testing.T) {
	dir, template := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(template, ".gitignore"), "AGENTS.md\n", 0644)
	writeFile(t, filepath.Join(template, ".gitattributes"), "*.md text eol=lf\n", 0644)
	writeFile(t, filepath.Join(template, "AGENTS.md"), "agent\r\n", 0644)
	writeFile(t, filepath.Join(template, ".lumiqo/artifacts.yaml"), "version: 1\n", 0644)
	writeFile(t, filepath.Join(template, "start"), "#!/bin/sh\n", 0755)
	now := time.Now()
	first, err := initialCommit(t.Context(), dir, template, "workflow/w1-test", now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := initialCommit(t.Context(), t.TempDir(), template, "workflow/w1-test", now)
	if err != nil || first != second {
		t.Fatalf("commit retry = %s, %s, %v", first, second, err)
	}
	run := func(args ...string) string {
		t.Helper()
		got, err := git(context.Background(), dir, nil, args...)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := run("rev-list", "--parents", first); got != first+"\n" {
		t.Fatalf("initial commit has parents: %q", got)
	}
	if got := run("show", first+":AGENTS.md"); got != "agent\r\n" {
		t.Fatalf("template bytes changed: %q", got)
	}
	if got := run("ls-tree", "-r", first); !strings.Contains(got, "\t.lumiqo/artifacts.yaml\n") ||
		!strings.Contains(got, "100755 blob") || !strings.Contains(got, "\t.gitignore\n") {
		t.Fatalf("wrong committed files: %s", got)
	}
}

func TestSystemdRendering(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "home % \"quoted\"")
	cfg := &Installation{ID: "pd", UID: 1000, Home: dir, StateDirectory: filepath.Join(dir, "state"), Ownership: strings.Repeat("a", 32)}
	argv := []literal{"printf", "%s", "$HOME", ";", "", "line\n[Service]", `back\slash"quote`, "スペース 空白"}
	executable := filepath.Join(dir, "program", "start here=1")
	writeFile(t, executable, "#!/bin/sh\n", 0755)
	unit := renderUnit(cfg, dir, "lumiqot-workflow-pd-service.service", executable, argv)
	for _, want := range []string{
		"User=1000", "Wants=docker.service", "After=docker.service lumiqo-nats.service", "EnvironmentFile=/etc/lumiqo/nats/clients/1000.env", "Restart=on-failure",
		`WorkingDirectory=` + strings.ReplaceAll(dir, "%", "%%") + `/program`,
		`ExecStart=:/usr/bin/nice -n 0 -- ` + unitQuote(executable) + ` "%%s" "$HOME" \; "" "line\x0a[Service]" "back\\slash\"quote" "スペース 空白"`,
		`LUMIQOT_WORKFLOW_CONFIG=`, `LUMIQOT_WORKFLOW_STATE_DIR=`,
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("missing %q in:\n%s", want, unit)
		}
	}
	if analyze, err := exec.LookPath("systemd-analyze"); err == nil {
		file := filepath.Join(t.TempDir(), "lumiqot-workflow-pd-service.service")
		writeFile(t, file, unit, 0644)
		if out, err := exec.CommandContext(t.Context(), analyze, "verify", "--man=no", file).CombinedOutput(); err != nil || strings.Contains(string(out), file+":") {
			t.Fatalf("systemd rejected unit: %v\n%s", err, out)
		}
	}
}

func writeFile(t *testing.T, file, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}
