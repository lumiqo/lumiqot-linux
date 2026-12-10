package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeRegistration(t *testing.T, home, uv string) {
	t.Helper()
	source := []byte("print('workflow')\n")
	dir := filepath.Join(home, ".local", "share", "lumiqot", "script-workflows", "demo")
	r := registration{
		Metadata: Metadata{Name: "demo", Description: "Demo"}, Version: 2, Status: "installed",
		WorkflowID: "wf-" + strings.Repeat("a", 32), Digest: fmt.Sprintf("%x", sha256.Sum256(source)),
		CreatedAt: time.Unix(1, 0).UTC(), StateDir: filepath.Join(dir, "state"), UVPath: uv, UID: os.Getuid(),
		Repository: taskRepository{Name: namespace + "/demo"},
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := create(dir, r, source); err != nil {
		t.Fatal(err)
	}
}

func TestListAndControl(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("workflow commands refuse root")
	}
	home := t.TempDir()
	uv := filepath.Join(home, "uv")
	// The fake uv echoes its arguments and the state directory as JSON.
	script := "#!/bin/sh\ncat >/dev/null\nprintf '{\"args\":\"%s\",\"state\":\"%s\"}' \"$*\" \"$LUMIQOT_WORKFLOW_STATE_DIR\"\n"
	if err := os.WriteFile(uv, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	fakeRegistration(t, home, uv)
	old := serviceState
	serviceState = func(context.Context, string) string { return "active" }
	defer func() { serviceState = old }()

	entries, err := List(context.Background(), home)
	if err != nil || len(entries) != 1 || entries[0].Name != "demo" || entries[0].Service != "active" ||
		entries[0].Unit != "lumiqot-workflow-script-demo.service" {
		t.Fatalf("list: %+v, %v", entries, err)
	}
	out, err := Control(context.Background(), home, "demo", []string{"submit"}, strings.NewReader("{}"))
	if err != nil || !strings.Contains(string(out), "--script workflow.py submit") ||
		!strings.Contains(string(out), "script-workflows/demo/state") {
		t.Fatalf("control: %s, %v", out, err)
	}
	if _, err := Control(context.Background(), home, "missing", []string{"status"}, nil); err == nil ||
		!strings.Contains(err.Error(), "not installed") {
		t.Fatalf("missing workflow: %v", err)
	}
}

func TestLogsFilterByRun(t *testing.T) {
	home := t.TempDir()
	fakeRegistration(t, home, "/bin/true")
	old := journal
	journal = func(_ context.Context, unit string, _ int) ([]byte, error) {
		if unit != "lumiqot-workflow-script-demo.service" {
			t.Fatalf("unit %s", unit)
		}
		return []byte("a root=-1 run=run-1 issue=7\nb root=-2 run=run-2 issue=8\nc root=- run=- issue=-\nd root=-1 run=run-1 issue=9\n"), nil
	}
	defer func() { journal = old }()
	var all, one bytes.Buffer
	if err := Logs(context.Background(), home, "demo", "", 3, &all); err != nil || strings.Count(all.String(), "\n") != 3 {
		t.Fatalf("all: %q, %v", all.String(), err)
	}
	if err := Logs(context.Background(), home, "demo", "run-1", 10, &one); err != nil ||
		one.String() != "a root=-1 run=run-1 issue=7\nd root=-1 run=run-1 issue=9\n" {
		t.Fatalf("run: %q, %v", one.String(), err)
	}
	if err := Logs(context.Background(), home, "demo", "bad", 10, &one); err == nil {
		t.Fatal("invalid run accepted")
	}
}
