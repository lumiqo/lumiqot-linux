package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/lumiqo/lumiqot-linux/internal/hooks"
	"github.com/lumiqo/lumiqot-linux/internal/workflow"
)

//go:embed lumiqot-hooks.service
var hooksUnitFile []byte

const hooksUnit = "lumiqot-hooks.service"

const hooksUsage = `  lumiqot hooks list [--json]                 List commands in ~/.config/lumiqot/hooks.d
  lumiqot hooks run EVENT/NAME [--last]       Run one hook with event JSON from stdin or the latest event
  lumiqot hooks serve                         Run hooks for events (used by the hooks service)
`

// The unit uses Type=notify, so systemd reports it active only after serve is
// ready. Broker connectivity is retried and does not affect readiness.
func hooksReady(_ context.Context, state unitState) (bool, error) {
	if err := verifyServiceExecutable(state.pid, "Hooks", "lumiqot"); err != nil {
		return false, err
	}
	return true, nil
}

func startHooks(ctx context.Context, armBoot bool) error {
	return startSocketUnit(ctx, hooksUnit, hooksUnitFile, hooksReady, armBoot)
}

func hooksCommand(args []string) error {
	root, err := hooks.DefaultRoot()
	if err != nil {
		return err
	}
	switch {
	case len(args) == 1 && (args[0] == "--help" || args[0] == "-h"):
		fmt.Print("Usage:\n" + hooksUsage)
		return nil
	case len(args) == 1 && args[0] == "serve":
		return serveHooks(root)
	case len(args) == 1 && args[0] == "list":
		return listHooks(os.Stdout, root, false)
	case len(args) == 2 && args[0] == "list" && args[1] == "--json":
		return listHooks(os.Stdout, root, true)
	case len(args) == 2 && args[0] == "run":
		return runHook(root, args[1], false)
	case len(args) == 3 && args[0] == "run" && args[2] == "--last":
		return runHook(root, args[1], true)
	}
	return fmt.Errorf("%w: see lumiqot hooks --help", errUsage)
}

func listHooks(out io.Writer, root string, asJSON bool) error {
	found, err := hooks.Scan(root)
	if err != nil {
		return err
	}
	if asJSON {
		if found == nil {
			found = []hooks.Hook{}
		}
		return json.NewEncoder(out).Encode(found)
	}
	if len(found) == 0 {
		_, err := fmt.Fprintf(out, "No hooks in %s\n", root)
		return err
	}
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "EVENT\tNAME\tSTATE")
	for _, h := range found {
		fmt.Fprintf(table, "%s\t%s\t%s\n", h.Event, h.Name, h.State)
	}
	return table.Flush()
}

func hooksConnection() (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	env, err := workflow.NATSEnvironment(filepath.Join(home, ".config", "lumiqot", "worker.json"))
	if err != nil {
		return "", "", err
	}
	var url, token string
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "NATS_URL="); ok {
			url = value
		}
		if value, ok := strings.CutPrefix(entry, "NATS_TOKEN="); ok {
			token = value
		}
	}
	return url, token, nil
}

func runHook(root, id string, last bool) error {
	h, err := hooks.Find(root, id)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var payload []byte
	if last {
		url, token, err := hooksConnection()
		if err != nil {
			return err
		}
		request, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		payload, err = hooks.LastEvent(request, url, token, h)
		if err != nil {
			return err
		}
	} else if payload, err = io.ReadAll(os.Stdin); err != nil {
		return err
	}
	server := hooks.NewServer(root, nil)
	run, cancel := context.WithTimeout(ctx, server.Timeout)
	defer cancel()
	if err := hooks.Exec(run, h, payload, 1, server.Grace, os.Stdout, os.Stderr); err != nil {
		return fmt.Errorf("hook %s: %w", id, err)
	}
	return nil
}

func serveHooks(root string) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	// journald adds its own timestamps.
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Hooks must not be able to write to the service's notification socket.
	socket := os.Getenv("NOTIFY_SOCKET")
	os.Unsetenv("NOTIFY_SOCKET")
	if err := notifySystemd(socket, "READY=1"); err != nil {
		return err
	}
	server := hooks.NewServer(root, hooksConnection)
	server.Status = func(text string) { _ = notifySystemd(socket, "STATUS="+text) }
	server.Run(ctx)
	return nil
}

func notifySystemd(socket, state string) error {
	if socket == "" {
		return nil
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return errors.Join(errors.New("notify systemd"), err)
	}
	defer conn.Close()
	_, err = conn.Write([]byte(state))
	return err
}

// lumiqo-ops files proposals from failed Tasks and Tests. These thin hooks only
// hand the event to its queue; whether proposals are enabled is decided by
// lumiqo-ops from ~/.config/lumiqot/task-proposal.json. The task.finished name
// and marker are the ones earlier releases used, so an event waiting for the old
// hook is delivered to the new script.
const (
	proposalMarker = "# lumiqot-managed-task-proposal-hook"
	opsBinary      = "lumiqo-ops"
	opsService     = "lumiqot-ops.service"
	opsTimer       = "lumiqot-ops.timer"
)

// opsHooks maps an event to the name of its managed hook.
var opsHooks = []struct{ event, name string }{
	{"task.finished", "lumiqot-task-proposal"},
	{"test.finished", "lumiqot-test-proposal"},
}

func opsHookPath(root, event, name string) string { return filepath.Join(root, event, name) }

func opsHookScript(cli, event string) []byte {
	return []byte("#!/bin/sh\n" + proposalMarker + "\nexec " + shellQuote(cli) + " ops event " + event + "\n")
}

// installOpsHooks writes the managed hooks, or removes them when the release
// does not contain lumiqo-ops. A file without the marker is never touched.
func installOpsHooks(root, cli string, present bool, warn io.Writer) error {
	if !present {
		return removeOpsHooks(root)
	}
	var errs []error
	for _, h := range opsHooks {
		path := opsHookPath(root, h.event, h.name)
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0700); err != nil {
			errs = append(errs, err)
			continue
		}
		managed, err := isManagedHook(path, proposalMarker)
		if err == nil && !managed {
			fmt.Fprintf(warn, "keeping user-installed %s\n", path)
			continue
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		script := opsHookScript(cli, h.event)
		if managed {
			if data, err := os.ReadFile(path); err == nil && string(data) == string(script) {
				errs = append(errs, os.Chmod(path, 0755))
				continue
			}
		}
		errs = append(errs, writeExecutable(dir, path, script))
	}
	return errors.Join(errs...)
}

func removeOpsHooks(root string) error {
	var errs []error
	for _, h := range opsHooks {
		path := opsHookPath(root, h.event, h.name)
		managed, err := isManagedHook(path, proposalMarker)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !managed {
			errs = append(errs, err)
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
