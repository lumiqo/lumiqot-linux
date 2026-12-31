package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoardSyncFollowsPreference(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	log := studioSystemctl(t, home)
	service := filepath.Join(home, ".config/systemd/user", boardSyncService)
	// The unit of the former Python installation has the same name.
	if err := os.MkdirAll(filepath.Dir(service), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(service, []byte("[Service]\nExecStart=/usr/bin/python3 board_sync.py\n"), 0644); err != nil {
		t.Fatal(err)
	}
	calls := func() string {
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if err := convergeBoardSync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if unit, err := os.ReadFile(service); err != nil || string(unit) != string(boardSyncServiceFile) {
		t.Fatalf("%v %s", err, unit)
	}
	enable := "enable --now -- " + boardSyncTimer
	if !strings.Contains(calls(), enable) {
		t.Fatal(calls())
	}

	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	if err := boardCommand([]string{"disable"}); err != nil {
		t.Fatal(err)
	}
	// Activating the next release keeps the timer off.
	if err := convergeBoardSync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := calls(); strings.Contains(got, enable) || !strings.Contains(got, "disable -- "+boardSyncTimer) {
		t.Fatal(got)
	}
}
