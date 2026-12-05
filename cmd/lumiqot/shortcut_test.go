package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lumiqo/lumiqot-linux/internal/shortcut"
)

// Run the real entry point in a fresh process with the test's private HOME.
func TestShortcutProcess(t *testing.T) {
	args := os.Args[1:]
	if separator := slices.Index(args, "--"); separator >= 0 {
		os.Args = append(os.Args[:1], args[separator+1:]...)
		main()
		os.Exit(0)
	}
}

func TestShortcutCLI(t *testing.T) {
	command := func(home string, args ...string) *exec.Cmd {
		t.Helper()
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestShortcutProcess$", "--", "shortcut"}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home)
		return cmd
	}
	success := func(home string, args ...string) string {
		t.Helper()
		out, err := command(home, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return string(out)
	}
	failure := func(home string, code int, diagnosis string, args ...string) {
		t.Helper()
		out, err := command(home, args...).Output()
		exit, ok := err.(*exec.ExitError)
		if !ok || exit.ExitCode() != code || !strings.Contains(string(exit.Stderr), diagnosis) || len(out) != 0 {
			t.Fatalf("%v: stdout=%q, err=%v, want exit %d with stderr containing %q", args, out, err, code, diagnosis)
		}
	}
	register := func(home, option, value string) string {
		return success(home, "register", option, value, "--type", "workflow", "--target", "/uncreated/path")
	}
	path := func(home string) string {
		return filepath.Join(home, ".config", "lumiqot", "shortcuts.yaml")
	}
	list := func(home string) []shortcut.Record {
		t.Helper()
		var records []shortcut.Record
		if err := json.Unmarshal([]byte(success(home, "list", "--json")), &records); err != nil || records == nil {
			t.Fatalf("expected a JSON array: %v, %v", records, err)
		}
		return records
	}

	t.Run("lifecycle", func(t *testing.T) {
		home := t.TempDir()
		if records := list(home); len(records) != 0 {
			t.Fatalf("new registry: %+v", records)
		}
		if got := register(home, "--id", "Pd"); got != "pd\n" {
			t.Fatal(got)
		}
		failure(home, 1, "already registered", "register", "--id", "PD", "--type", "other", "--target", "elsewhere")
		out := success(home, "register", "--prefix", "W", "--type", "other", "--target", "provision later", "--json")
		var registration struct{ ID string }
		if err := json.Unmarshal([]byte(out), &registration); err != nil || registration.ID != "w1" {
			t.Fatalf("registration: %s (%v)", out, err)
		}
		var record shortcut.Record
		out = success(home, "resolve", "W1", "--json")
		if err := json.Unmarshal([]byte(out), &record); err != nil || record != (shortcut.Record{
			ID: "w1", Entry: shortcut.Entry{Type: "other", Target: "provision later"},
		}) {
			t.Fatalf("resolution: %s (%v)", out, err)
		}
		success(home, "retire", "W1")
		success(home, "retire", "w1")
		failure(home, 1, "retired shortcut", "resolve", "w1")
		failure(home, 1, "retired shortcut", "register", "--id", "w1", "--type", "other", "--target", "elsewhere")
		failure(home, 1, "unknown shortcut", "resolve", "w8")
		failure(home, 1, "unknown shortcut", "retire", "w8")
		if got := register(home, "--prefix", "w"); got != "w2\n" {
			t.Fatal(got)
		}
		if records := list(home); len(records) != 3 || records[0].ID != "pd" ||
			records[1] != (shortcut.Record{ID: "w1", Entry: shortcut.Entry{Retired: true}}) ||
			records[2].ID != "w2" {
			t.Fatalf("ordered records: %+v", records)
		}
		for _, filename := range []string{path(home), path(home) + ".lock"} {
			info, err := os.Stat(filename)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("expected private file: %s (%v)", filename, err)
			}
		}
	})

	t.Run("allocation uses highest stored suffix", func(t *testing.T) {
		home := t.TempDir()
		const highest = "w999999999999999999999"
		target := filepath.Join(home, "resource")
		if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
		success(home, "register", "--id", highest, "--type", "workflow", "--target", target)
		success(home, "retire", highest)
		if got := register(home, "--prefix", "W"); got != "w1000000000000000000000\n" {
			t.Fatal(got)
		}
		if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
			t.Fatalf("retirement affected target: %q (%v)", data, err)
		}
	})

	t.Run("input", func(t *testing.T) {
		home := t.TempDir()
		for _, id := range []string{"a", "a/1", "a\n1", "Ｗ１", "ab cd"} {
			failure(home, 2, "ID", "register", "--id", id, "--type", "workflow", "--target", "later")
		}
		failure(home, 2, "exactly one", "register", "--id=", "--type", "workflow", "--target", "later")
		failure(home, 2, "prefix", "register", "--prefix", "w1", "--type", "workflow", "--target", "later")
		failure(home, 2, "exactly one", "register", "--id=", "--prefix", "w", "--type", "workflow", "--target", "later")
		failure(home, 2, "type and target", "register", "--id", "pd", "--target", "later")
		failure(home, 2, "type and target", "register", "--id", "pd", "--type", "workflow", "--target", " ")
		if records := list(home); len(records) != 0 {
			t.Fatal(records)
		}
	})

	t.Run("concurrent processes", func(t *testing.T) {
		home := t.TempDir()
		register(home, "--id", "w1")
		const count = 16
		results := make(chan error, count+1)
		for range count {
			go func() {
				out, err := command(home, "register", "--prefix", "W", "--type", "other", "--target", "later").CombinedOutput()
				if err != nil {
					err = fmt.Errorf("%w: %s", err, out)
				}
				results <- err
			}()
		}
		go func() {
			out, err := command(home, "retire", "W1").CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%w: %s", err, out)
			}
			results <- err
		}()
		for range count + 1 {
			if err := <-results; err != nil {
				t.Error(err)
			}
		}
		records := list(home)
		if len(records) != count+1 || records[0].ID != "w1" || !records[0].Retired {
			t.Fatalf("concurrent updates: %+v", records)
		}
		for n := 2; n <= count+1; n++ {
			id := fmt.Sprintf("w%d", n)
			if !slices.ContainsFunc(records, func(record shortcut.Record) bool {
				return record.ID == id && !record.Retired && record.Target == "later"
			}) {
				t.Errorf("missing active entry %s", id)
			}
		}
	})

	t.Run("invalid registry", func(t *testing.T) {
		for _, input := range []struct{ document, diagnosis string }{
			{"", "invalid YAML"},
			{"version: [\n", "invalid YAML"},
			{"version: 2\nshortcuts: {}\n", "unsupported"},
			{"version: 1\nversion: 1\nshortcuts: {}\n", "duplicate key"},
			{"version: 1\nshortcuts: {w1: {retired: true}, w1: {retired: true}}\n", "duplicate key"},
			{"version: 1\nshortcuts: {W1: {retired: true}, w1: {retired: true}}\n", "duplicate normalized"},
			{"version: 1\nshortcuts: {w1: {type: a, target: 123}}\n", "expected type"},
			{"version: 1\nshortcuts: {w1: {retired: true, target: /tmp}}\n", "expected type"},
			{"version: 1\nshortcuts: {}\n---\n{}\n", "exactly one"},
		} {
			home := t.TempDir()
			if err := os.MkdirAll(filepath.Dir(path(home)), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path(home), []byte(input.document), 0600); err != nil {
				t.Fatal(err)
			}
			failure(home, 1, input.diagnosis, "list", "--json")
			failure(home, 1, input.diagnosis, "register", "--prefix", "w", "--type", "workflow", "--target", "later")
			got, err := os.ReadFile(path(home))
			if err != nil || string(got) != input.document {
				t.Fatalf("invalid registry was modified: %q (%v)", got, err)
			}
		}
	})

	t.Run("write failure preserves registry", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("directory permission test requires an unprivileged user")
		}
		home := t.TempDir()
		register(home, "--id", "pd")
		before, err := os.ReadFile(path(home))
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Dir(path(home))
		if err := os.Chmod(dir, 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(dir, 0700); err != nil {
				t.Error(err)
			}
		})
		failure(home, 1, ".shortcuts-", "retire", "pd")
		after, err := os.ReadFile(path(home))
		if err != nil || string(after) != string(before) {
			t.Fatalf("registry was modified: %q (%v)", after, err)
		}
		if records := list(home); len(records) != 1 || records[0].Retired {
			t.Fatal(records)
		}
	})
}
