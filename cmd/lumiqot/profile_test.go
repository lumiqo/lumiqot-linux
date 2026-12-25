package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFirstWorkerConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := ensureWorkerConfig(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".config/lumiqot/worker.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		State    string         `json:"state_dir"`
		Profiles map[string]any `json:"profiles"`
	}
	if json.Unmarshal(b, &cfg) != nil || cfg.State != filepath.Join(home, ".local/share/lumiqot/worker") || cfg.Profiles == nil || len(cfg.Profiles) != 0 {
		t.Fatal(string(b))
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if err := os.WriteFile(path, []byte("user supplied"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ensureWorkerConfig(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "user supplied" {
		t.Fatal(err, string(b))
	}
}
func TestProfileSocket(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	if err := os.Mkdir(filepath.Join(dir, "lumiqot"), 0700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", filepath.Join(dir, "lumiqot/control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/profiles" {
			t.Error(r.URL)
		}
		if r.Method == "POST" {
			var q struct {
				Action, Name string
				Profile      map[string]string
				Approve      *bool
			}
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q.Name != "local" || q.Action != "add" && q.Action != "update" || q.Profile["provider"] != "ollama" {
				t.Error(err, q)
			}
			if (q.Action == "update") != (q.Approve != nil && *q.Approve) {
				t.Error("approve is sent only when requested", q.Action, q.Approve)
			}
		}
		w.Write([]byte(`{"local":{"provider":"ollama"}}`))
	})}
	go server.Serve(l)
	defer server.Close()
	for _, args := range [][]string{{"list"}, {"add", "local"}, {"update", "--approve", "local"}} {
		var out bytes.Buffer
		if err := profileCommand(args, strings.NewReader(`{"provider":"ollama"}`), &out); err != nil || !strings.Contains(out.String(), "ollama") {
			t.Fatal(out.String(), err)
		}
	}
}
