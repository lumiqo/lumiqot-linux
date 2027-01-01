package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeChatIsolator(t *testing.T, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lumiqo-isolator")
	writeFile(t, path, "#!/bin/sh\n"+script, 0700)
	previous := chatIsolator
	chatIsolator = func() (string, error) { return path, nil }
	t.Cleanup(func() { chatIsolator = previous })
}

func TestChatPluginUsesAPCInventoryWithoutExtraApproval(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	id := "sha256:" + strings.Repeat("a", 64)
	legacyID := "sha256:" + strings.Repeat("b", 64)
	missingID := "sha256:" + strings.Repeat("c", 64)
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	fakeChatIsolator(t, `[ "$1 $2" = "plugin inspect" ] || exit 2
printf '{"id":"%s","identity":"example.org/test/plugin","harnesses":["pi"],"mounts":["data"]}' "$3"
`)
	writeFile(t, filepath.Join(bin, "apc"), "#!/bin/sh\nprintf '%s\\n' '[{\"id\":\""+id+"\"},{\"id\":\""+legacyID+"\",\"missingMetadata\":true}]'\n", 0700)
	var out bytes.Buffer
	if err := chatPluginCommand([]string{"list", "--json"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, id) || strings.Contains(got, legacyID) {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(home, ".local/state/lumiqot/plugin")); !os.IsNotExist(err) {
		t.Fatal("listing created separate plugin state")
	}
	// The launch gate uses the same inventory, not arbitrary Docker image IDs.
	if err := requireInstalledChatImage(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	for _, uninstalled := range []string{legacyID, missingID} {
		err := chatPluginCommand([]string{"_run", uninstalled, home, "", ""}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "not installed in apc") {
			t.Fatal(uninstalled, err)
		}
	}
}

func TestInspectChatPlugin(t *testing.T) {
	id := "sha256:" + strings.Repeat("a", 64)
	fakeChatIsolator(t, `echo '{"id":"`+id+`","identity":"x","harnesses":["codex"]}'`)
	if _, err := inspectChatPlugin(t.Context(), id); err == nil || !strings.Contains(err.Error(), "not compatible with Pi") {
		t.Fatal(err)
	}
	fakeChatIsolator(t, "echo 'mount overlaps' >&2; exit 3")
	if _, err := inspectChatPlugin(t.Context(), id); err == nil || !strings.Contains(err.Error(), "mount overlaps") {
		t.Fatal(err)
	}
}

func TestRunChatPlugin(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	work, log := filepath.Join(home, "work"), filepath.Join(home, "log")
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_LOG", log)
	fakeChatIsolator(t, `echo "$*" >"$FAKE_LOG"
while [ $# -gt 0 ]; do [ "$1" != --state-dir ] || cat "$2/mcp.json" "$2/settings.json" >>"$FAKE_LOG"; shift; done
`)
	id := "sha256:" + strings.Repeat("a", 64)
	p := chatPlugin{ID: id, Skills: []string{"demo"}, Protected: []string{filepath.Join(home, "secret")}, MCP: map[string]map[string]any{
		"local": {"type": "stdio", "command": "/opt/plugin/s"}, "old": {"type": "sse", "url": "http://x"}}}
	if err := runChatPlugin(t.Context(), p, work, "", "anthropic"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"run --network bridge --plugin --image " + id, "--harness pi", "--pi-provider anthropic -- /opt/lumiqot-ai/bin/pi --mode rpc",
		"--extension builtin:mcp", `{"defaultProvider":"anthropic"}`, "--skill /opt/plugin/skills/demo", `{"mcpServers":{"local":{"command":"/opt/plugin/s","type":"stdio"}}}`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q in %s", want, data)
		}
	}
	if !strings.Contains(string(data), "--timeout 1h ") || chatLifetime("openai") != "40m" {
		t.Error("lifetime", string(data))
	}
	// Other providers' credentials stay on the host.
	if strings.Contains(string(data), "--pi-all-providers") {
		t.Error("credentials are not scoped")
	}
	p.Protected = []string{work}
	if err := runChatPlugin(t.Context(), p, work, "", ""); err == nil || !strings.Contains(err.Error(), "protected") {
		t.Fatal(err)
	}
}
