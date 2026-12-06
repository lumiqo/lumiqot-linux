package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func docsFixture(t *testing.T) (home, root, source, destination string) {
	t.Helper()
	home, root = t.TempDir(), t.TempDir()
	source = filepath.Join(root, "current", "share", "lumiqot", "skills", "lumiqot-docs")
	if err := os.CopyFS(source, os.DirFS("../../skills/lumiqot-docs")); err != nil {
		t.Fatal(err)
	}
	destination = filepath.Join(home, ".local", "share", "lumiqot", "skills", "lumiqot-docs")
	return
}

func writeDocsFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func readDocsFixture(t *testing.T, path string) string {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(contents)
}

func TestDocsGenerationAndSettingsRefresh(t *testing.T) {
	home, root, source, destination := docsFixture(t)
	config := filepath.Join(home, ".config", "lumiqot", "worker.json")
	writeDocsFixture(t, config, `{"repository_discovery":{"enabled":true},"repos":[{"name":"ignored/repo"}],"gitea":{"port":4040},"timeout_seconds":7200,"provider_defaults":{"codex":"pi openai"},"auth_file":"secret-path","github":{"token":"secret-token"}}`)
	// Arbitrary nested files, including the skill entrypoint, are all templates.
	writeDocsFixture(t, filepath.Join(source, "extra", "nested.txt"), "{{ .Home }} {{ .Worker.Provider }}")
	if err := syncBundledSkills(home, root, true); err != nil {
		t.Fatal(err)
	}
	manual := readDocsFixture(t, filepath.Join(destination, "references", "worker.md"))
	for _, expected := range []string{"`lumiqo-managed` topic", "http://127.0.0.1:4040", "7200 seconds", "`pi openai`", "/ai needs"} {
		if !strings.Contains(manual, expected) {
			t.Errorf("missing configured value %q", expected)
		}
	}
	if strings.Contains(manual, "ignored/repo") {
		t.Fatal("discovery must supersede explicit repos")
	}
	if got := readDocsFixture(t, filepath.Join(destination, "extra", "nested.txt")); got != home+" pi openai" {
		t.Fatalf("nested template = %q", got)
	}
	entrypoint := readDocsFixture(t, filepath.Join(home, ".agents", "skills", "lumiqot-docs", "SKILL.md"))
	if !strings.Contains(entrypoint, home) || strings.Contains(entrypoint, "{{") {
		t.Fatal("SKILL.md was not rendered and registered")
	}
	files, err := renderDocs(source, docsData{Home: home})
	if err != nil {
		t.Fatal(err)
	}
	for name := range files {
		contents := readDocsFixture(t, filepath.Join(destination, name))
		if strings.Contains(contents, "secret-token") || strings.Contains(contents, "secret-path") {
			t.Fatal("credentials leaked")
		}
	}
	before, err := os.Readlink(destination)
	if err != nil {
		t.Fatal(err)
	}
	if err := updateDocs(home, root); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Readlink(destination)
	if before != after {
		t.Fatal("unchanged documents were rewritten")
	}
	writeDocsFixture(t, config, `{"repos":[{"name":"owner/project"}],"gitea":{"enabled":false}}`)
	if err := os.Remove(filepath.Join(source, "extra", "nested.txt")); err != nil {
		t.Fatal(err)
	}
	if err := updateDocs(home, root); err != nil {
		t.Fatal(err)
	}
	manual = readDocsFixture(t, filepath.Join(destination, "references", "worker.md"))
	if !strings.Contains(manual, "`owner/project`") || !strings.Contains(manual, "Managed Gitea is disabled") || strings.Contains(manual, "`lumiqo-managed` topic") || strings.Contains(manual, "tea issues") {
		t.Fatal("settings change was not reflected")
	}
	if _, err := os.Stat(filepath.Join(destination, "extra", "nested.txt")); !os.IsNotExist(err) {
		t.Fatalf("deleted template remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(destination), before)); !os.IsNotExist(err) {
		t.Fatalf("obsolete generation remains: %v", err)
	}
}

func TestDocsFailuresPreservePublishedGeneration(t *testing.T) {
	home, root, source, destination := docsFixture(t)
	config := filepath.Join(home, ".config", "lumiqot", "worker.json")
	writeDocsFixture(t, config, `{}`)
	if err := updateDocs(home, root); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Readlink(destination)
	manual := readDocsFixture(t, filepath.Join(destination, "references", "worker.md"))
	for _, broken := range []string{"{{", "{{ .Missing }}", "{{ .Worker.Missing }}"} {
		writeDocsFixture(t, filepath.Join(source, "broken.md"), broken)
		if err := updateDocs(home, root); err == nil {
			t.Fatalf("accepted broken template %q", broken)
		}
		after, _ := os.Readlink(destination)
		if before != after || manual != readDocsFixture(t, filepath.Join(destination, "references", "worker.md")) {
			t.Fatal("failed render changed published documents")
		}
	}
	if err := os.Remove(filepath.Join(source, "broken.md")); err != nil {
		t.Fatal(err)
	}
	for _, broken := range []string{"null", "{", `{"timeout_seconds":-1}`, `{"gitea":{"port":80}}`, `{"provider_defaults":{"codex":"unknown"}}`} {
		writeDocsFixture(t, config, broken)
		if err := updateDocs(home, root); err == nil {
			t.Fatalf("accepted invalid settings %q", broken)
		}
		after, _ := os.Readlink(destination)
		if before != after {
			t.Fatal("invalid settings replaced published generation")
		}
	}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if err := updateDocs(home, root); err == nil {
		t.Fatal("missing settings accepted")
	}
	writeDocsFixture(t, config, `{}`)
	if err := os.Symlink(config, filepath.Join(source, "linked.md")); err != nil {
		t.Fatal(err)
	}
	if err := updateDocs(home, root); err == nil {
		t.Fatal("symlink template accepted")
	}
	after, _ := os.Readlink(destination)
	if before != after {
		t.Fatal("symlink error replaced published generation")
	}
}

func TestDocsWorkerDefaults(t *testing.T) {
	for _, tc := range []struct {
		config            string
		gitea, persistent bool
	}{
		{`{}`, true, true}, {`{"gitea":null}`, true, true}, {`{"gitea":{}}`, true, true},
		{`{"gitea":{"persistent_local":false}}`, true, false}, {`{"gitea":{"enabled":false}}`, false, false},
	} {
		t.Run(tc.config, func(t *testing.T) {
			home := t.TempDir()
			writeDocsFixture(t, filepath.Join(home, ".config", "lumiqot", "worker.json"), tc.config)
			data, err := readDocsData(home)
			if err != nil {
				t.Fatal(err)
			}
			w := data.Worker
			if w.GiteaEnabled != tc.gitea || w.PersistentLocal != tc.persistent || w.TimeoutSeconds != 1800 || w.Provider != "codex" || w.Discovery {
				t.Fatalf("wrong effective defaults: %+v", w)
			}
			encoded, _ := json.Marshal(data)
			if strings.Contains(string(encoded), "auth_file") {
				t.Fatal("raw config exposed")
			}
		})
	}
}

func TestDocsSkillMigrationAndRollback(t *testing.T) {
	home, root, source, destination := docsFixture(t)
	writeDocsFixture(t, filepath.Join(home, ".config", "lumiqot", "worker.json"), `{}`)
	bundled := filepath.Dir(source)
	userSkills := filepath.Join(home, ".agents", "skills")
	if err := os.MkdirAll(userSkills, 0755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(userSkills, "lumiqot-workflow")
	if err := os.Symlink(filepath.Join(bundled, "lumiqot-workflow"), old); err != nil {
		t.Fatal(err)
	}
	// A same-name user skill must survive activation and deactivation.
	custom := filepath.Join(userSkills, "lumiqot-docs")
	writeDocsFixture(t, filepath.Join(custom, "SKILL.md"), "personal docs")
	if err := syncBundledSkills(home, root, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(old); !os.IsNotExist(err) {
		t.Fatal("old managed workflow link remains")
	}
	if got := readDocsFixture(t, filepath.Join(custom, "SKILL.md")); got != "personal docs" {
		t.Fatal("user skill overwritten")
	}
	if err := os.RemoveAll(custom); err != nil {
		t.Fatal(err)
	}
	if err := syncBundledSkills(home, root, true); err != nil {
		t.Fatal(err)
	}
	target, err := os.Readlink(custom)
	if err != nil || target != destination {
		t.Fatalf("docs registration = %q, %v", target, err)
	}
	if err := syncBundledSkills(home, root, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(custom); !os.IsNotExist(err) {
		t.Fatal("rendered skill registration survived deactivation")
	}
	// Simulate rollback to a release with a different set of templates.
	writeDocsFixture(t, filepath.Join(source, "SKILL.md"), "rollback {{ .Worker.Provider }}")
	if err := os.RemoveAll(filepath.Join(source, "references")); err != nil {
		t.Fatal(err)
	}
	if err := syncBundledSkills(home, root, true); err != nil {
		t.Fatal(err)
	}
	if got := readDocsFixture(t, filepath.Join(custom, "SKILL.md")); got != "rollback codex" {
		t.Fatalf("rollback content = %q", got)
	}
	if _, err := os.Stat(filepath.Join(custom, "references", "worker.md")); !os.IsNotExist(err) {
		t.Fatal("newer release files survived rollback")
	}
}

func TestDocsDeferredUntilWorkerConfigured(t *testing.T) {
	home, root, _, destination := docsFixture(t)
	if err := syncBundledSkills(home, root, true); err != nil {
		t.Fatalf("unconfigured installation failed: %v", err)
	}
	registration := filepath.Join(home, ".agents", "skills", "lumiqot-docs")
	if _, err := os.Lstat(registration); !os.IsNotExist(err) {
		t.Fatal("unrendered skill registered")
	}
	if err := refreshDocs(home, root); err == nil {
		t.Fatal("missing config must report a docs error")
	}
	writeDocsFixture(t, filepath.Join(home, ".config", "lumiqot", "worker.json"), `{"repos":[{"name":"owner/repo"},{"name":"owner.gitea/local"}]}`)
	if err := refreshDocs(home, root); err != nil {
		t.Fatal(err)
	}
	target, err := os.Readlink(registration)
	if err != nil || target != destination {
		t.Fatalf("deferred registration = %q, %v", target, err)
	}
	manual := readDocsFixture(t, filepath.Join(registration, "references", "worker.md"))
	if strings.Contains(manual, "`owner.gitea/local`") || !strings.Contains(manual, "`owner/repo`") {
		t.Fatal("Gitea member listed as a GitHub repository")
	}
}
