package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestStatusWorkerSettingsProfiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker.json")
	read := func(config string) (*statusWorkerSettings, error) {
		t.Helper()
		if err := os.WriteFile(path, []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		return readStatusWorkerSettings(path)
	}
	settings, err := read(`{"poll_seconds":60,"auth_file":"/secret","profiles":{
		"codex":{"harness":"codex","concurrency":2,"description":"General work."},
		"claude":{"harness":"pi","provider":"anthropic"},
        "qwen":{"harness":"pi","provider":"ollama","model":"qwen","timeout":"60m","runtime":"docker",
			"gpu":{"ollama":"http://127.0.0.1:11434","model":"qwen","min_free_vram":"12GiB"}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]statusWorkerProfile{
		"codex":  {Harness: "codex", Provider: "openai", Concurrency: 2, Timeout: "30m", Runtime: "host", Description: "General work.", QuotaProvider: "openai"},
		"claude": {Harness: "pi", Provider: "anthropic", Concurrency: 1, Timeout: "30m", Runtime: "host", QuotaProvider: "anthropic"},
		"qwen":   {Harness: "pi", Provider: "ollama", Model: "qwen", Concurrency: 1, Timeout: "60m", Runtime: "docker", Network: "bridge", GPU: true},
	}
	if settings.PollSeconds != 60 || !reflect.DeepEqual(settings.Profiles, want) {
		t.Fatalf("settings = %+v", settings)
	}
	if settings, err := read(`{}`); err != nil || len(settings.Profiles) != 1 || settings.Profiles["codex"].Harness != "codex" {
		t.Fatalf("default Profile = %+v (%v)", settings, err)
	}
	if settings, err := read(`{"profiles":{}}`); err != nil || len(settings.Profiles) != 0 {
		t.Fatalf("disabled Profiles = %+v (%v)", settings, err)
	}
	if _, err := read(`{"profiles":{"x":{"harness":"codex","concurrency":0}}}`); err == nil {
		t.Fatal("invalid concurrency was accepted")
	}
}

func TestStatusWorkerQuota(t *testing.T) {
	state := t.TempDir()
	settings := &statusWorkerSettings{stateDir: state}
	if _, err := statusWorkerQuota(settings, nil); err == nil {
		t.Fatal("missing record was reported as available")
	}
	record := `{"schema_version":1,"providers":{"openai":{"observed_at":"2026-12-10T07:15:42Z","windows":[
		{"name":"primary","window_minutes":300,"remaining_percent":72.4,"resets_at":"2026-12-10T10:00:00Z"},
		{"name":"secondary","window_minutes":10080,"remaining_percent":2},
		{"name":"other","remaining_percent":101}]}}}`
	if err := os.WriteFile(filepath.Join(state, "quota.json"), []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	value, err := statusWorkerQuota(settings, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(value)
	want := `{"openai":{"observedAt":"2026-12-10 07:15 UTC","windows":[{"label":"5-hour","remainingPercent":70,"resetsAt":"2026-12-10T10:00:00Z"},` +
		`{"label":"7-day","remainingPercent":0},{"label":"usage","remainingPercent":100}]}}`
	if string(data) != want {
		t.Fatalf("quota = %s", data)
	}
	if _, err := statusWorkerQuota(&statusWorkerSettings{stateDir: "relative"}, nil); err == nil {
		t.Fatal("relative state directory was accepted")
	}
}

func TestStatusChangesIgnoreWorkerQuota(t *testing.T) {
	previous := map[string]json.RawMessage{"workerQuota": json.RawMessage(`{"state":"available","value":{"a":1}}`)}
	if changes := statusChanges(previous, map[string]json.RawMessage{"workerQuota": json.RawMessage(`{"state":"unavailable"}`)}); len(changes) != 0 {
		t.Fatal(changes)
	}
}
