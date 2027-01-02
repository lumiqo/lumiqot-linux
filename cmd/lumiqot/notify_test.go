package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateManualPWA(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	log := studioSystemctl(t, home)
	unit := filepath.Join(home, ".config/systemd/user", formerNotifyUnit)
	command := filepath.Join(home, ".local/bin/lumiqot-pwa")
	for path, data := range map[string]string{unit: packagedUnitMarker, command: "mine"} {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0755); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	// A command placed beside the packaged unit belongs to the user.
	if err := migrateManualPWA(context.Background(), &out); err != nil || out.Len() != 0 {
		t.Fatalf("packaged unit: %v %q", err, out.String())
	}
	if data, _ := os.ReadFile(command); string(data) != "mine" {
		t.Fatalf("command replaced: %q", data)
	}

	manual := "[Service]\nExecStart=%h/.local/bin/lumiqot-pwa serve --origin https://gateway.example.net\n"
	if err := os.WriteFile(unit, []byte(manual), 0644); err != nil {
		t.Fatal(err)
	}
	if err := migrateManualPWA(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	backups, _ := filepath.Glob(filepath.Join(home, ".local/state/lumiqot/pwa-migration/*"))
	if len(backups) != 1 || !strings.Contains(out.String(), backups[0]) {
		t.Fatalf("backups %v: %s", backups, out.String())
	}
	for name, want := range map[string]string{formerNotifyUnit: manual, "lumiqot-pwa": "mine"} {
		if data, err := os.ReadFile(filepath.Join(backups[0], name)); err != nil || string(data) != want {
			t.Errorf("%s: %v %q", name, err, data)
		}
	}
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Fatalf("manual unit still in place: %v", err)
	}
	if target, err := os.Readlink(command); err != nil || target != packageRoot+"/current/libexec/lumiqot/lumiqot-pwa" {
		t.Fatal(target, err)
	}
	if calls, _ := os.ReadFile(log); !strings.Contains(string(calls), "disable -- "+formerNotifyUnit) {
		t.Fatalf("boot start left armed: %s", calls)
	}
}

func TestRemoveFormerNotifyUnit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	log := studioSystemctl(t, home)
	if err := removeFormerNotifyUnit(context.Background()); err != nil {
		t.Fatalf("no former unit: %v", err)
	}
	if calls, err := os.ReadFile(log); !os.IsNotExist(err) {
		t.Fatalf("systemctl called without a former unit: %s", calls)
	}
	unit := filepath.Join(home, ".config/systemd/user", formerNotifyUnit)
	if err := os.MkdirAll(filepath.Dir(unit), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unit, []byte(packagedUnitMarker+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := removeFormerNotifyUnit(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Fatalf("former unit still in place: %v", err)
	}
	if calls, _ := os.ReadFile(log); !strings.Contains(string(calls), "disable -- "+formerNotifyUnit) {
		t.Fatalf("boot start left armed: %s", calls)
	}
}

func TestNotifyKeepsFormerPreference(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	notify := services[7]
	if enabled, err := notify.enabled(); err != nil || !enabled {
		t.Fatal(enabled, err)
	}
	dir := filepath.Join(home, ".local/state/lumiqot/services")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pwa"), []byte("disabled\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if enabled, err := notify.enabled(); err != nil || enabled {
		t.Fatal("the preference saved as pwa is lost", enabled, err)
	}
	if err := notify.setEnabled(true); err != nil {
		t.Fatal(err)
	}
	if enabled, err := notify.enabled(); err != nil || !enabled {
		t.Fatal("the new preference does not win", enabled, err)
	}
	// The former unit must not start beside the new one.
	if err := serviceCommand([]string{"check-enabled", "pwa"}); err == nil {
		t.Fatal("the former unit may start")
	}
}
