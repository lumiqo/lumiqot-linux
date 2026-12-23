package hooks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func writeHook(t *testing.T, root, id, script string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(root, id)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	// Rename into place so the server never executes a file open for writing.
	temp := filepath.Join(t.TempDir(), "hook")
	if err := os.WriteFile(temp, []byte("#!/bin/sh\n"+script+"\n"), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temp, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	if found, err := Scan(filepath.Join(root, "missing")); err != nil || found != nil {
		t.Fatal(found, err)
	}
	target := writeHook(t, root, "repository.pushed/taskdex", "", 0700)
	writeHook(t, root, "repository.pushed/off", "", 0600)
	writeHook(t, root, "repository.pushed/.hidden", "", 0700)
	writeHook(t, root, "repository.pushed/lib/helper", "", 0700)
	writeHook(t, root, "issue.*/any", "", 0700)
	writeHook(t, root, "README", "", 0700)
	if err := os.Symlink(target, filepath.Join(root, "repository.pushed/link.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere", filepath.Join(root, "repository.pushed/dangling")); err != nil {
		t.Fatal(err)
	}
	found, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range found {
		got = append(got, h.ID()+"="+h.State)
	}
	want := "issue.*/any=invalid name,repository.pushed/dangling=not executable,repository.pushed/link.sh=ready," +
		"repository.pushed/off=not executable,repository.pushed/taskdex=ready"
	if strings.Join(got, ",") != want {
		t.Fatal(got)
	}
	if h, err := Find(root, "repository.pushed/taskdex"); err != nil || h.Subject() != "lumiqo.events.repository.pushed" {
		t.Fatal(h, err)
	}
	for _, id := range []string{"repository.pushed/off", "repository.pushed/none"} {
		if _, err := Find(root, id); err == nil {
			t.Fatal(id)
		}
	}
}

func TestExec(t *testing.T) {
	root := t.TempDir()
	run := func(ctx context.Context, script, payload string) (string, error) {
		writeHook(t, root, "issue.started/test", script, 0700)
		h, err := Find(root, "issue.started/test")
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err = Exec(ctx, h, []byte(payload), 3, 200*time.Millisecond, &out, &out)
		return out.String(), err
	}
	ctx := context.Background()
	out, err := run(ctx, `echo "$LUMIQOT_HOOK $LUMIQOT_EVENT $LUMIQOT_EVENT_ID $LUMIQOT_EVENT_ATTEMPT"; cat`, `{"event_id":"E1"}`)
	if err != nil || out != "issue.started/test issue.started E1 3\n{\"event_id\":\"E1\"}" {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := run(ctx, "exit 7", "{}"); err == nil || !strings.Contains(err.Error(), "7") {
		t.Fatal(err)
	}
	if _, err := run(ctx, "exit 0", "not json"); err == nil {
		t.Fatal("accepted invalid JSON")
	}
	// Unread stdin is not a failure.
	if _, err := run(ctx, "exit 0", `{"x":"`+strings.Repeat("a", 1<<20)+`"}`); err != nil {
		t.Fatal(err)
	}
	// A hook that ignores SIGTERM is killed with its children.
	limited, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := run(limited, "trap '' TERM; sleep 30; sleep 30", "{}"); !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 4*time.Second {
		t.Fatal(err, time.Since(started))
	}
}

func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if check() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestServe(t *testing.T) {
	binary, err := exec.LookPath("nats-server")
	if err != nil {
		t.Skip("nats-server is not installed")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	url := fmt.Sprintf("nats://127.0.0.1:%d", port)
	store := t.TempDir()
	startBroker := func() *exec.Cmd {
		cmd := exec.Command(binary, "-a", "127.0.0.1", "-p", fmt.Sprint(port), "--auth", "secret", "-js", "-sd", store)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return cmd
	}

	root, out := t.TempDir(), t.TempDir()
	server := NewServer(root, func() (string, string, error) { return url, "secret", nil })
	server.Rescan, server.Reconnect = 50*time.Millisecond, 50*time.Millisecond
	server.ForgetAfter, server.Grace = 300*time.Millisecond, 200*time.Millisecond
	server.Backoff = []time.Duration{50 * time.Millisecond, 50 * time.Millisecond}
	serve := func() func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); server.Run(ctx) }()
		return func() {
			cancel()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("server did not stop")
			}
		}
	}
	lines := func(name string) []string {
		data, _ := os.ReadFile(filepath.Join(out, name))
		return strings.Fields(string(data))
	}
	record := func(name string) string {
		return `echo "$LUMIQOT_EVENT_ID:$LUMIQOT_EVENT_ATTEMPT" >> ` + filepath.Join(out, name)
	}

	// The service starts before its broker.
	stop := serve()
	time.Sleep(150 * time.Millisecond)
	broker := startBroker()
	defer func() { broker.Process.Kill(); broker.Wait() }()
	var nc *nats.Conn
	eventually(t, "broker", func() bool {
		nc, err = nats.Connect(url, nats.Token("secret"), nats.MaxReconnects(-1), nats.ReconnectWait(50*time.Millisecond))
		return err == nil
	})
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	stream, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: streamName, Subjects: []string{"lumiqo.events.>"}})
	if err != nil {
		t.Fatal(err)
	}
	publish := func(event, id string) {
		t.Helper()
		eventually(t, "publish "+id, func() bool {
			_, err := js.Publish(ctx, SubjectPrefix+event, []byte(`{"event_id":"`+id+`"}`), jetstream.WithMsgID(id))
			return err == nil
		})
	}
	exists := func(id string) bool {
		_, err := stream.Consumer(ctx, consumerName(root, id))
		return err == nil
	}

	publish("repository.pushed", "old")
	writeHook(t, root, "repository.pushed/good", record("good"), 0700)
	writeHook(t, root, "repository.pushed/bad", record("bad")+"; exit 1", 0700)
	writeHook(t, root, "repository.pushed/off", record("off"), 0600)
	writeHook(t, root, "issue.started/other", record("other"), 0700)
	eventually(t, "consumers", func() bool {
		return exists("repository.pushed/good") && exists("repository.pushed/bad") && exists("issue.started/other")
	})
	publish("repository.pushed", "a")
	publish("repository.pushed", "b")
	eventually(t, "both hooks", func() bool { return len(lines("good")) == 2 && len(lines("bad")) == 6 })
	time.Sleep(300 * time.Millisecond)
	if got := strings.Join(lines("good"), " "); got != "a:1 b:1" {
		t.Fatal(got) // New hooks skip earlier events. Failures elsewhere do not repeat it.
	}
	if n := len(lines("bad")); n != 6 {
		t.Fatalf("retried past the limit: %d", n)
	}
	if len(lines("off")) != 0 || len(lines("other")) != 0 {
		t.Fatal("ran an unrelated hook")
	}
	last, err := LastEvent(ctx, url, "secret", Hook{Event: "repository.pushed"})
	if err != nil || string(last) != `{"event_id":"b"}` {
		t.Fatal(string(last), err)
	}

	// Events published while the service is down are delivered later, and a
	// shutdown returns the running event.
	writeHook(t, root, "issue.started/other", record("other")+`; [ "$LUMIQOT_EVENT_ATTEMPT" -gt 1 ] || sleep 30`, 0700)
	publish("issue.started", "c")
	eventually(t, "slow hook", func() bool { return len(lines("other")) == 1 })
	stop()
	publish("repository.pushed", "d")
	if err := os.Remove(filepath.Join(root, "repository.pushed/bad")); err != nil {
		t.Fatal(err)
	}
	stop = serve()
	defer func() { stop() }()
	eventually(t, "delivery after restart", func() bool {
		return strings.Join(lines("good"), " ") == "a:1 b:1 d:1" && strings.Join(lines("other"), " ") == "c:1 c:2"
	})
	eventually(t, "removal of a hook deleted while stopped", func() bool { return !exists("repository.pushed/bad") })

	// The connection survives a broker restart.
	broker.Process.Kill()
	broker.Wait()
	broker = startBroker()
	publish("repository.pushed", "e")
	eventually(t, "delivery after broker restart", func() bool { return len(lines("good")) == 4 })

	// Disabling a running service's hook drops its position.
	if err := os.Chmod(filepath.Join(root, "repository.pushed/good"), 0600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "removal of a disabled hook", func() bool { return !exists("repository.pushed/good") })
	publish("repository.pushed", "f")
	if err := os.Chmod(filepath.Join(root, "repository.pushed/good"), 0700); err != nil {
		t.Fatal(err)
	}
	eventually(t, "consumer after enabling", func() bool { return exists("repository.pushed/good") })
	publish("repository.pushed", "g")
	eventually(t, "delivery after enabling", func() bool { return len(lines("good")) == 5 })
	if got := lines("good")[4]; got != "g:1" {
		t.Fatal(got)
	}
}
