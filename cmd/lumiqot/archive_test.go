package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestArchiveWorkerEnvironment(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "release's bin")
	root := filepath.Join(home, ".config/lumiqot/hooks.d")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("EXPECTED_WORKER", filepath.Join(bin, "lumiqo-worker"))
	t.Setenv("EXPECTED_CONFIG", filepath.Join(home, ".config/lumiqot/worker.json"))
	var log bytes.Buffer
	m := indexMaintainer{home: home, cliDir: bin, out: &log}
	for dex, keys := range map[string][2]string{
		"artifactdex": {"GHM_WORKER", "GHM_CONFIG"},
		"taskdex":     {"TASKDEX_WORKER", "TASKDEX_WORKER_CONFIG"},
		"testdex":     {"TESTDEX_WORKER", "TESTDEX_WORKER_CONFIG"},
		"diffdex":     {"DIFFDEX_WORKER", "DIFFDEX_WORKER_CONFIG"},
	} {
		script := fmt.Sprintf(`#!/bin/sh
set -eu
[ "$%s" = "$EXPECTED_WORKER" ]
[ "$%s" = "$EXPECTED_CONFIG" ]
`, keys[0], keys[1])
		cli := filepath.Join(bin, dex)
		writeFile(t, cli, script, 0755)
		if err := m.run(t.Context(), time.Minute, cli, "index", "reconcile"); err != nil {
			t.Fatalf("%s: %v %s", dex, err, log.String())
		}
	}
	if err := installIndexHooks(root, bin, &log); err != nil {
		t.Fatal(err)
	}
	for _, dex := range indexDexes {
		path := filepath.Join(root, "repository.removed", indexHookName(dex))
		if out, err := exec.Command(path).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", dex, err, out)
		}
	}
}

// Set these to builds of the previous and current package pins to exercise
// a real schema migration, without touching the installed Worker or indexes.
func TestTaskdexArchiveUpgrade(t *testing.T) {
	old, current := os.Getenv("LUMIQOT_TEST_TASKDEX_OLD"), os.Getenv("LUMIQOT_TEST_TASKDEX_NEW")
	if old == "" || current == "" {
		t.Skip("requires LUMIQOT_TEST_TASKDEX_OLD and LUMIQOT_TEST_TASKDEX_NEW")
	}
	home := t.TempDir()
	heads := filepath.Join(home, ".local/share/lumiqot/heads")
	bin := filepath.Join(home, "bin")
	config := filepath.Join(home, ".config/lumiqot/worker.json")
	cli := filepath.Join(bin, "taskdex")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	for _, dex := range []string{"artifactdex", "testdex"} {
		writeFile(t, filepath.Join(bin, dex), "#!/bin/sh\nexit 0\n", 0755)
	}
	t.Setenv("TASKDEX_HEADS", heads)
	t.Setenv("TASKDEX_INDEX", filepath.Join(home, "index.sqlite3"))
	t.Setenv("TASKDEX_WORKER", "/missing")
	t.Setenv("TASKDEX_WORKER_CONFIG", "/missing")
	run := func(input, name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = home
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%s", cmd.Args, err, out)
		}
		return string(out)
	}
	for _, repo := range []string{"upgrade", "event", "missed", "active"} {
		dir := filepath.Join(heads, "org", repo)
		run("", "git", "init", "-q", dir)
		writeFile(t, filepath.Join(dir, "mise.toml"), "[tasks."+repo+"]\nrun = 'true'\n", 0644)
		run("", "git", "-C", dir, "add", ".")
		run("", "git", "-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-qm", "tasks")
	}
	writeFile(t, config, "{}", 0600)
	writeFile(t, filepath.Join(bin, "lumiqo-worker"), `#!/bin/sh
[ "$1 $2 $3" = "-mode archived-repositories -config" ] && [ "$4" = "$HOME/.config/lumiqot/worker.json" ] || exit 1
cat "$HOME/list"
`, 0755)
	var log bytes.Buffer
	m := indexMaintainer{home: home, cliDir: bin, out: &log}
	maintain := func(action string, force bool) {
		t.Helper()
		log.Reset()
		if err := m.maintain(t.Context(), force); err != nil || !strings.Contains(log.String(), "taskdex: index "+action) {
			t.Fatalf("%v\n%s", err, log.String())
		}
	}
	install := func(src string) {
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, cli, string(data), 0755)
	}
	install(old)
	maintain("rebuild", false)
	query := func(extra ...string) map[string]bool {
		t.Helper()
		args := append([]string{"search", "--root", filepath.Join(home, "repos"), "--json"}, extra...)
		var result struct {
			Tasks []struct {
				Repo     string `json:"repo_id"`
				Archived bool
			}
		}
		if err := json.Unmarshal([]byte(run("", cli, args...)), &result); err != nil {
			t.Fatal(err)
		}
		rows := map[string]bool{}
		for _, task := range result.Tasks {
			rows[task.Repo] = task.Archived
		}
		return rows
	}
	check := func(hidden ...string) {
		t.Helper()
		shown, all := query(), query("--include-archived")
		for _, repo := range []string{"upgrade", "event", "missed", "active"} {
			key := "org/" + repo
			marked, found := all[key]
			_, visible := shown[key]
			if !found || marked != slices.Contains(hidden, repo) || visible == marked {
				t.Fatalf("%s: default %v, all %v\n%s", repo, shown, all, log.String())
			}
		}
	}
	var archived []string
	archive := func(repo string) {
		if err := os.RemoveAll(filepath.Join(heads, "org", repo)); err != nil {
			t.Fatal(err)
		}
		archived = append(archived, fmt.Sprintf(`{"provider":"github","repository":"org/%s","repository_id":%d,"path":"org/%s"}`, repo, len(archived)+1, repo))
		writeFile(t, filepath.Join(home, "list"), `{"version":1,"status":"ok","observed_at":1798300000,"repositories":[`+strings.Join(archived, ",")+`]}`, 0600)
	}
	archive("upgrade")
	install(current)
	maintain("rebuild", false)
	check("upgrade")
	archive("event")
	hook := filepath.Join(home, "hook")
	writeFile(t, hook, string(indexHookScript(bin, "taskdex", config)), 0755)
	run(fmt.Sprintf(`{"version":1,"event_id":"E","type":"lumiqo.events.repository.removed","reason":"archived","repository":"org/event","repository_id":2,"provider":"github","path":%q,"occurred_at":"2026-12-24T00:00:00Z"}`, filepath.Join(heads, "org/event")), hook)
	check("upgrade", "event")
	archive("missed")
	maintain("reconcile", false)
	check("upgrade", "event", "missed")
	maintain("rebuild", true)
	check("upgrade", "event", "missed")
}
