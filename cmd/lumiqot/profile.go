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
	info, err := os.Lstat(path)
	config := map[string]json.RawMessage{}
	if err == nil {
		if !info.Mode().IsRegular() {
			return nil
		}
		config, err = readWorkerConfig(path)
		if err != nil || config["heads_path"] != nil {
			return nil
		}
	} else if errors.Is(err, os.ErrNotExist) {
		config["state_dir"], _ = json.Marshal(filepath.Join(home, ".local/share/lumiqot/worker"))
		config["profiles"] = json.RawMessage("{}")
	} else {
		return err
	}
	var state string
	if raw := config["state_dir"]; raw != nil && (json.Unmarshal(raw, &state) != nil || !filepath.IsAbs(state)) {
		return nil
	}
	config["heads_path"], _ = json.Marshal(defaultHeadsPath(home, state))
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".worker-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(config)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if info != nil {
		current, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !os.SameFile(info, current) || !info.ModTime().Equal(current.ModTime()) {
			return errors.New("worker.json changed during setup")
		}
		return os.Rename(f.Name(), path)
	}
	if err = os.Link(f.Name(), path); errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

func profileCommand(args []string, in io.Reader, out io.Writer) error {
	if len(args) > 0 && args[0] == "chat" {
		return chatProfileCommand(args[1:], out)
	}
	var body io.Reader
	method := http.MethodGet
	// --approve accepts what an Agent Plugin may access on this computer.
	approve := len(args) == 3 && args[1] == "--approve" && (args[0] == "add" || args[0] == "update")
	if approve {
		args = []string{args[0], args[2]}
	}
	timeout := 5 * time.Second
	if len(args) >= 1 && args[0] == "status" {
		if len(args) > 2 || len(args) == 2 && args[1] != "--json" {
			return errUsage
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		var status json.RawMessage
		if err := workerRequest(ctx, http.MethodGet, "profiles/status", nil, &status); err != nil {
			return fmt.Errorf("profile: %w", err)
		}
		return writeRawJSON(out, status)
	}
	validate := len(args) == 2 && args[0] == "validate"
	if len(args) == 2 {
		method = http.MethodPost
		req := map[string]any{"action": args[0], "name": args[1]}
		if approve {
			req["approve"] = true
		}
		switch args[0] {
		case "add", "update", "validate":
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
	if validate {
		var result json.RawMessage
		if err := workerRequest(ctx, method, "profiles", body, &result); err != nil {
			return profileError(err)
		}
		return writeRawJSON(out, result)
	}
	var profiles map[string]json.RawMessage
	if err := workerRequest(ctx, method, "profiles", body, &profiles); err != nil {
		return profileError(err)
	}
	if method == http.MethodPost {
		if err := refreshWorkerCache(true); err != nil {
			fmt.Fprintln(os.Stderr, "Profile saved, but agent instructions could not be refreshed:", err)
		}
	}
	return json.NewEncoder(out).Encode(profiles)
}

func writeRawJSON(out io.Writer, data json.RawMessage) error {
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return err
	}
	compact.WriteByte('\n')
	_, err := out.Write(compact.Bytes())
	return err
}

// exitCodeError ends the process with a distinct status. Message is printed to
// stderr as is (empty: nothing).
type exitCodeError struct {
	Code    int
	Message string
}

func (e *exitCodeError) Error() string { return fmt.Sprintf("exit status %d: %s", e.Code, e.Message) }

const (
	exitNeedsApproval = 3
	exitPluginInUse   = 4
)

// profileError reports a refused Profile change. A request for approval of an
// Agent Plugin is the Worker's JSON object on stderr with exit status 3, so a
// caller can ask the user and retry with --approve.
func profileError(err error) error {
	var refused *workerHTTPError
	if errors.As(err, &refused) {
		var body struct {
			Error string `json:"error"`
		}
		var compact bytes.Buffer
		if json.Unmarshal(refused.Body, &body) == nil && body.Error == "needs_approval" && json.Compact(&compact, refused.Body) == nil {
			return &exitCodeError{Code: exitNeedsApproval, Message: compact.String()}
		}
	}
	return fmt.Errorf("profile: %w", err)
}
