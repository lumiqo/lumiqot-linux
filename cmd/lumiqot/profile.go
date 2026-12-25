package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Publish a complete config without replacing one created by another process.
func ensureWorkerConfig() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(home) {
		return errors.New("worker requires an absolute HOME")
	}
	path := filepath.Join(home, ".config/lumiqot/worker.json")
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".worker-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(map[string]any{"state_dir": filepath.Join(home, ".local/share/lumiqot/worker"), "profiles": map[string]any{}})
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Link(f.Name(), path); errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

func profileCommand(args []string, in io.Reader, out io.Writer) error {
	var body io.Reader
	method := http.MethodGet
	// --approve accepts what an Agent Plugin may access on this computer.
	approve := len(args) == 3 && args[1] == "--approve" && (args[0] == "add" || args[0] == "update")
	if approve {
		args = []string{args[0], args[2]}
	}
	timeout := 5 * time.Second
	if len(args) == 2 {
		method = http.MethodPost
		req := map[string]any{"action": args[0], "name": args[1]}
		if approve {
			req["approve"] = true
		}
		switch args[0] {
		case "add", "update":
			// Worker inspects the plugin image of the Profile.
			timeout = time.Minute
			data, err := io.ReadAll(io.LimitReader(in, 65537))
			if err != nil {
				return err
			}
			if len(data) > 65536 || !json.Valid(data) {
				return errors.New("expected a Profile JSON object on stdin (maximum 64 KiB)")
			}
			req["profile"] = json.RawMessage(data)
		case "disable", "enable", "remove":
		default:
			return errUsage
		}
		data, err := json.Marshal(req)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	} else if len(args) != 1 || args[0] != "list" {
		return errUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var profiles map[string]json.RawMessage
	if err := workerRequest(ctx, method, "profiles", body, &profiles); err != nil {
		return fmt.Errorf("profile: %w", err)
	}
	if method == http.MethodPost {
		if err := refreshWorkerCache(true); err != nil {
			fmt.Fprintln(os.Stderr, "Profile saved, but agent instructions could not be refreshed:", err)
		}
	}
	return json.NewEncoder(out).Encode(profiles)
}
