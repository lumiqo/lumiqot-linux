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
		!strings.Contains(string(out), "install < workflow.py") || !strings.Contains(string(out), "PEP 723") {
		t.Fatalf("help: %q, %v", out, err)
	}
	for _, args := range [][]string{
		{"install", "owner/repo"}, {"install", "--resume", "demo"},
		{"list"}, {"info"}, {"uninstall"}, {"uninstall", "demo", "--json"},
	} {
		out, err := command(args...).Output()
		exit, ok := err.(*exec.ExitError)
		if !ok || exit.ExitCode() != 2 || len(out) != 0 {
			t.Errorf("%v: stdout=%q, err=%v", args, out, err)
		}
	}
	cmd := command("install")
	cmd.Stdin = strings.NewReader("print('must not execute')\n")
	out, err := cmd.Output()
	exit, ok := err.(*exec.ExitError)
	if !ok || len(out) != 0 || !strings.Contains(string(exit.Stderr), "missing PEP 723") {
		t.Fatalf("invalid stdin: stdout=%q, err=%v", out, err)
	}
}
