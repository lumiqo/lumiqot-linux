package issuewait

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func TestRepositoryConversion(t *testing.T) {
	if got := WorkerRepository(ProviderGitea, "lumiqo/myrepo"); got != "lumiqo.gitea/myrepo" {
		t.Fatal(got)
	}
	if p, r := CLIRepository("lumiqo.gitea/myrepo"); p != ProviderGitea || r != "lumiqo/myrepo" {
		t.Fatal(p, r)
	}
	if p, r := CLIRepository("lumiqo/myrepo"); p != ProviderGitHub || r != "lumiqo/myrepo" {
		t.Fatal(p, r)
	}
	if got := WorkerRepository(ProviderGitHub, "a/b"); got != "a/b" {
		t.Fatal(got)
	}
}

func TestParseRef(t *testing.T) {
	hosts := []string{"127.0.0.1:3031"}
	cases := map[string]Ref{
		"https://github.com/o/r/issues/3": {ProviderGitHub, "o/r", 3, 0},
		"o/r#4":                           {ProviderGitHub, "o/r", 4, 0},
		"http://127.0.0.1:3031/lumiqo/myrepo/issues/5": {ProviderGitea, "lumiqo.gitea/myrepo", 5, 0},
		"lumiqo.gitea/myrepo#6":                        {ProviderGitea, "lumiqo.gitea/myrepo", 6, 0},
	}
	for in, want := range cases {
		got, err := ParseRef(in, hosts)
		if err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	for _, in := range []string{"", "x", "https://example.com/o/r/issues/1", "o/r#0", "o/r/issues/1"} {
		if _, err := ParseRef(in, hosts); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestRepoProvider(t *testing.T) {
	hosts := []string{"127.0.0.1:3031"}
	for in, want := range map[string][2]string{
		"lumiqo.gitea/x":                 {ProviderGitea, "lumiqo/x"},
		"http://127.0.0.1:3031/lumiqo/x": {ProviderGitea, "lumiqo/x"},
		"o/r":                            {ProviderGitHub, "o/r"},
		"https://github.com/o/r":         {ProviderGitHub, "o/r"},
	} {
		if p, r := RepoProvider(in, hosts); p != want[0] || r != want[1] {
			t.Errorf("%s: %s %s", in, p, r)
		}
	}
}

func TestExitCodes(t *testing.T) {
	for result, want := range map[string]int{
		"implemented": 0, "answered": 0, "pending": 2, "implemented_pending": 2, "stopped": 2,
		"failed": 3, "abandoned": 3, "invalid": 3, "new_thing": 5, "": 5,
	} {
		if got := ExitCode(result); got != want {
			t.Errorf("%s: %d", result, got)
		}
	}
	if Worst(0, 2, 3) != 3 || Worst(0, 2) != 2 || Worst(0, 4, 2) != 4 || Worst(3, 1) != 1 || Worst() != 0 || Worst(3, 5) != 5 {
		t.Error("Worst")
	}
}

func ev(id, typ string, repoID int64, repo string, n int, result string) []byte {
	return []byte(fmt.Sprintf(`{"event_id":%q,"type":%q,"provider":"github","repository":%q,"repository_id":%d,"issue_number":%d,"result":%q}`,
		id, "lumiqo.events.issue."+typ, repo, repoID, n, result))
}

func TestTrackerMatchingAndDedup(t *testing.T) {
	refs := []Ref{{ProviderGitHub, "o/r", 1, 10}, {ProviderGitHub, "o/r", 2, 0}}
	tr := NewTracker(refs, false)
	// Renamed repository: ID wins over the name.
	if o := tr.Handle(ev("a", "turn_finished", 10, "o/renamed", 1, "implemented")); o == nil || o.Code != 0 {
		t.Fatal(o)
	}
	// Same name but a different ID is another repository.
	if tr.Handle(ev("b", "turn_finished", 11, "o/r", 1, "failed")) != nil {
		t.Fatal("matched")
	}
	// Name fallback when the event has no ID.
	tr.Handle(ev("c", "started", 0, "o/r", 2, ""))
	if tr.Outcomes[1].Progress != "started" {
		t.Fatal(tr.Outcomes[1].Progress)
	}
	if tr.Finished() {
		t.Fatal("finished early")
	}
	// Duplicate event IDs are ignored, even for another issue state.
	if tr.Handle(ev("a", "turn_finished", 10, "o/renamed", 2, "failed")) != nil {
		t.Fatal("duplicate processed")
	}
	if o := tr.Handle(ev("d", "turn_finished", 0, "o/r", 2, "pending")); o == nil || o.Code != 2 {
		t.Fatal(o)
	}
	if !tr.Finished() || tr.Code(nil) != 2 {
		t.Fatal(tr.Code(nil))
	}
	// Only the first turn_finished counts.
	if tr.Handle(ev("e", "turn_finished", 0, "o/r", 2, "failed")) != nil {
		t.Fatal("second finish")
	}
	// Other providers do not match.
	other := NewTracker([]Ref{{ProviderGitea, "o.gitea/r", 1, 0}}, false)
	if other.Handle(ev("f", "turn_finished", 0, "o.gitea/r", 1, "implemented")) != nil {
		t.Fatal("provider ignored")
	}
}

func TestTrackerAny(t *testing.T) {
	tr := NewTracker([]Ref{{ProviderGitHub, "o/r", 1, 0}, {ProviderGitHub, "o/r", 2, 0}}, true)
	first := tr.Handle(ev("a", "turn_finished", 0, "o/r", 2, "failed"))
	if !tr.Finished() || tr.Code(first) != 3 {
		t.Fatal()
	}
	if NewTracker(nil, true).Code(nil) != ExitTimeout {
		t.Fatal()
	}
}

func broker(t *testing.T) (string, string) {
	binary, err := exec.LookPath("nats-server")
	if err != nil {
		t.Skip("nats-server is not installed")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cmd := exec.Command(binary, "-a", "127.0.0.1", "-p", fmt.Sprint(port), "--auth", "secret", "-js", "-sd", t.TempDir())
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	url := fmt.Sprintf("nats://127.0.0.1:%d", port)
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if nc, err := nats.Connect(url, nats.Token("secret")); err == nil {
			nc.Close()
			return url, "secret"
		}
	}
	t.Fatal("broker did not start")
	return "", ""
}

func TestWaitWithBroker(t *testing.T) {
	url, token := broker(t)
	nc, err := nats.Connect(url, nats.Token(token))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, _ := jetstream.New(nc)
	ctx := context.Background()
	if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: StreamName, Subjects: []string{"lumiqo.events.>"}}); err != nil {
		t.Fatal(err)
	}
	publish := func(id, typ string, n int, result string) {
		t.Helper()
		if _, err := js.Publish(ctx, "lumiqo.events.issue."+typ, ev(id, typ, 0, "o/r", n, result)); err != nil {
			t.Fatal(err)
		}
	}
	before := time.Now().Add(-time.Minute)
	publish("1", "turn_finished", 1, "implemented") // before the subscription
	publish("2", "turn_finished", 9, "failed")      // another issue

	refs := []Ref{{ProviderGitHub, "o/r", 1, 0}, {ProviderGitHub, "o/r", 2, 0}}
	go func() {
		time.Sleep(500 * time.Millisecond)
		publish("3", "turn_finished", 2, "pending")
	}()
	tr, code, err := Wait(ctx, url, token, refs, Options{Timeout: 20 * time.Second, Since: before})
	if err != nil || code != ExitAwait || !tr.Finished() {
		t.Fatal(code, err)
	}

	// An event older than --since is not seen; the wait times out.
	tr, code, err = Wait(ctx, url, token, []Ref{{ProviderGitHub, "o/r", 1, 0}}, Options{Timeout: 700 * time.Millisecond, Since: time.Now().Add(time.Minute)})
	if err != nil || code != ExitTimeout || tr.Finished() {
		t.Fatal(code, err)
	}

	// --any ends at the first issue.
	_, code, err = Wait(ctx, url, token, refs, Options{Any: true, Timeout: 20 * time.Second, Since: before})
	if err != nil || code != ExitOK {
		t.Fatal(code, err)
	}
}
