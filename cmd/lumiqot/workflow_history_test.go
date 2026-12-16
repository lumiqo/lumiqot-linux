package main

import (
	"bytes"
	"errors"
	"github.com/lumiqo/lumiqot-linux/internal/workflow"
	"strings"
	"testing"
)

func TestHistoryFlags(t *testing.T) {
	o, j, err := parseHistory(strings.Fields("--state failed --json --workflow demo --state cancelled --limit 2"))
	if err != nil || !j || o.Workflow != "demo" || o.Limit != 2 || len(o.States) != 2 {
		t.Fatal(o, j, err)
	}
	for _, s := range []string{"--state bad", "--active --state running", "--limit 0", "--limit -1", "demo", "--workflow", "--workflow --json"} {
		if _, _, err := parseHistory(strings.Fields(s)); !errors.Is(err, errUsage) {
			t.Errorf("accepted %s", s)
		}
	}
}
func TestHistoryText(t *testing.T) {
	var b bytes.Buffer
	start := float64(1)
	end := float64(61)
	err := printHistory(&b, workflow.History{GeneratedAt: 121, Runs: []workflow.HistoryRun{
		{Workflow: "demo", RunID: "run-1", State: "blocked", StartedAt: &start, Children: map[string]int{"verified": 2, "failed": 1}},
		{Workflow: "demo", RunID: "run-2", State: "completed", StartedAt: &start, FinishedAt: &end},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1970-01-01T00:00:01Z", "1 failed, 2 verified", "2m0s", "1m0s"} {
		if !strings.Contains(b.String(), want) {
			t.Error(b.String())
		}
	}
}
