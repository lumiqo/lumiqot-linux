package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"
)

func issueStatus(args []string) error {
	mode := "issue-status"
	switch {
	case slices.Equal(args, []string{"--help"}), slices.Equal(args, []string{"-h"}):
		fmt.Print(issueHelp)
		return nil
	case len(args) == 2 && slices.Contains(args, "--all") && slices.Contains(args, "--json"):
	case len(args) == 2 && slices.Contains(args, "--watch") && slices.Contains(args, "--jsonl"):
		mode += "-watch"
	default:
		return fmt.Errorf("%w: expected --all --json or --watch --jsonl", errUsage)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	worker, err := installedCLIPath("..", "libexec", "lumiqot", "lumiqo-worker")
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	cmd := exec.CommandContext(ctx, worker, "-mode", mode, "-config", filepath.Join(home, ".config", "lumiqot", "worker.json"))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	// An idle watch never writes to a disconnected pipe, so SIGPIPE alone
	// cannot tell us when the Host has stopped reading.
	go cancelOnDisconnect(ctx, stop, int32(os.Stdout.Fd()))
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("Worker %s failed (check that Worker is installed, updated and initialized): %w", mode, err)
	}
	return nil
}

func cancelOnDisconnect(ctx context.Context, cancel context.CancelFunc, fd int32) {
	fds := []unix.PollFd{{Fd: fd}}
	for ctx.Err() == nil {
		n, err := unix.Poll(fds, 250)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n > 0 {
			cancel()
			return
		}
	}
}
