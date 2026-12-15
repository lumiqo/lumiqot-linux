package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServicePreferenceAndConvergence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	actual := "stopped"
	s := services[0]
	s.start = func(context.Context, bool) error { actual = "running"; return nil }
	s.stop = func(context.Context) error { actual = "stopped"; return nil }
	s.status = func(context.Context) serviceStatus {
		if actual == "running" {
			return serviceStatus{Actual: actual, Health: "healthy", BootEnabled: true}
		}
		return serviceStatus{Actual: actual, Health: "not_applicable"}
	}
	ctx := context.Background()
	check := func(wantDesired, wantActual, wantHealth string, converged bool) {
		t.Helper()
		report := s.report(ctx)
		if report.Desired != wantDesired || report.Actual != wantActual || report.Health != wantHealth || report.Converged != converged {
			t.Fatalf("unexpected service report: %+v", report)
		}
	}
	check("enabled", "stopped", "not_applicable", false)
	if err := serviceCommand([]string{"check-enabled", "worker"}); err != nil {
		t.Fatal("systemd boot guard rejected a fresh Worker")
	}
	for _, enabled := range []bool{true, true, false, false} {
		if err := s.setEnabled(enabled); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := s.converge(ctx); err != nil {
				t.Fatal(err)
			}
		}
		bootErr := serviceCommand([]string{"check-enabled", "worker"})
		if (bootErr == nil) != enabled {
			t.Fatalf("unit boot guard disagrees with preference: %v", bootErr)
		}
		if enabled {
			check("enabled", "running", "healthy", true)
			if err := s.stop(ctx); err != nil {
				t.Fatal(err)
			}
			check("enabled", "stopped", "not_applicable", false)
		} else {
			check("disabled", "stopped", "not_applicable", true)
		}
	}
	path, err := preferencePath(s)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("preference permissions: %s", info.Mode())
	}
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := serviceCommand([]string{"check-enabled", "worker"}); err == nil {
		t.Fatal("systemd boot guard accepted an invalid preference")
	}
	check("unknown", "stopped", "not_applicable", false)
}

func TestMixedServicePreferencesAndHealth(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	worker := services[0]
	if err := worker.setEnabled(false); err != nil {
		t.Fatal(err)
	}
	worker.status = func(context.Context) serviceStatus {
		return serviceStatus{Actual: "stopped", Health: "not_applicable"}
	}
	another := managedService{name: "example", unit: "lumiqot-example.service", defaultEnabled: true,
		status: func(context.Context) serviceStatus {
			return serviceStatus{Actual: "running", Health: "healthy", BootEnabled: true}
		}}
	managed := []managedService{worker, another}
	ctx := context.Background()
	if report := aggregateStatus(ctx, managed); report.State != "healthy" || !report.Ready || !report.Converged || len(report.Services) != 2 {
		t.Fatalf("mixed converged state: %+v", report)
	}
	if err := another.setEnabled(false); err != nil {
		t.Fatal(err)
	}
	if report := aggregateStatus(ctx, managed); report.State != "partial" || report.Ready || report.Converged ||
		report.Services[workerUnit].Health != "not_applicable" || report.Services[another.unit].Health != "healthy" {
		t.Fatalf("mixed process health and intent: %+v", report)
	}
}

func TestPreferenceRequestWaitsForPackageTransaction(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), ".update.lock")
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	s := services[0]
	if err := s.setEnabled(false); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	transaction, err := lockLifecycle(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Close()
	busy, cancelBusy := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancelBusy()
	if lock, err := lockLifecycle(busy, path); !errors.Is(err, context.DeadlineExceeded) {
		if lock != nil {
			lock.Close()
		}
		t.Fatalf("concurrent request did not honor the transaction: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		lock, err := lockLifecycle(ctx, path)
		if err == nil {
			defer lock.Close()
			err = s.setEnabled(true)
		}
		done <- err
	}()
	if enabled, err := s.enabled(); enabled || err != nil {
		t.Fatalf("intent changed during transaction: %t, %v", enabled, err)
	}
	if err := transaction.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if enabled, err := s.enabled(); !enabled || err != nil {
		t.Fatalf("queued preference failed to persist: %t, %v", enabled, err)
	}
}

func TestHostDefaultAndSavedPreference(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, s := range services {
		if s.name != "host" {
			continue
		}
		if err := serviceCommand([]string{"check-enabled", "host"}); err != nil {
			t.Fatalf("Host should start on first install: %v", err)
		}
		if err := s.setEnabled(false); err != nil {
			t.Fatal(err)
		}
		if err := serviceCommand([]string{"check-enabled", "host"}); err == nil {
			t.Fatal("Host ignored saved disabled preference")
		}
		return
	}
	t.Fatal("Host missing from service manifest")
}

func TestManualServiceActions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	s := services[0]
	var calls string
	s.stop = func(context.Context) error { calls += "stop "; return nil }
	s.start = func(_ context.Context, armBoot bool) error {
		if armBoot {
			t.Fatal("manual start armed boot")
		}
		calls += "start "
		return serviceCommand([]string{"check-enabled", s.name})
	}
	for _, enabled := range []bool{false, true} {
		if err := s.setEnabled(enabled); err != nil {
			t.Fatal(err)
		}
		for action, want := range map[string]string{"start": "start ", "stop": "stop ", "restart": "stop start "} {
			calls = ""
			if err := s.apply(ctx, action); err != nil {
				t.Fatal(err)
			}
			if calls != want {
				t.Fatalf("%s called %q", action, calls)
			}
			if got, err := s.enabled(); err != nil || got != enabled {
				t.Fatalf("%s changed preference: %v %v", action, got, err)
			}
			if err := serviceCommand([]string{"check-enabled", s.name}); (err == nil) != enabled {
				t.Fatalf("boot guard after %s: %v", action, err)
			}
		}
	}
}

func TestManualServiceFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	s := services[0]
	if err := s.setEnabled(false); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("failed")
	s.stop = func(context.Context) error { return failure }
	s.start = func(context.Context, bool) error { t.Fatal("started after failed stop"); return nil }
	if err := s.apply(ctx, "restart"); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	s.start = func(context.Context, bool) error { return failure }
	if err := s.apply(ctx, "start"); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if err := serviceCommand([]string{"check-enabled", s.name}); err == nil {
		t.Fatal("failed manual start left boot enabled")
	}
}

func TestServiceList(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	managed := append([]managedService(nil), services...)
	for i := range managed {
		managed[i].status = func(context.Context) serviceStatus { return serviceStatus{Actual: "stopped", Health: "not_applicable"} }
	}
	var out bytes.Buffer
	if err := listServices(context.Background(), &out, serviceEntries(managed), true); err != nil {
		t.Fatal(err)
	}
	var reports map[string]serviceStatus
	if err := json.Unmarshal(out.Bytes(), &reports); err != nil {
		t.Fatal(err)
	}
	for _, s := range managed {
		if r := reports[s.name]; r.Actual != "stopped" || r.Converged == s.defaultEnabled {
			t.Fatalf("%s: %+v", s.name, r)
		}
	}
	out.Reset()
	if err := listServices(context.Background(), &out, serviceEntries(managed), false); err != nil {
		t.Fatal(err)
	}
	for _, s := range managed {
		if !bytes.Contains(out.Bytes(), []byte(s.name+": desired=")) {
			t.Fatal(out.String())
		}
	}
	for _, args := range [][]string{{"list", "worker"}, {"start", "worker", "--json"}, {"restart", "bad"}, {"stop"}} {
		if err := serviceCommand(args); !errors.Is(err, errUsage) {
			t.Fatalf("%v: %v", args, err)
		}
	}
}

func TestWorkerOnlyActions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, args := range [][]string{{"resume", "nats"}, {"drain", "gateway"}, {"drain", "worker", "--json"}, {"restart", "ollama", "--if-enabled"}} {
		if !errors.Is(serviceCommand(args), errUsage) {
			t.Fatal(args)
		}
	}
	s := services[0]
	var calls string
	if err := s.setEnabled(false); err != nil {
		t.Fatal(err)
	}
	s.drain = func(context.Context) error { calls += "drain "; return nil }
	s.stop = func(context.Context) error { calls += "stop "; return nil }
	s.start = func(context.Context, bool) error { calls += "start "; return nil }
	ctx := context.Background()
	if err := s.apply(ctx, "drain"); err != nil {
		t.Fatal(err)
	}
	if err := s.apply(ctx, "restart-if-enabled"); err != nil || calls != "drain " {
		t.Fatal(calls, err)
	}
	if err := s.setEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := s.apply(ctx, "restart-if-enabled"); err != nil || calls != "drain stop start " {
		t.Fatal(calls, err)
	}
}
