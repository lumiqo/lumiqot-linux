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
	unit := filepath.Join(home, ".config/systemd/user", pwaUnit)
	command := filepath.Join(home, ".local/bin/lumiqot-pwa")
	for path, data := range map[string]string{unit: string(pwaUnitFile), command: "mine"} {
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
	for name, want := range map[string]string{pwaUnit: manual, "lumiqot-pwa": "mine"} {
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
	if calls, _ := os.ReadFile(log); !strings.Contains(string(calls), "disable -- "+pwaUnit) {
		t.Fatalf("boot start left armed: %s", calls)
	}
}
