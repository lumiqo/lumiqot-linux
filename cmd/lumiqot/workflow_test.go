package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWorkflowProcess(t *testing.T) {
	if separator := slices.Index(os.Args, "--"); separator >= 0 {
		os.Args = append(os.Args[:1], os.Args[separator+1:]...)
		main()
		os.Exit(0)
	}
}

func TestWorkflowCLI(t *testing.T) {
	home := t.TempDir()
	command := func(args ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestWorkflowProcess$", "--", "workflow"}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home)
		return cmd
	}
	if out, err := command("--help").CombinedOutput(); err != nil ||
		!strings.Contains(string(out), ".lumiqo/workflow.yaml") || !strings.Contains(string(out), "--resume") ||
		!strings.Contains(string(out), "--provider github|gitea") ||
		!strings.Contains(string(out), "~/.local/share/lumiqot/workflows/w1/installation.yaml") {
		t.Fatalf("help: %q, %v", out, err)
	}
	if out, err := command("list", "--json").Output(); err != nil || string(out) != "[]\n" {
		t.Fatalf("empty list: %q, %v", out, err)
	}
	for _, args := range [][]string{
		{"install"},
		{"install", "--resume="},
		{"install", "--resume", "ab", "--provider", "github"},
		{"install", "--provider", "other", "owner/repo"},
		{"install", "owner/repo", "--provider="},
		{"install", "--resume", "ab", "--id", "ab"},
		{"install", "owner/repo", "--resume", "ab"},
		{"install", "owner/repo", "--param", "key=one", "--param", "key=two"},
		{"install", "owner/repo", "--id="},
		{"info"},
		{"uninstall", "ab", "--json"},
	} {
		out, err := command(args...).Output()
		exit, ok := err.(*exec.ExitError)
		if !ok || exit.ExitCode() != 2 || len(out) != 0 {
			t.Errorf("%v: stdout=%q, err=%v", args, out, err)
		}
	}
	dir := filepath.Join(home, ".local", "share", "lumiqot", "workflows", "pd")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "installation.yaml"), []byte(`version: 1
id: pd
status: installed
source: lumiqo/workflow
revision: 0123456789abcdef0123456789abcdef01234567
uid: 1000
ownership: 0123456789abcdef0123456789abcdef
home: `+home+"\nstate_directory: "+filepath.Join(dir, "state")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := command("info", "PD", "--json").Output()
	var info struct {
		ID, Status     string
		SourceProvider string `json:"source_provider"`
	}
	if err != nil || json.Unmarshal(out, &info) != nil || info.ID != "pd" || info.Status != "installed" || info.SourceProvider != "github" {
		t.Fatalf("info: %q, %v", out, err)
	}
	if out, err := command("list").Output(); err != nil || string(out) != "pd\tinstalled\tlumiqo/workflow\n" {
		t.Fatalf("list: %q, %v", out, err)
	}
}
