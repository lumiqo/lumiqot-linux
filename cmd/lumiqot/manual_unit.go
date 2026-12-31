package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// packagedUnitMarker is the first line of the packaged units that replace a
// formerly hand-installed unit of the same name. Without it, a unit is manual.
const packagedUnitMarker = "# Managed by the Lumiqot Linux package."

// retireManualUnit stops and disables a hand-installed unit so that it cannot
// keep its sockets, and moves the unit file and any drop-ins to a new directory
// under ~/.local/state/lumiqot/<name>-migration. It returns that directory, or
// "" when there is nothing to migrate. registerUnit writes the packaged unit next.
func retireManualUnit(ctx context.Context, home, name, unit string) (string, error) {
	path := filepath.Join(userUnitDir(home), unit)
	dropIns := path + ".d"
	existing, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		existing, err = nil, nil
	}
	if err != nil {
		return "", err
	}
	_, dropErr := os.Stat(dropIns)
	if dropErr != nil && !errors.Is(dropErr, os.ErrNotExist) {
		return "", dropErr
	}
	manual := existing != nil && !strings.HasPrefix(string(existing), packagedUnitMarker)
	hasDropIns := dropErr == nil
	if !manual && !hasDropIns {
		return "", nil
	}
	backup := filepath.Join(home, ".local/state/lumiqot", name+"-migration", time.Now().UTC().Format("20060102T150405Z"))
	if err := os.MkdirAll(backup, 0700); err != nil {
		return "", err
	}
	if manual {
		if err := os.WriteFile(filepath.Join(backup, unit), existing, 0600); err != nil {
			return "", err
		}
	}
	if err := stopUnit(ctx, unit); err != nil {
		return "", err
	}
	if err := disableUnitBoot(ctx, unit); err != nil {
		return "", err
	}
	if hasDropIns {
		if err := os.Rename(dropIns, filepath.Join(backup, unit+".d")); err != nil {
			return "", err
		}
	}
	if manual {
		// Remove the manual unit only after its copy is safe.
		if err := os.Remove(path); err != nil {
			return "", err
		}
	}
	return backup, nil
}
