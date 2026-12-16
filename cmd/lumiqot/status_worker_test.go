package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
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
		"claude-code":{"harness":"claude","model":"opus","runtime":"docker"},
 "paused":{"harness":"codex","disabled":true},
        "qwen":{"harness":"pi","provider":"ollama","model":"qwen","timeout":"60m","runtime":"docker",
			"gpu":{"ollama":"http://127.0.0.1:11434","model":"qwen","min_free_vram":"12GiB"}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]statusWorkerProfile{
		"codex":       {Harness: "codex", Provider: "openai", Concurrency: 2, Timeout: "30m", Runtime: "host", Description: "General work.", QuotaProvider: "openai"},
		"claude":      {Harness: "pi", Provider: "anthropic", Concurrency: 1, Timeout: "30m", Runtime: "host", QuotaProvider: "anthropic"},
		"claude-code": {Harness: "claude", Provider: "anthropic", Model: "opus", Concurrency: 1, Timeout: "30m", Runtime: "docker", Network: "bridge", QuotaProvider: "anthropic"},
		"qwen":        {Harness: "pi", Provider: "ollama", Model: "qwen", Concurrency: 1, Timeout: "60m", Runtime: "docker", Network: "bridge", GPU: true},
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

func TestRefreshQuotaStatus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	state := filepath.Join(home, "state")
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".config", "lumiqot", "worker.json"), `{"state_dir":"`+state+`"}`)
	if err := os.MkdirAll(filepath.Join(home, "repos"), 0700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(home, ".cache", "lumiqot", "status.json"), `{"schemaVersion":1,"collectedAt":"2026-12-10T07:00:00Z",
		"components":{"workerSettings":{"state":"available","value":{"profiles":{"codex":{"harness":"codex","provider":"openai",
		"quotaProvider":"openai","description":"General work."}}}},"workerQuota":{"state":"unavailable"}},"changedComponents":["githubCli"]}`)
	write(filepath.Join(state, "quota.json"), `{"schema_version":1,"providers":{"openai":{"observed_at":"2026-12-10T07:15:42Z",
		"windows":[{"window_minutes":300,"remaining_percent":72.4}]}}}`)

	var out strings.Builder
	if err := printQuotaStatus(&out); err != nil || strings.TrimSpace(out.String()) != `{"openai":{"observedAt":"2026-12-10 07:15 UTC","windows":[{"label":"5-hour","remainingPercent":70}]}}` {
		t.Fatalf("quota = %q, err = %v", out.String(), err)
	}
	if _, err := os.Stat(filepath.Join(home, "repos", "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("unexpected instructions after quota display: %v", err)
	}
	if err := run([]string{"status", "--refresh-quota"}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(home, "repos", "AGENTS.md")); err != nil {
		t.Fatal(err)
	} else if !strings.Contains(string(data), "General work. Remaining usage as of 2026-12-10 07:15 UTC: 5-hour ~70%.") {
		t.Errorf("repository instructions lack refreshed quota:\n%s", data)
	}
	var history statusHistory
	data, err := os.ReadFile(filepath.Join(home, ".cache", "lumiqot", "status.json"))
	if err != nil || json.Unmarshal(data, &history) != nil {
		t.Fatalf("status = %s (%v)", data, err)
	}
	if !strings.Contains(string(history.Components["workerQuota"]), `"available"`) || history.CollectedAt.Format(time.RFC3339) != "2026-12-10T07:00:00Z" ||
		!reflect.DeepEqual(history.ChangedComponents, []string{"githubCli"}) {
		t.Fatalf("status = %s", data)
	}
	write(filepath.Join(home, ".config", "lumiqot", "worker.json"), `{"state_dir":"`+state+`","profiles":{"new":{"harness":"pi","provider":"ollama","description":"New profile."}}}`)
	if err := refreshWorkerCache(true); err != nil {
		t.Fatal(err)
	}
	instructions, err := os.ReadFile(filepath.Join(home, "repos", "AGENTS.md"))
	if err != nil || !strings.Contains(string(instructions), "New profile.") || strings.Contains(string(instructions), "General work.") {
		t.Fatal(string(instructions), err)
	}

}

func TestPrintQuotaStatusMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var out strings.Builder
	if err := printQuotaStatus(&out); err != nil || out.String() != "{}\n" {
		t.Fatalf("quota = %q, err = %v", out.String(), err)
	}
}
