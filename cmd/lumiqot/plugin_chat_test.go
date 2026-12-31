package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChatPluginMountPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	rel := ".local/share/blender-cache"
	paths, err := chatMountPaths([]string{rel}, false)
	if err != nil || len(paths) != 1 || paths[0] != filepath.Join(home, rel) {
		t.Fatal(paths, err)
	}
	if _, err := os.Stat(paths[0]); !os.IsNotExist(err) {
		t.Fatal("inspection created the mount")
	}
	if _, err := chatMountPaths([]string{rel}, true); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{".", "safe/../elsewhere", "a,b", "/etc", ".local", ".local/state", ".local/share/lumiqot/chat-plugin-sessions", ".ssh", "link/missing"} {
		if _, err := chatMountPaths([]string{invalid}, true); err == nil {
			t.Errorf("accepted mount %q", invalid)
		}
	}
}

func TestChatPluginUsesAPCInventoryWithoutExtraApproval(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	id := "sha256:" + strings.Repeat("a", 64)
	legacyID := "sha256:" + strings.Repeat("b", 64)
	missingID := "sha256:" + strings.Repeat("c", 64)
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	writeFile(t, filepath.Join(bin, "docker"), `#!/bin/sh
for id; do :; done
printf '%s linux/amd64 %s\n' "$id" '{"org.lumiqot.agent-plugin.root":"/opt/plugin","org.lumiqot.agent-plugin.metadata":"{\"identity\":\"example.org/test/plugin\",\"harnesses\":[\"pi\"],\"mounts\":[\"data\"]}"}'
`, 0700)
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

func TestChatPluginCredentialsAndModelCatalogAreScoped(t *testing.T) {
	host, state, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	writeFile(t, filepath.Join(bin, "pi"), "#!/bin/sh\ntest \"$*\" = 'auth print-bearer-token --provider chosen --min-expiry 4500s'\n", 0700)
	writeFile(t, filepath.Join(host, "auth.json"), `{"chosen":{"type":"oauth","access":"access-test","refresh":"refresh-test"},"other":{"type":"api_key","key":"other-test"}}`, 0600)
	writeFile(t, filepath.Join(host, "models.json"), `{"providers":{"chosen":{"baseUrl":"http://chosen"},"other":{"apiKey":"other-test"}}}`, 0600)
	if err := prepareChatPi(t.Context(), host, state, "chosen"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"auth.json", "models.json"} {
		data, err := os.ReadFile(filepath.Join(state, name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "chosen") || strings.Contains(string(data), "other-test") || strings.Contains(string(data), "refresh-test") {
			t.Fatalf("unscoped fixture %s: %s", name, data)
		}
	}
	data, _ := os.ReadFile(filepath.Join(state, "auth.json"))
	if !strings.Contains(string(data), `"refresh":""`) {
		t.Fatal("OAuth refresh must not be passed into container")
	}
}
