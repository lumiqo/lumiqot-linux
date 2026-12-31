package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

//go:embed lumiqot-pwa.service
var pwaUnitFile []byte

const (
	pwaUnit   = "lumiqot-pwa.service"
	pwaBinary = "../libexec/lumiqot/lumiqot-pwa"
)

// pwaReady checks the local socket only. The PWA also runs before it has a
// public origin and a Gateway route, and then just collects notifications.
func pwaReady(ctx context.Context, state unitState) (bool, error) {
	if err := verifyServiceExecutable(state.pid, "PWA", pwaBinary); err != nil {
		return false, err
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(dir) {
		return false, errors.New("XDG_RUNTIME_DIR must be absolute")
	}
	dialer := net.Dialer{Timeout: 500 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "unix", filepath.Join(dir, "lumiqot-pwa", "http.sock"))
	if err != nil {
		return false, err
	}
	return true, conn.Close()
}

func startPWA(ctx context.Context, armBoot bool) error {
	if err := migrateManualPWA(ctx, os.Stderr); err != nil {
		return fmt.Errorf("migrate the manually installed PWA: %w", err)
	}
	return startSocketUnit(ctx, pwaUnit, pwaUnitFile, pwaReady, armBoot)
}

// migrateManualPWA hands a hand-installed PWA (README of lumiqot-pwa) over to
// the package. The database with the origin, keys, subscriptions and history
// stays in ~/.local/state/lumiqot-pwa. The old ~/.local/bin/lumiqot-pwa would
// shadow the packaged command, so it moves to the backup too.
func migrateManualPWA(ctx context.Context, log io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	backup, err := retireManualUnit(ctx, home, "pwa", pwaUnit)
	if err != nil || backup == "" {
		return err
	}
	command := filepath.Join(home, ".local/bin/lumiqot-pwa")
	if info, err := os.Lstat(command); err == nil && info.Mode().IsRegular() {
		if err := os.Rename(command, filepath.Join(backup, "lumiqot-pwa")); err != nil {
			return err
		}
		if err := os.Symlink(packageRoot+"/current/libexec/lumiqot/lumiqot-pwa", command); err != nil {
			return err
		}
	}
	fmt.Fprintf(log, "lumiqot: the PWA is now managed by the Lumiqot package (service \"pwa\").\n"+
		"  The manually installed %s was stopped and replaced; a copy is in %s.\n", pwaUnit, backup)
	return nil
}
