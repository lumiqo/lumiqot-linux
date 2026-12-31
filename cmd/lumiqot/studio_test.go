package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStudioUnitIsPackaged(t *testing.T) {
	unit := string(studioUnitFile)
	for _, want := range []string{
		packagedUnitMarker,
		"ExecCondition=/opt/lumiqo/distribution/current/bin/lumiqot service check-enabled studio",
		"ExecStart=/opt/lumiqo/environment/current/bin/node /opt/lumiqo/distribution/current/libexec/lumiqot/studio/server.cjs",
		"RuntimeDirectory=lumiqot-studio",
		"RuntimeDirectoryMode=0700",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("studio unit lacks %q", want)
		}
	}
	for _, s := range services {
		if s.name == "studio" {
			if !s.defaultEnabled || s.unit != studioUnit {
				t.Fatalf("studio service %+v", s)
			}
			return
		}
	}
	t.Fatal("studio missing from the service manifest")
}

func studioSystemctl(t *testing.T, home string) string {
	t.Helper()
	old := userSystemctl
	t.Cleanup(func() { userSystemctl = old })
	userSystemctl = filepath.Join(home, "systemctl")
	log := filepath.Join(home, "systemctl.log")
	script := "#!/bin/sh\necho \"$@\" >> " + log + "\n" +
		"case \"$2\" in show) echo LoadState=loaded; echo ActiveState=inactive; echo UnitFileState=enabled;; esac\n"
	if err := os.WriteFile(userSystemctl, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return log
}

func TestMigrateManualStudio(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	log := studioSystemctl(t, home)
	var out bytes.Buffer

	// Nothing to migrate before any unit exists, or after the packaged unit.
	if err := migrateManualStudio(context.Background(), &out); err != nil || out.Len() != 0 {
		t.Fatalf("no unit: %v %q", err, out.String())
	}
	dir := filepath.Join(home, ".config/systemd/user")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(dir, studioUnit)
	if err := os.WriteFile(unit, studioUnitFile, 0644); err != nil {
		t.Fatal(err)
	}
	if err := migrateManualStudio(context.Background(), &out); err != nil || out.Len() != 0 {
		t.Fatalf("packaged unit: %v %q", err, out.String())
	}

	manual := "[Unit]\nDescription=Lumiqot Web Studio\n\n[Service]\nExecStart=/usr/bin/node %h/.local/share/lumiqot-studio/server.cjs\n"
	if err := os.WriteFile(unit, []byte(manual), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(unit+".d", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unit+".d", "override.conf"), []byte("[Service]\nExecStart=\n"), 0644); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(home, ".local/share/lumiqot-studio")
	if err := os.MkdirAll(data, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "server.cjs"), []byte("//"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := migrateManualStudio(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Fatalf("manual unit still in place: %v", err)
	}
	if _, err := os.Stat(unit + ".d"); !os.IsNotExist(err) {
		t.Fatalf("drop-in directory still in place: %v", err)
	}
	backups, _ := filepath.Glob(filepath.Join(home, ".local/state/lumiqot/studio-migration/*"))
	if len(backups) != 1 {
		t.Fatalf("backups %v", backups)
	}
	if saved, err := os.ReadFile(filepath.Join(backups[0], studioUnit)); err != nil || string(saved) != manual {
		t.Fatalf("backup of the unit: %v %q", err, saved)
	}
	if _, err := os.Stat(filepath.Join(backups[0], studioUnit+".d/override.conf")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "server.cjs")); err != nil {
		t.Fatalf("manual files must stay: %v", err)
	}
	calls, _ := os.ReadFile(log)
	for _, want := range []string{"--user disable -- lumiqot-studio.service"} {
		if !strings.Contains(string(calls), want) {
			t.Errorf("systemctl calls lack %q:\n%s", want, calls)
		}
	}
	if !strings.Contains(out.String(), backups[0]) {
		t.Errorf("message does not name the backup: %q", out.String())
	}
}

func TestStudioConnection(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1234")
	var out bytes.Buffer
	if err := studioConnection(&out, []string{"--host", "vm.example", "--user", "lumiqo", "--port", "9000"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ssh -N -L 9000:/run/user/1234/lumiqot-studio/local.sock lumiqo@vm.example",
		"http://localhost:9000/pwa/studio/",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	for _, args := range [][]string{{"--host", "a b"}, {"--host", "-oProxyCommand=x"}, {"--port", "0"}, {"extra"}, {"--user", "x;y"}} {
		if err := studioConnection(&bytes.Buffer{}, args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	out.Reset()
	if err := studioConnection(&out, []string{"--host", "fe80::1", "--user", "u"}); err != nil || !strings.Contains(out.String(), "u@[fe80::1]") {
		t.Fatalf("%v %s", err, out.String())
	}
}
