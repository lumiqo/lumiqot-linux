package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestSessiondexHealth(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		code       int
		ready      bool
	}{
		{"local", `{"ok":true,"ready":true,"nats":"disabled"}`, 200, true},
		{"offline", `{"ok":true,"ready":true,"nats":"disconnected"}`, 200, true},
		{"starting", `{"ok":true,"ready":false}`, 200, false},
		{"failed", `{"ok":false,"ready":true}`, 200, false},
		{"http error", `{"ok":true,"ready":true}`, 503, false},
		{"malformed", "invalid", 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket := filepath.Join(t.TempDir(), "test.sock")
			ln, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/health" {
					t.Errorf("unexpected %s %s", r.Method, r.URL)
				}
				w.WriteHeader(tc.code)
				fmt.Fprint(w, tc.body)
			})}
			go server.Serve(ln)
			defer server.Close()
			ready, err := sessiondexHealth(context.Background(), socket)
			if ready != tc.ready || (err != nil) != (tc.code != 200 || !json.Valid([]byte(tc.body))) {
				t.Fatalf("ready=%v err=%v", ready, err)
			}
		})
	}
}

func TestSessiondexPreferences(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	s := services[3]
	if s.name != "sessiondex" {
		t.Fatal(s.name)
	}
	running, armed := false, false
	s.start = func(_ context.Context, boot bool) error {
		running, armed = true, boot
		return serviceCommand([]string{"check-enabled", "sessiondex"})
	}
	s.stop = func(context.Context) error { running = false; return nil }
	for _, step := range []struct {
		action           string
		enabled, running bool
	}{
		{"install", true, true},
		{"upgrade", true, true},
		{"disable", false, false},
		{"start", false, true},
		{"restart", false, true},
		{"upgrade", false, false},
		{"enable", true, true},
		{"stop", true, false},
		{"upgrade", true, true},
	} {
		action := step.action
		var err error
		switch action {
		case "install", "upgrade":
			err = s.converge(ctx)
		default:
			err = s.apply(ctx, action)
		}
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		if action == "install" {
			if err := services[0].setEnabled(true); err != nil {
				t.Fatal(err)
			}
		}
		enabled, err := s.enabled()
		if err != nil {
			t.Fatal(err)
		}
		if (serviceCommand([]string{"check-enabled", s.name}) == nil) != step.enabled {
			t.Fatalf("unexpected boot guard after %s", action)
		}
		if enabled != step.enabled || running != step.running || running && armed != enabled {
			t.Fatalf("%s enabled=%v running=%v armed=%v", action, enabled, running, armed)
		}
	}
}

func TestSessiondexStatus(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	old := userSystemctl
	t.Cleanup(func() { userSystemctl = old })
	userSystemctl = filepath.Join(dir, "systemctl")
	if err := os.WriteFile(userSystemctl, []byte(`#!/bin/sh
[ "$5" = "--" ] && [ "$6" = lumiqot-sessiondex.service ] || exit 1
echo LoadState=loaded
echo ActiveState=failed
`), 0700); err != nil {
		t.Fatal(err)
	}
	out, err := os.CreateTemp(dir, "status")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	stdout := os.Stdout
	defer func() { os.Stdout = stdout }()
	os.Stdout = out
	if err := serviceCommand([]string{"status", "sessiondex", "--json"}); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	var r serviceStatus
	if err := json.NewDecoder(out).Decode(&r); err != nil {
		t.Fatal(err)
	}
	if r.Desired != "enabled" || r.Actual != "failed" || r.Health != "unhealthy" || r.Converged {
		t.Fatalf("%+v", r)
	}
}
