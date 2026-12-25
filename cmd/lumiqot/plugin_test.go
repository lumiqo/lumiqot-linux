package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fakeImages = `[{"image":"apc/github.com/o/p:aaaa","id":"sha256:aaaa1111","identity":"github.com/o/p","created":"2026-01-02T00:00:00Z"},` +
	`{"image":"apc/github.com/o/p:bbbb","id":"sha256:bbbb2222","identity":"github.com/o/p","created":"2026-01-01T00:00:00Z"},` +
	`{"identity":"github.com/o/p","root":"/h/p"}]`

// pluginFixture provides a fake apc (recording its arguments), fake systemctl
// and systemd-run, and optionally a fake Worker on the control socket.
type pluginFixture struct {
	dir, trace, unitState string
}

func newPluginFixture(t *testing.T, usage string) *pluginFixture {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	bin := filepath.Join(dir, "bin")
	os.Mkdir(bin, 0700)
	f := &pluginFixture{dir: dir, trace: filepath.Join(dir, "trace"), unitState: filepath.Join(dir, "unit")}
	os.WriteFile(f.unitState, []byte("inactive"), 0600)
	apc := `#!/bin/sh
echo "apc $*" >> "` + f.trace + `"
case "$1" in
list) printf '%s' '` + fakeImages + `' ;;
inspect) echo '{"identity":"github.com/o/p","commit":"abc","docker":true}' ;;
remove) echo '[{"image":"x"}]' ;;
install) echo "step one" >&2; printf 'layer 1\rlayer 2\n' >&2
  if [ -n "$APC_FAIL" ]; then echo "boom" >&2; exit 1; fi
  echo '{"identity":"github.com/o/p","commit":"abc"}' ;;
esac
`
	os.WriteFile(filepath.Join(bin, "apc"), []byte(apc), 0700)
	os.WriteFile(filepath.Join(bin, "systemd-run"), []byte("#!/bin/sh\necho \"run $*\" >> \""+f.trace+"\"\necho active > \""+f.unitState+"\"\n"), 0700)
	ctl := "#!/bin/sh\nif [ \"$2\" = stop ]; then echo \"stop $*\" >> \"" + f.trace + "\"; echo inactive > \"" + f.unitState + "\"; exit 0; fi\n" +
		"printf 'LoadState=loaded\\nActiveState=%s\\nUnitFileState=static\\nMainPID=0\\nControlGroup=/x\\n' \"$(cat \"" + f.unitState + "\")\"\n"
	os.WriteFile(filepath.Join(bin, "systemctl"), []byte(ctl), 0700)
	previousCtl, previousApc := userSystemctl, apcBinary
	userSystemctl = filepath.Join(bin, "systemctl")
	apcBinary = func() (string, error) { return filepath.Join(bin, "apc"), nil }
	t.Cleanup(func() { userSystemctl, apcBinary = previousCtl, previousApc })
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if usage != "" {
		os.Mkdir(filepath.Join(dir, "lumiqot"), 0700)
		l, err := net.Listen("unix", filepath.Join(dir, "lumiqot/control.sock"))
		if err != nil {
			t.Fatal(err)
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/plugins", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(usage)) })
		mux.HandleFunc("/profiles/status", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"a":{"running":1,"active":true}}`))
		})
		mux.HandleFunc("/profiles", func(w http.ResponseWriter, r *http.Request) {
			var q struct {
				Action  string `json:"action"`
				Approve bool   `json:"approve"`
			}
			json.NewDecoder(r.Body).Decode(&q)
			if q.Action == "validate" && !q.Approve {
				w.WriteHeader(409)
				w.Write([]byte(`{"error":"needs_approval","image":"apc/x:1","id":"sha256:1","mounts":[".ssh"],"message":"approve"}`))
				return
			}
			if q.Action == "update" && !q.Approve {
				w.WriteHeader(409)
				w.Write([]byte(`{"error":"needs_approval","image":"apc/x:1","id":"sha256:1","mounts":[".ssh"],"message":"approve"}`))
				return
			}
			if q.Action == "remove" {
				w.WriteHeader(409)
				w.Write([]byte(`{"error":"profile_running","message":"running"}`))
				return
			}
			if q.Action == "validate" {
				w.Write([]byte(`{"valid":true,"profile":{}}`))
				return
			}
			w.Write([]byte(`{"a":{}}`))
		})
		srv := &http.Server{Handler: mux}
		go srv.Serve(l)
		t.Cleanup(func() { srv.Close() })
	}
	return f
}

func (f *pluginFixture) calls() string { b, _ := os.ReadFile(f.trace); return string(b) }

const usageBusy = `{"images":[{"id":"sha256:aaaa1111","image":"apc/github.com/o/p:aaaa","profiles":["blender"],"issues":[{"repo":"o/r","number":7,"state":"running"}]}],"unknown":[]}`

func TestPluginListMergesUsage(t *testing.T) {
	newPluginFixture(t, usageBusy)
	var out bytes.Buffer
	if err := pluginCommand([]string{"list", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	var items []struct {
		ID       string
		Root     string
		Profiles []string
		Issues   []map[string]any
		Known    *bool `json:"usageKnown"`
	}
	if err := json.Unmarshal(out.Bytes(), &items); err != nil || len(items) != 3 {
		t.Fatal(err, out.String())
	}
	if len(items[0].Profiles) != 1 || items[0].Profiles[0] != "blender" || len(items[0].Issues) != 1 || !*items[0].Known {
		t.Fatalf("%+v", items[0])
	}
	if items[1].Profiles == nil || len(items[1].Profiles) != 0 || len(items[1].Issues) != 0 {
		t.Fatalf("%+v", items[1])
	}
	if items[2].Known != nil {
		t.Fatalf("host entry decorated: %+v", items[2])
	}
}

func TestPluginListWithoutWorker(t *testing.T) {
	newPluginFixture(t, "")
	var out bytes.Buffer
	if err := pluginCommand([]string{"list", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"usageKnown":false`) {
		t.Fatal(out.String())
	}
}

func exitOf(t *testing.T, err error) *exitCodeError {
	var exit *exitCodeError
	if !errors.As(err, &exit) {
		t.Fatalf("not an exit error: %v", err)
	}
	return exit
}

func TestPluginRemoveRefusesInUse(t *testing.T) {
	f := newPluginFixture(t, usageBusy)
	for _, target := range []string{"apc/github.com/o/p:aaaa", "sha256:aaaa1111", "aaaa1111", "github.com/o/p"} {
		err := pluginCommand([]string{"remove", "--json", target}, nil, &bytes.Buffer{})
		exit := exitOf(t, err)
		if exit.Code != exitPluginInUse || !strings.Contains(exit.Message, "Profile blender") || !strings.Contains(exit.Message, "o/r#7") {
			t.Fatalf("%s: %+v", target, exit)
		}
	}
	if strings.Contains(f.calls(), "apc remove") {
		t.Fatal("apc remove ran for an image in use")
	}
	// The unused image and the older images may go; --keep-latest keeps the busy newest one.
	var out bytes.Buffer
	if err := pluginCommand([]string{"remove", "--json", "--dry-run", "apc/github.com/o/p:bbbb"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if err := pluginCommand([]string{"remove", "--json", "--keep-latest", "github.com/o/p"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	c := f.calls()
	if !strings.Contains(c, "apc remove --json --dry-run apc/github.com/o/p:bbbb") || !strings.Contains(c, "apc remove --json --keep-latest github.com/o/p") {
		t.Fatal(c)
	}
}

func TestPluginRemoveWorkerUnreachable(t *testing.T) {
	f := newPluginFixture(t, "")
	exit := exitOf(t, pluginCommand([]string{"remove", "--json", "github.com/o/p"}, nil, &bytes.Buffer{}))
	if exit.Code != exitPluginInUse || !strings.Contains(exit.Message, "worker_unreachable") {
		t.Fatal(exit)
	}
	if strings.Contains(f.calls(), "apc remove") {
		t.Fatal("removed without Worker")
	}
	if err := pluginCommand([]string{"remove", "--json", "--force", "github.com/o/p"}, nil, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.calls(), "apc remove --json github.com/o/p") {
		t.Fatal(f.calls())
	}
}

func TestPluginRemoveUnknownUsageNeedsForce(t *testing.T) {
	newPluginFixture(t, `{"images":[],"unknown":[{"repo":"o/r","number":1,"state":"queued"}]}`)
	exit := exitOf(t, pluginCommand([]string{"remove", "--json", "github.com/o/p"}, nil, &bytes.Buffer{}))
	if !strings.Contains(exit.Message, "usage_unknown") {
		t.Fatal(exit)
	}
}

func TestPluginInspectPassthrough(t *testing.T) {
	f := newPluginFixture(t, "")
	var out bytes.Buffer
	if err := pluginCommand([]string{"inspect", "--version", "v1", "github.com/o/p", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"commit":"abc"`) || !strings.Contains(f.calls(), "apc inspect --version v1 github.com/o/p") {
		t.Fatal(out.String(), f.calls())
	}
	if err := pluginCommand([]string{"inspect", "github.com/o/p"}, nil, &out); !errors.Is(err, errUsage) {
		t.Fatal(err)
	}
}

func jobStatus(t *testing.T) map[string]any {
	var out bytes.Buffer
	if err := pluginCommand([]string{"status", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(out.Bytes(), &m); err != nil {
		t.Fatal(err, out.String())
	}
	return m
}

func TestPluginInstallJobLifecycle(t *testing.T) {
	f := newPluginFixture(t, "")
	if jobStatus(t)["state"] != "idle" {
		t.Fatal("expected idle")
	}
	if err := pluginCommand([]string{"install", "--version", "v2", "--update", "github.com/o/p"}, nil, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if c := f.calls(); !strings.Contains(c, "--unit="+pluginJobUnit) || !strings.Contains(c, "plugin _run github.com/o/p --version v2 --update") {
		t.Fatal(c)
	}
	// A fresh caller sees the running job; a second install is refused.
	if jobStatus(t)["state"] != "running" {
		t.Fatal("not running")
	}
	if err := pluginCommand([]string{"install", "github.com/o/p"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("second install accepted")
	}
	// The unit does the work.
	if err := runPluginJob([]string{"github.com/o/p", "--version", "v2", "--update"}); err != nil {
		t.Fatal(err)
	}
	if c := f.calls(); !strings.Contains(c, "apc install --json --update --version v2 github.com/o/p") {
		t.Fatal(c)
	}
	st := jobStatus(t)
	log, _ := json.Marshal(st["log"])
	if st["state"] != "succeeded" || !strings.Contains(string(log), "layer 1") || !strings.Contains(string(log), "layer 2") || !strings.Contains(string(log), "step one") {
		t.Fatalf("%v", st)
	}
	if res, _ := json.Marshal(st["result"]); !strings.Contains(string(res), `"commit":"abc"`) {
		t.Fatalf("%v", st)
	}
	// A finished job allows the next one.
	os.WriteFile(f.unitState, []byte("inactive"), 0600)
	if err := pluginCommand([]string{"install", "github.com/o/p"}, nil, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
}

func TestPluginInstallFailureCancelAndInterruption(t *testing.T) {
	f := newPluginFixture(t, "")
	t.Setenv("APC_FAIL", "1")
	if err := runPluginJob([]string{"github.com/o/p"}); err == nil {
		t.Fatal("failure expected")
	}
	if st := jobStatus(t); st["state"] != "failed" || st["status"] != "boom" || st["result"] != nil {
		t.Fatalf("%v", st)
	}
	if err := pluginCommand([]string{"install", "github.com/o/p"}, nil, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := pluginCommand([]string{"cancel"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.calls(), "stop --user "+pluginJobUnit) && !strings.Contains(f.calls(), "stop") {
		t.Fatal(f.calls())
	}
	if st := jobStatus(t); st["state"] != "cancelled" {
		t.Fatalf("%v", st)
	}
	// The unit vanishing while running (reboot, crash) is a failure.
	if err := pluginCommand([]string{"install", "github.com/o/p"}, nil, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(f.unitState, []byte("inactive"), 0600)
	if st := jobStatus(t); st["state"] != "failed" || !strings.Contains(st["status"].(string), "interrupted") {
		t.Fatalf("%v", st)
	}
}

func TestProfileApprovalError(t *testing.T) {
	newPluginFixture(t, usageBusy)
	for _, action := range []string{"update", "validate"} {
		var out bytes.Buffer
		err := profileCommand([]string{action, "p"}, strings.NewReader(`{"harness":"codex"}`), &out)
		exit := exitOf(t, err)
		var body map[string]any
		if exit.Code != exitNeedsApproval || json.Unmarshal([]byte(exit.Message), &body) != nil || body["error"] != "needs_approval" || body["id"] != "sha256:1" {
			t.Fatalf("%s: %+v", action, exit)
		}
		if out.Len() != 0 {
			t.Fatal("stdout must stay empty", out.String())
		}
	}
	var out bytes.Buffer
	if err := profileCommand([]string{"update", "--approve", "p"}, strings.NewReader(`{"harness":"codex"}`), &out); err != nil || out.String() != "{\"a\":{}}\n" {
		t.Fatal(err, out.String())
	}
	// Other refusals stay plain errors.
	err := profileCommand([]string{"remove", "p"}, nil, &out)
	var exit *exitCodeError
	if err == nil || errors.As(err, &exit) || !strings.Contains(err.Error(), "running") {
		t.Fatal(err)
	}
}

func TestProfileStatusAndValidate(t *testing.T) {
	newPluginFixture(t, usageBusy)
	var out bytes.Buffer
	if err := profileCommand([]string{"status", "--json"}, nil, &out); err != nil || out.String() != "{\"a\":{\"running\":1,\"active\":true}}\n" {
		t.Fatal(err, out.String())
	}
	out.Reset()
	if err := profileCommand([]string{"validate", "--approve", "p"}, nil, &out); !errors.Is(err, errUsage) {
		t.Fatal(err)
	}
}
