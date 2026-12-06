package workflow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSystemUnitOwnershipAndCommands(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	name := (registration{Metadata: Metadata{Name: "demo"}}).unit()
	file := filepath.Join(dir, name)
	marker := "lumiqot-workflow:w1:" + strings.Repeat("a", 32)
	var calls []string
	conflict := false
	manager := systemUnits{directory: dir, call: func(ctx context.Context, privileged bool, input, binary string, args ...string) (string, error) {
		if binary == "/usr/bin/systemctl" {
			calls = append(calls, args[0])
			switch args[0] {
			case "show":
				if privileged {
					t.Error("systemctl show unexpectedly needs sudo")
				}
				if conflict {
					return "LoadState=loaded\nActiveState=inactive\nFragmentPath=/other/" + name, nil
				}
				if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
					return "LoadState=not-found\nActiveState=inactive", errors.New("not found")
				}
				return "LoadState=loaded\nActiveState=inactive\nFragmentPath=" + file, nil
			case "stop", "disable", "daemon-reload":
				if !privileged {
					t.Error("systemctl mutation did not request sudo")
				}
				return "", nil
			default:
				return "", errors.New("unexpected systemctl action")
			}
		}
		if !privileged {
			t.Error("unit file operation did not request sudo")
		}
		// Run file operations in the private test directory as the test user.
		return systemCall(ctx, false, input, binary, args...)
	}}
	conflict = true
	if err := manager.check(ctx, name, marker, false); err == nil {
		t.Fatal("accepted a registered unit outside the managed path")
	}
	conflict = false
	if err := manager.check(ctx, name, marker, false); err != nil {
		t.Fatal(err)
	}
	contents := "# " + marker + "\n[Service]\nExecStart=/usr/bin/true\n"
	if err := manager.register(ctx, name, contents); err != nil {
		t.Fatal(err)
	}
	if err := manager.reload(ctx); err != nil {
		t.Fatal(err)
	}
	if err := manager.register(ctx, name, contents); err != nil {
		t.Fatalf("registration retry: %v", err)
	}
	if err := manager.register(ctx, name, "replacement"); err == nil {
		t.Fatal("overwrote an existing unit")
	}
	if err := manager.remove(ctx, name, "foreign"); err == nil {
		t.Fatal("removed a unit with a different ownership marker")
	}
	if err := manager.remove(ctx, name, marker); err != nil {
		t.Fatal(err)
	}
	if err := manager.reload(ctx); err != nil {
		t.Fatal(err)
	}
	if err := manager.remove(ctx, name, marker); err != nil {
		t.Fatalf("removal retry: %v", err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed unit remains: %v", err)
	}
	expected := []string{"show", "show", "daemon-reload", "show", "stop", "disable", "daemon-reload", "show"}
	if !slices.Equal(calls, expected) {
		t.Fatalf("systemctl actions: %v, want %v", calls, expected)
	}
}
