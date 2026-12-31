package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/lumiqo/lumiqot-linux/internal/board"
)

//go:embed lumiqot-board-sync.service
var boardSyncServiceFile []byte

//go:embed lumiqot-board-sync.timer
var boardSyncTimerFile []byte

const (
	boardSyncService = "lumiqot-board-sync.service"
	boardSyncTimer   = "lumiqot-board-sync.timer"
	boardUsage       = `  lumiqot board sync                          Link references and sort new sessions when due (run by lumiqot-board-sync.timer)
  lumiqot board refresh [--status]            Start a full Board review in the background, or show the latest one, as JSON
  lumiqot board {enable|disable}              Turn the Board timer on or off
`
)

// boardSyncPreference stores the choice like those of the services. The timer
// is no managed service: it has no process whose health could be reported.
var boardSyncPreference = managedService{name: "board-sync", defaultEnabled: true}

func boardCommand(args []string) error {
	switch {
	case slices.Equal(args, []string{"--help"}), slices.Equal(args, []string{"-h"}):
		fmt.Print("Usage:\n" + boardUsage)
		return nil
	case slices.Equal(args, []string{"enable"}), slices.Equal(args, []string{"disable"}):
		if err := boardSyncPreference.setEnabled(args[0] == "enable"); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return convergeBoardSync(ctx)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	sessiondex, err := installedCLIPath("../libexec/lumiqot/sessiondex")
	if err != nil {
		return err
	}
	runner, err := installedCLIPath("../libexec/lumiqot/lumiqo-runner")
	if err != nil {
		return err
	}
	syncer := board.New(home, sessiondex, runner)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var status board.Status
	switch {
	case slices.Equal(args, []string{"sync"}):
		return syncer.Tick(ctx)
	case slices.Equal(args, []string{"refresh", "--worker"}): // started by refresh
		return syncer.Work(ctx)
	case slices.Equal(args, []string{"refresh", "--status"}):
		status, err = syncer.Status()
	case slices.Equal(args, []string{"refresh"}):
		self, pathErr := os.Executable()
		if pathErr != nil {
			return pathErr
		}
		status, err = syncer.Start(exec.Command(self, "board", "refresh", "--worker"))
	default:
		return fmt.Errorf("%w: see lumiqot board --help", errUsage)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(status)
}

// convergeBoardSync installs the timer, or stops it when it is turned off. The
// units replace those of host/install-board-sync.sh of lumiqot-desktop, which
// had the same names and state directory.
func convergeBoardSync(ctx context.Context) error {
	enabled, err := boardSyncPreference.enabled()
	if err != nil {
		return err
	}
	if !enabled {
		return stopBoardSync(ctx)
	}
	if err := registerUnit(ctx, boardSyncService, boardSyncServiceFile); err != nil {
		return err
	}
	if err := registerUnit(ctx, boardSyncTimer, boardSyncTimerFile); err != nil {
		return err
	}
	_, err = systemctl(ctx, "enable", "--now", "--", boardSyncTimer)
	return err
}

func stopBoardSync(ctx context.Context) error {
	return errors.Join(stopUnit(ctx, boardSyncTimer), disableUnitBoot(ctx, boardSyncTimer))
}
