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
	"syscall"
	"testing"
	"time"
)

const chatTestImage = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// chatFixture serves profiles as Worker and records the Isolator commands. The
// fake Isolator writes a session file, so the session is kept.
func chatFixture(t *testing.T, profiles *string) (work string, logged func() string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_RUNTIME_DIR", home)
	work = filepath.Join(home, "work")
	for _, dir := range []string{work, filepath.Join(home, "lumiqot")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("unix", filepath.Join(home, "lumiqot/control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/profiles", func(w http.ResponseWriter, _ *http.Request) {
		if *profiles == "" {
			http.Error(w, "worker is not ready", 503)
			return
		}
		w.Write([]byte(*profiles))
	})
	mux.HandleFunc("/profiles/status", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"blender":{"active":true},"bridge":{"active":true},"off":{"active":false},"host":{"active":true},"codex":{"active":true}}`))
	})
	server := &http.Server{Handler: mux}
	go server.Serve(l)
	t.Cleanup(func() { server.Close() })
	log := filepath.Join(home, "log")
	t.Setenv("FAKE_LOG", log)
	fakeChatIsolator(t, `echo "$*" >>"$FAKE_LOG"
case "$1 $2" in
"gpu check") exit "${FAKE_GPU:-0}";;
"plugin inspect") echo '{"id":"`+chatTestImage+`","identity":"x","skills":["demo"]}'; exit 0;;
esac
while [ $# -gt 0 ]; do [ "$1" != --session-dir ] || echo '{}' >"$2/s.jsonl"; shift; done
exit "${FAKE_EXIT:-0}"
`)
	previous := chatStateRoot
	chatStateRoot = t.TempDir()
	t.Cleanup(func() { chatStateRoot = previous })
	return work, func() string {
		data, _ := os.ReadFile(log)
		os.Remove(log)
		return string(data)
	}
}

func TestChatProfiles(t *testing.T) {
	profiles := `{
		"blender":{"harness":"pi","provider":"anthropic","model":"anthropic/sonnet","effort":"high","runtime":"docker","plugin":{"image":"apc/x:1","id":"` + chatTestImage + `"},"gpu_access":true,"description":"3D"},
		"bridge":{"harness":"pi","provider":"ollama","model":"qwen:latest","effort":"none","runtime":"docker","network":"closed","gpu":{"ollama":"http://h","model":"qwen:latest","min_free_vram":"12GiB"}},
		"off":{"harness":"pi","provider":"a","runtime":"docker"},"host":{"harness":"pi","provider":"a"},"codex":{"harness":"codex","runtime":"docker"}}`
	work, logged := chatFixture(t, &profiles)
	var out bytes.Buffer
	if err := profileCommand([]string{"chat", "list", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != `[{"name":"blender","description":"3D","provider":"anthropic","model":"sonnet","effort":"high","plugin":"apc/x:1","gpu":true},{"name":"bridge","provider":"ollama","model":"qwen:latest","effort":"none"}]` {
		t.Fatal(got)
	}
	run := func(name, file string) error {
		return profileCommand([]string{"chat", "_run", name, work, file}, nil, &out)
	}
	check := func(line string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(line, want) {
				t.Errorf("missing %q in %s", want, line)
			}
		}
	}
	if err := run("blender", ""); err != nil {
		t.Fatal(err)
	}
	line := logged()
	check(line, "plugin inspect "+chatTestImage, "--network bridge --plugin --image "+chatTestImage+" --tools-image lumiqot-ai:latest --gpu ", "--pi-provider anthropic",
		"-- /opt/lumiqot-ai/bin/pi --mode rpc", "--provider anthropic --model sonnet --thinking high", "--skill /opt/plugin/skills/demo")
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(work), chatProfileRoot, "chat-*/s.jsonl"))
	if len(files) != 1 {
		t.Fatal(files)
	}

	// Reopening uses the stored settings, even without Worker, and leaves the
	// model of the session alone.
	saved := profiles
	profiles = ""
	if err := run("", files[0]); err != nil {
		t.Fatal(err)
	}
	line = logged()
	check(line, "--image "+chatTestImage, "--gpu", "--session "+files[0])
	if strings.Contains(line, "--model") || strings.Contains(line, "--thinking") {
		t.Error(line)
	}
	if err := run("blender", ""); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Error(err)
	}
	profiles = saved

	if err := run("bridge", ""); err != nil {
		t.Fatal(err)
	}
	line = logged()
	check(line, "gpu check --ollama http://h --model qwen:latest --min-free-vram 12GiB", "run --network closed --cwd ", "-- pi --mode rpc", "--thinking off")
	if strings.Contains(line, "--image") || strings.Contains(line, "--plugin") {
		t.Error(line)
	}

	t.Setenv("FAKE_EXIT", "124")
	var expired *exitCodeError
	if err := run("", files[0]); !errors.As(err, &expired) || expired.Code != exitChatExpired {
		t.Error("expiry not reported", err)
	}
	t.Setenv("FAKE_EXIT", "0")

	before, _ := filepath.Glob(filepath.Join(filepath.Dir(work), chatProfileRoot, "*"))
	t.Setenv("FAKE_GPU", "1")
	var exit *exitCodeError
	if err := run("bridge", ""); !errors.As(err, &exit) || exit.Code != exitChatGPU || !strings.Contains(exit.Message, "12GiB") {
		t.Error(err)
	}
	t.Setenv("FAKE_GPU", "2")
	if err := run("bridge", ""); err == nil || errors.As(err, &exit) && exit == nil {
		t.Error("failed GPU check ignored")
	}
	if after, _ := filepath.Glob(filepath.Join(filepath.Dir(work), chatProfileRoot, "*")); len(after) != len(before) {
		t.Error("a failed start left a session", after)
	}
	for _, name := range []string{"off", "host", "codex", "nope"} {
		if err := run(name, ""); err == nil || !strings.Contains(err.Error(), "not available for Chat") {
			t.Error(name, err)
		}
	}
	for _, args := range [][]string{{"chat"}, {"chat", "list"}, {"chat", "_run", "", work, ""}, {"chat", "_run", "blender", work, files[0]}} {
		if err := profileCommand(args, nil, &out); !errors.Is(err, errUsage) {
			t.Error(args, err)
		}
	}
}

func TestChatProfileRejectsForeignSessions(t *testing.T) {
	profiles := "{}"
	work, _ := chatFixture(t, &profiles)
	home := filepath.Dir(work)
	dir := filepath.Join(home, chatProfileRoot, "chat-1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "s.jsonl")
	writeFile(t, file, "{}", 0600)
	foreign := filepath.Join(work, "s.jsonl")
	writeFile(t, foreign, "{}", 0600)
	for name, f := range map[string]string{"foreign": foreign, "no settings": file} {
		if err := runChatProfile(t.Context(), "", work, f); err == nil {
			t.Error(name)
		}
	}
	bad, _ := json.Marshal(chatSettings{Profile: "x", Provider: "--evil", Network: "bridge"})
	writeFile(t, dir+".json", string(bad), 0600)
	if err := runChatProfile(t.Context(), "", work, file); err == nil || !strings.Contains(err.Error(), "invalid Chat settings") {
		t.Error(err)
	}
}

func TestReapChats(t *testing.T) {
	root := t.TempDir()
	previous := chatStateRoot
	chatStateRoot = t.TempDir()
	defer func() { chatStateRoot = previous }()
	past := time.Now().Add(-3 * time.Hour)
	mk := func(dir string, age bool, files ...string) string {
		t.Helper()
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			writeFile(t, filepath.Join(dir, f), "x", 0600)
		}
		if age {
			if err := os.Chtimes(dir, past, past); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	unused, used, fresh := mk(filepath.Join(root, "chat-unused"), true), mk(filepath.Join(root, "chat-used"), true, "s.jsonl"), mk(filepath.Join(root, "chat-fresh"), false)
	writeFile(t, unused+".json", "{}", 0600)
	state := filepath.Join(chatStateRoot, chatStatePrefix)
	dead, live, starting := mk(state+"dead", true, "auth.json"), mk(state+"live", true, "auth.json"), mk(state+"starting", false, "auth.json")
	lock, err := os.Open(live)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	reapChats(root, ".json", time.Now())
	for path, want := range map[string]bool{unused: false, unused + ".json": false, used: true, fresh: true, dead: false, live: true, starting: true} {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Error(path, err)
		}
	}
}
