package main

import (
	"os"
	"os/exec"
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
		!strings.Contains(string(out), "install < workflow.py") || !strings.Contains(string(out), "PEP 723") ||
		!strings.Contains(string(out), "workflow trace NAME --run ID [--json]") ||
		!strings.Contains(string(out), "workflow force-stop NAME (--run ID | --all)") {
		t.Fatalf("help: %q, %v", out, err)
	}
	for _, args := range [][]string{
		{"submit", "--input"}, {"submit", "extra"}, {"submit", "--input", "1", "x"},
		{"install", "owner/repo"}, {"install", "--resume", "demo"},
		{"trace", "demo"}, {"trace", "--run", "run-1"}, {"trace", "demo", "--run"},
		{"trace", "demo", "--run", "7"}, {"trace", "demo", "--run", "run-1", "--run", "run-2"},
		{"trace", "demo", "--run", "run-1", "--lines", "5"},
		{"force-stop", "demo"}, {"force-stop", "--all"}, {"force-stop", "demo", "--run", "run-1", "--all"},
		{"force-stop", "demo", "--all", "--reason", "a\nb"}, {"force-stop", "demo", "--all", "--reason"},
		{"force-stop", "demo", "--run", "7"}, {"force-stop", "demo", "--all", "--lines", "5"},
		{"info"}, {"run"}, {"status"}, {"logs", "demo", "--lines", "0"}, {"list", "demo"}, {"uninstall"}, {"uninstall", "demo", "--json"},
	} {
		out, err := command(args...).Output()
		exit, ok := err.(*exec.ExitError)
		if !ok || exit.ExitCode() != 2 || len(out) != 0 {
			t.Errorf("%v: stdout=%q, err=%v", args, out, err)
		}
	}
	cmd := command("submit", "--input", "{}")
	cmd.Stdin = strings.NewReader("print('must not execute')\n")
	if out, err := cmd.Output(); err == nil || len(out) != 0 {
		t.Fatalf("submit of invalid script: stdout=%q, err=%v", out, err)
	}
	cmd = command("install")
	cmd.Stdin = strings.NewReader("print('must not execute')\n")
	out, err := cmd.Output()
	exit, ok := err.(*exec.ExitError)
	if !ok || len(out) != 0 || !strings.Contains(string(exit.Stderr), "missing PEP 723") {
		t.Fatalf("invalid stdin: stdout=%q, err=%v", out, err)
	}
}

func TestParseManage(t *testing.T) {
	good := []struct {
		command string
		args    []string
	}{
		{"run", []string{"demo"}}, {"list", []string{"--json"}}, {"status", []string{"demo", "--run", "run-2", "--json"}},
		{"status", []string{"--json", "demo"}}, {"logs", []string{"demo", "--lines", "5", "--run", "issue-9"}},
		{"force-stop", []string{"demo", "--run", "run-1"}}, {"force-stop", []string{"--all", "demo", "--children", "--json"}},
	}
	for _, c := range good {
		if _, err := parseManage(c.command, c.args); err != nil {
			t.Errorf("%s %v: %v", c.command, c.args, err)
		}
	}
	bad := []struct {
		command string
		args    []string
	}{
		{"run", nil}, {"run", []string{"demo", "--json"}}, {"list", []string{"demo"}},
		{"status", []string{"demo", "--run", "7"}}, {"logs", []string{"demo", "--lines", "x"}},
		{"status", []string{"a", "b"}}, {"logs", []string{"demo", "--json"}},
		{"force-stop", []string{"demo"}}, {"force-stop", []string{"demo", "--run", "run-1", "--all"}},
		{"force-stop", []string{"demo", "--all", "--all"}}, {"force-stop", []string{"demo", "--all", "--reason", " "}},
		{"force-stop", []string{"demo", "--all", "--reason", strings.Repeat("x", 201)}},
		{"status", []string{"demo", "--children"}}, {"status", []string{"demo", "--all"}},
	}
	for _, c := range bad {
		if _, err := parseManage(c.command, c.args); err == nil {
			t.Errorf("%s %v accepted", c.command, c.args)
		}
	}
}

func TestWorkflowControlArgs(t *testing.T) {
	for _, tc := range []struct {
		cli, sdk string
	}{
		{"trace demo --run run-2", "trace --run run-2"},
		{"trace demo --run run-2 --json", "trace --run run-2 --json"},
		{"status demo --run run-2 --json", "status --run run-2"},
		{"status demo", "status"},
		{"force-stop demo --run run-2", "cancel --run run-2"},
		{"force-stop demo --all --children --json", "cancel --all --children"},
	} {
		args := strings.Fields(tc.cli)
		opts, err := parseManage(args[0], args[1:])
		if err != nil {
			t.Fatalf("%s: %v", tc.cli, err)
		}
		if got := opts.controlArgs(args[0]); opts.name != "demo" || !slices.Equal(got, strings.Fields(tc.sdk)) {
			t.Errorf("%s: workflow %q, SDK args %q, want demo and %q", tc.cli, opts.name, got, tc.sdk)
		}
	}
}

func TestForceStopReasonArgs(t *testing.T) {
	opts, err := parseManage("force-stop", []string{"demo", "--run", "run-3", "--reason", " runaway loop "})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"cancel", "--run", "run-3", "--reason", "runaway loop"}
	if got := opts.controlArgs("force-stop"); !slices.Equal(got, want) {
		t.Errorf("SDK args %q, want %q", got, want)
	}
}
