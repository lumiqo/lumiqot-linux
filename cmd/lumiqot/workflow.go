package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/lumiqo/lumiqot-linux/internal/workflow"
)

const workflowUsage = `  lumiqot workflow install < workflow.py
  lumiqot workflow uninstall NAME
  lumiqot workflow run NAME < input.json
  lumiqot workflow list [--json]
  lumiqot workflow status NAME [--run ID] [--json]
  lumiqot workflow logs NAME [--run ID] [--lines N]
`

const workflowRunHelp = `
run reads one JSON value from stdin, queues a new run and prints its durable run ID
without waiting for completion. The value is passed unchanged to the script's @workflow
function. status shows the latest run (or --run ID): its state, known child tasks and their
states, and the result or error. list shows installed workflows. Use --json for
machine-readable list and status output. logs prints the service journal, optionally
limited to one run. Scripts installed with an SDK older than direct runs must be reinstalled
under a new name.
`

func workflowCommand(args []string) error {
	if len(args) == 0 || slices.Contains(args, "--help") || slices.Contains(args, "-h") || slices.Equal(args, []string{"help"}) {
		fmt.Print("Usage:\n" + workflowUsage + "\nInstall a trusted Python script from stdin with PEP 723 and lumiqot metadata.\n" + workflowRunHelp)
		return nil
	}
	switch args[0] {
	case "run", "list", "status", "logs":
		return workflowManage(args)
	}
	install := slices.Equal(args, []string{"install"})
	uninstall := len(args) == 2 && args[0] == "uninstall" && args[1] != "" && args[1][0] != '-'
	run := len(args) == 2 && args[0] == "run-registered"
	if !install && !uninstall && !run {
		return fmt.Errorf("%w: see lumiqot workflow --help", errUsage)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if run {
		return workflow.RunRegistered(home, args[1])
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return err
	}
	// Keep managed services on the distribution's current release across upgrades.
	const current = "/opt/lumiqo/distribution/current/bin/lumiqot"
	if target, err := filepath.EvalSymlinks(current); err == nil && target == executable {
		executable = current
	}
	worker := filepath.Join(filepath.Dir(executable), "..", "libexec", "lumiqot", "lumiqo-worker")
	installer, err := workflow.New(home, executable, worker, filepath.Join(home, ".config", "lumiqot", "worker.json"))
	if err != nil {
		return err
	}
	installer.Timings = os.Stderr
	var source []byte
	if install {
		source, err = io.ReadAll(io.LimitReader(os.Stdin, workflow.MaxSourceSize+1))
		if err != nil {
			return err
		}
	}
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(signals, 10*time.Minute)
	defer cancel()
	if uninstall {
		return installer.Uninstall(ctx, args[1])
	}
	result, err := installer.Install(ctx, source)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
