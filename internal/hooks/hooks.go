// Package hooks runs user commands from hooks.d for Lumiqot events.
package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const SubjectPrefix = "lumiqo.events."

// Names become subject tokens and path elements.
var validName = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$`)

const (
	StateReady         = "ready"
	StateNotExecutable = "not executable"
	StateInvalidName   = "invalid name"
)

type Hook struct {
	Event string `json:"event"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	State string `json:"state"`
}

func (h Hook) ID() string      { return h.Event + "/" + h.Name }
func (h Hook) Subject() string { return SubjectPrefix + h.Event }

// DefaultRoot returns ~/.config/lumiqot/hooks.d.
func DefaultRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(home) {
		return "", errors.New("HOME must be absolute")
	}
	return filepath.Join(home, ".config", "lumiqot", "hooks.d"), nil
}

// Scan lists files below root in name order, including the ones that will not
// run. Hidden entries and subdirectories of event directories are left out.
func Scan(root string) ([]Hook, error) {
	events, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []Hook
	for _, event := range events {
		dir := filepath.Join(root, event.Name())
		if info, err := os.Stat(dir); strings.HasPrefix(event.Name(), ".") || err != nil || !info.IsDir() {
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			if strings.HasPrefix(file.Name(), ".") {
				continue
			}
			h := Hook{Event: event.Name(), Name: file.Name(), Path: filepath.Join(dir, file.Name()), State: StateReady}
			info, err := os.Stat(h.Path)
			switch {
			case err == nil && info.IsDir():
				continue
			case !validName.MatchString(h.Event) || !validName.MatchString(h.Name):
				h.State = StateInvalidName
			case err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0:
				h.State = StateNotExecutable
			}
			found = append(found, h)
		}
	}
	return found, nil
}

// Find resolves EVENT/NAME to a hook that can run.
func Find(root, id string) (Hook, error) {
	all, err := Scan(root)
	if err != nil {
		return Hook{}, err
	}
	for _, h := range all {
		if h.ID() != id {
			continue
		}
		if h.State != StateReady {
			return h, fmt.Errorf("hook %s: %s", id, h.State)
		}
		return h, nil
	}
	return Hook{}, fmt.Errorf("hook %s not found in %s", id, root)
}

// Exec runs a hook once with the event JSON on stdin. Cancelling ctx sends
// SIGTERM to the hook's process group, then SIGKILL after grace.
func Exec(ctx context.Context, h Hook, payload []byte, attempt uint64, grace time.Duration, stdout, stderr io.Writer) error {
	var event struct {
		ID string `json:"event_id"`
	}
	if err := json.Unmarshal(payload, &event); err != nil {
		return fmt.Errorf("invalid event JSON: %w", err)
	}
	cmd := exec.Command(h.Path)
	cmd.Stdin = strings.NewReader(string(payload))
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.Env = append(os.Environ(),
		"LUMIQOT_HOOK="+h.ID(),
		"LUMIQOT_EVENT="+h.Event,
		"LUMIQOT_EVENT_ID="+event.ID,
		"LUMIQOT_EVENT_ATTEMPT="+strconv.FormatUint(attempt, 10),
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A process left behind by the hook must not hold its output pipes open.
	cmd.WaitDelay = 5 * time.Second
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	var killer sync.WaitGroup
	killer.Add(1)
	go func() {
		defer killer.Done()
		select {
		case <-done:
			return
		case <-ctx.Done():
		}
		syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(grace):
		}
		// Also reap descendants that outlived the hook itself.
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}()
	err := cmd.Wait()
	close(done)
	killer.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// A hook that never reads its stdin or leaves a background process is
	// still successful when it exits with 0.
	if cmd.ProcessState != nil && cmd.ProcessState.Success() {
		return nil
	}
	return err
}
