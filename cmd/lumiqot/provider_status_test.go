package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkerProviderOutput(t *testing.T) {
	var status serviceStatus
	err := json.Unmarshal([]byte(`{"ready":true,"active":0,"draining":false,"providers":{"openai":{"state":"available","waiting_jobs":0},"anthropic":{"state":"waiting","reason":"quota: low","waiting_jobs":2,"min_remaining_percent":10,"resume_at":"2026-12-13T13:00:05Z","quota":{"observed_at":"2026-12-13T12:00:00Z","windows":[{"name":"primary","window_minutes":300,"remaining_percent":5}]}},"openai-codex":{"state":"unknown"}}}`), &status)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(status)
	if err != nil || !strings.Contains(string(data), `"remaining_percent":5`) || !strings.Contains(string(data), `"active":0`) {
		t.Fatal(string(data), err)
	}
	var b strings.Builder
	printProviders(&b, status.Providers)
	for _, part := range []string{"anthropic: waiting waiting_jobs=2 min_remaining=10% 300m=5.0%", "resume_at=2026-12-13T13:00:05Z", "reason=quota: low", "openai: available waiting_jobs=0", "openai-codex: unknown\n"} {
		if !strings.Contains(b.String(), part) {
			t.Fatal(b.String())
		}
	}
}
