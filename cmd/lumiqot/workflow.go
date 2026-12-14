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

const workflowUsage = `  lumiqot workflow submit [--input JSON] < workflow.py
  lumiqot workflow install < workflow.py
  lumiqot workflow uninstall NAME
  lumiqot workflow run NAME < input.json
  lumiqot workflow list [--json]
  lumiqot workflow status NAME [--run ID] [--json]
  lumiqot workflow trace NAME --run ID [--json]
  lumiqot workflow logs NAME [--run ID] [--lines N]
`

const workflowRunHelp = `
submit installs or updates the script from stdin like install, then queues a run without a
root Issue and prints {"workflow","revision","commit_sha","run_id","state"} as JSON. The run
input defaults to JSON null; --input JSON gives it explicitly. No run starts if the
installation or update fails. Installing or submitting a script under an existing name
reuses its repository and keeps history, artifacts and runs. Changed source or dependencies
make a new revision (a Git commit); identical content makes none. A change of revision is
rejected while the workflow has unfinished runs; resubmitting the same revision is allowed.
Every run is bound to the revision and dependency lock it was submitted with.

run reads one JSON value from stdin, queues a new run and prints its durable run ID
without waiting for completion. The value is passed unchanged to the script's @workflow
function (run starts a new run of the saved workflow). status shows the latest run (or --run ID): its state, known child tasks and their
states, and the result or error. trace shows the execution trace for the specified run.
list shows installed workflows. Use --json for machine-readable list, status, and trace
output. logs prints the service journal, optionally
limited to one run. Scripts installed with an SDK older than direct runs are upgraded by
installing or submitting a changed script under the same name.
`

func workflowCommand(args []string) error {
	if len(args) == 0 || slices.Contains(args, "--help") || slices.Contains(args, "-h") || slices.Equal(args, []string{"help"}) {
		fmt.Print("Usage:\n" + workflowUsage + "\nInstall a trusted Python script from stdin with PEP 723 and lumiqot metadata.\n" + workflowRunHelp)
		return nil
	}
	switch args[0] {
	case "run", "list", "status", "trace", "logs":
		return workflowManage(args)
	}
	submit := len(args) > 0 && args[0] == "submit"
	var input []byte = []byte("null")
	if submit {
		switch {
		case len(args) == 1:
		case len(args) == 3 && args[1] == "--input":
			input = []byte(args[2])
		default:
			return fmt.Errorf("%w: see lumiqot workflow --help", errUsage)
		}
	}
	install := slices.Equal(args, []string{"install"}) || submit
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
	if submit {
		result, err := installer.Submit(ctx, source, input)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	result, err := installer.Install(ctx, source)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
