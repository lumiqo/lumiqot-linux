package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServiceScope(t *testing.T) {
	names := []string{}
	for _, s := range allServices() {
		names = append(names, s.name)
	}
	if len(services) != 8 || strings.Join(names, ",") != "worker,remote,host,sessiondex,gateway,hooks,studio,notify,claude-remote,ollama,gitea,nats" {
		t.Fatal(names)
	}
}

func TestSystemServiceActions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("HOME", dir)
	log := filepath.Join(dir, "args")
	t.Setenv("ARGS", log)
	for cmd, script := range map[string]string{
		"sudo":      "printf '%s\\n' \"$*\" > \"$ARGS\"",
		"systemctl": "printf 'LoadState=loaded\\nActiveState=active\\nUnitFileState=disabled\\n'",
	} {
		if err := os.WriteFile(filepath.Join(dir, cmd), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	for name, unit := range map[string]string{"nats": "lumiqo-nats.service", "ollama": "ollama.service"} {
		s := systemService(name, unit, func(context.Context) bool { return true })
		r := s.report(ctx)
		if r.Desired != "disabled" || r.Actual != "running" || r.Health != "healthy" || r.Converged {
			t.Fatal(r)
		}
		for action, want := range map[string]string{"enable": "enable --now", "disable": "disable --now", "start": "start", "stop": "stop", "restart": "restart"} {
			if err := s.apply(ctx, action); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(log)
			if err != nil || string(b) != "-n systemctl "+want+" "+unit+"\n" {
				t.Fatalf("%s: %s %v", name, b, err)
			}
		}
	}
	dir, err := ollamaStateDir()
	if err != nil {
		t.Fatal(err)
	}
	lock, err := lockOllama(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := systemService("ollama", "ollama.service", ollamaReady).apply(ctx, "stop"); err == nil {
		t.Fatal("ignored Ollama lock")
	}
}

func TestGiteaService(t *testing.T) {
	ctx := context.Background()
	w := newFakeGiteaWeb(t).web()
	metadata, err := w.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	metadata.InstanceID = strings.Repeat("a", 32)
	w.status = func(context.Context) (managedGiteaStatus, error) { return metadata, nil }
	id := strings.Repeat("b", 64)
	label := metadata.InstanceID
	var calls []string
	w.docker = func(_ context.Context, _ string, args ...string) (string, error) {
		if args[0] == "container" {
			return id + " " + label + " running unless-stopped", nil
		}
		if args[len(args)-1] != id {
			t.Fatalf("expected verified container ID: %v", args)
		}
		calls = append(calls, strings.Join(args[:len(args)-1], " "))
		return "", nil
	}
	w.healthy = func(context.Context, string) error { calls = append(calls, "ready"); return nil }
	s := giteaService(w)
	if r := s.report(ctx); !r.Converged || !r.Ready || !r.BootEnabled {
		t.Fatal(r)
	}
	for action, want := range map[string]string{"enable": "update --restart=unless-stopped,start,ready", "disable": "update --restart=no,stop", "start": "start,ready", "restart": "restart,ready", "stop": "stop"} {
		calls = nil
		if err := s.apply(ctx, action); err != nil {
			t.Fatal(err)
		}
		if strings.Join(calls, ",") != want {
			t.Fatal(calls)
		}
	}
	calls = nil
	label = strings.Repeat("c", 32)
	if err := s.apply(ctx, "stop"); err == nil || len(calls) > 0 {
		t.Fatal("changed unrelated container")
	}
}
