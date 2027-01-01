package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, contents string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
}

func TestIndexHooksInstallUpdateRemove(t *testing.T) {
	root, cliDir := t.TempDir(), "/opt/it's/current/libexec/lumiqot"
	var warn bytes.Buffer
	user := filepath.Join(root, "repository.synced", indexHookName("taskdex"))
	writeFile(t, user, "#!/bin/sh\necho mine\n", 0755)
	other := filepath.Join(root, "repository.synced", "mine")
	writeFile(t, other, "#!/bin/sh\n", 0755)

	for range 2 {
		if err := installIndexHooks(root, cliDir, &warn); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := os.ReadFile(user); string(got) != "#!/bin/sh\necho mine\n" || !strings.Contains(warn.String(), user) {
		t.Fatalf("user hook was changed or not reported: %q, %q", got, warn.String())
	}
	for _, event := range indexEvents {
		for _, dex := range indexDexes {
			if indexOptional(dex) {
				continue // covered by TestDiffdexIsOptional
			}
			path := filepath.Join(root, event, indexHookName(dex))
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0755 {
				t.Fatalf("%s: %v %v", path, info, err)
			}
			if path == user {
				continue
			}
			got, _ := os.ReadFile(path)
			want := "exec '/opt/it'\\''s/current/libexec/lumiqot/" + dex + "' index update --event\n"
			if !strings.Contains(string(got), want) || !strings.HasPrefix(string(got), "#!/bin/sh\n") {
				t.Fatalf("%s = %q", path, got)
			}
		}
	}
	entries, _ := os.ReadDir(filepath.Join(root, "repository.synced"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Fatalf("temporary file left behind: %s", e.Name())
		}
	}

	// A new release path updates managed hooks in place.
	if err := installIndexHooks(root, "/new/libexec", &warn); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "repository.removed", indexHookName("testdex"))); !strings.Contains(string(got), "'/new/libexec/testdex'") {
		t.Fatalf("hook was not updated: %q", got)
	}

	for range 2 {
		if err := removeIndexHooks(root); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{user, other} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("user file removed: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "repository.renamed", indexHookName("artifactdex"))); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("managed hook remains: %v", err)
	}
}

// fakeCLIs installs executables that log "dex args" and fail on demand through
// <dex>.fail files holding an exit status per action.
func fakeCLIs(t *testing.T, dir, version string, withOptional ...bool) string {
	withOptional = append(withOptional, false)
	t.Helper()
	log := filepath.Join(dir, "calls")
	for _, dex := range indexDexes {
		if indexOptional(dex) && !withOptional[0] {
			continue
		}
		script := "#!/bin/sh\n# " + version + "\necho \"" + dex + " $*\" >> '" + log + "'\n" +
			"[ \"$1 $2\" = 'index --help' ] && [ -e '" + filepath.Join(dir, dex+".noindex") + "' ] && exit 2\n" +
			"[ \"$2\" != --help ] && [ -e '" + filepath.Join(dir, dex+".fail") + "' ] && exit \"$(cat '" + filepath.Join(dir, dex+".fail") + "')\"\nexit 0\n"
		writeFile(t, filepath.Join(dir, "cli", dex), script, 0755)
	}
	return log
}

func calls(t *testing.T, log string) []string {
	t.Helper()
	data, _ := os.ReadFile(log)
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line != "" && !strings.HasSuffix(line, "index --help") {
			out = append(out, line)
		}
	}
	return out
}

func TestIndexMaintenanceLifecycle(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	log := fakeCLIs(t, work, "v1")
	retired := 0
	var out bytes.Buffer
	newMaintainer := func() indexMaintainer {
		return indexMaintainer{home: home, cliDir: filepath.Join(work, "cli"), out: &out,
			retire: func(context.Context) error { retired++; return nil }}
	}
	run := func(rebuild bool) error { return newMaintainer().maintain(t.Context(), rebuild) }
	heads := filepath.Join(home, ".local", "heads")

	// Before the Worker has synced heads nothing is written.
	if err := run(false); err != nil || len(calls(t, log)) != 0 || retired != 0 {
		t.Fatalf("empty heads: %v %v %d", err, calls(t, log), retired)
	}
	writeFile(t, filepath.Join(heads, "owner", "repo", ".git"), "gitdir: x\n", 0644)

	// First run builds every index, then the legacy scan is retired.
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	want := []string{"artifactdex index rebuild", "taskdex index rebuild", "testdex index rebuild"}
	if got := calls(t, log); strings.Join(got, "|") != strings.Join(want, "|") || retired != 1 || !indexSwitched(home) {
		t.Fatalf("first run: %v retired=%d", got, retired)
	}

	// The same CLIs only reconcile.
	os.Remove(log)
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	if got := calls(t, log); strings.Join(got, "|") != "artifactdex index reconcile|taskdex index reconcile|testdex index reconcile" {
		t.Fatalf("second run: %v", got)
	}

	// A changed CLI is rebuilt; one that fails keeps its previous stamp so the
	// rebuild is retried, and the other CLIs are still processed.
	os.Remove(log)
	fakeCLIs(t, work, "v2")
	writeFile(t, filepath.Join(work, "taskdex.fail"), "75", 0644)
	err := run(false)
	if err == nil || !strings.Contains(err.Error(), "taskdex") || !strings.Contains(err.Error(), "waiting") {
		t.Fatalf("expected taskdex pending error: %v", err)
	}
	if got := calls(t, log); len(got) != 3 || got[2] != "testdex index rebuild" {
		t.Fatalf("version change: %v", got)
	}
	os.Remove(log)
	os.Remove(filepath.Join(work, "taskdex.fail"))
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	if got := calls(t, log); strings.Join(got, "|") != "artifactdex index reconcile|taskdex index rebuild|testdex index reconcile" {
		t.Fatalf("retry: %v", got)
	}

	// A CLI without index support is left alone and its index is not stamped.
	os.Remove(log)
	os.Remove(filepath.Join(home, "state", "lumiqot", "index", "testdex.json"))
	writeFile(t, filepath.Join(work, "testdex.noindex"), "", 0644)
	if err := run(false); err != nil {
		t.Fatal(err)
	}
	if got := calls(t, log); strings.Contains(strings.Join(got, "|"), "testdex") {
		t.Fatalf("unsupported CLI was invoked: %v", got)
	}

	// --rebuild forces a full build.
	os.Remove(log)
	if err := run(true); err != nil {
		t.Fatal(err)
	}
	if got := calls(t, log); got[0] != "artifactdex index rebuild" {
		t.Fatalf("forced rebuild: %v", got)
	}
}

func TestIndexMaintenanceDoesNotRetireOnFailure(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	fakeCLIs(t, work, "v1")
	writeFile(t, filepath.Join(work, "artifactdex.fail"), "75", 0644)
	writeFile(t, filepath.Join(home, ".local/heads/o/r/.git"), "", 0644)
	retired := false
	m := indexMaintainer{home: home, cliDir: filepath.Join(work, "cli"), out: &bytes.Buffer{},
		retire: func(context.Context) error { retired = true; return nil }}
	if err := m.maintain(t.Context(), false); err == nil || retired || indexSwitched(home) {
		t.Fatalf("pending artifactdex retired the legacy scan: %v %v", err, retired)
	}
}

func TestIndexHeadsPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	if got := indexHeadsPath(home); got != filepath.Join(home, ".local/heads") {
		t.Fatal(got)
	}
	config := filepath.Join(home, ".config", "lumiqot", "worker.json")
	writeFile(t, config, `{"state_dir":"`+home+`/.local/share/lumiqot/worker/../worker/"}`, 0600)
	if got := indexHeadsPath(home); got != filepath.Join(home, ".local/heads") {
		t.Fatal(got)
	}
	writeFile(t, config, `{"state_dir":"/data/worker"}`, 0600)
	if got := indexHeadsPath(home); got != "/data/heads" {
		t.Fatal(got)
	}
	writeFile(t, config, `{"state_dir":"/data/worker","heads_path":"/srv/heads"}`, 0600)
	if got := indexHeadsPath(home); got != "/srv/heads" {
		t.Fatal(got)
	}
}

func fakeSystemctl(t *testing.T, dir string) string {
	t.Helper()
	old := userSystemctl
	t.Cleanup(func() { userSystemctl = old })
	userSystemctl = filepath.Join(dir, "systemctl")
	writeFile(t, userSystemctl, "#!/bin/sh\necho \"$*\" >> '"+filepath.Join(dir, "systemctl.calls")+"'\n", 0755)
	return filepath.Join(dir, "systemctl.calls")
}

func TestEnableIndexMaintenanceMigratesAndIsIdempotent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	calls := fakeSystemctl(t, home)
	units := filepath.Join(home, ".config", "systemd", "user")
	read := func(path string) string { b, _ := os.ReadFile(path); return string(b) }

	// Before the new index exists the legacy scan stays registered.
	for range 2 {
		if err := enableIndexMaintenance(t.Context(), home, "/opt/lumiqo/distribution"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(units, "lumiqot-artifactdex.timer")); err != nil {
		t.Fatalf("legacy timer was removed before the switch: %v", err)
	}
	for _, f := range []string{"lumiqot-index.service", "lumiqot-index.timer"} {
		if _, err := os.Stat(filepath.Join(units, f)); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(calls); !strings.Contains(got, "enable -- lumiqot-index.timer") || !strings.Contains(got, "restart -- lumiqot-index.timer") {
		t.Fatalf("calls: %s", got)
	}
	if !strings.Contains(read(filepath.Join(units, "lumiqot-index.service")), "lumiqot index maintain") {
		t.Fatal("service does not run maintenance")
	}
	if _, err := os.Stat(filepath.Join(home, ".config/lumiqot/hooks.d/repository.synced", indexHookName("artifactdex"))); err != nil {
		t.Fatal(err)
	}

	// After the switch the legacy units are retired and stay retired.
	if err := writeIndexStamp(indexStateDir(home), "artifactdex", indexStamp{Version: "x"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := enableIndexMaintenance(t.Context(), home, "/opt/lumiqo/distribution"); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"lumiqot-artifactdex.timer", "lumiqot-artifactdex.service"} {
		if _, err := os.Stat(filepath.Join(units, f)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s remains: %v", f, err)
		}
	}
	if got := read(calls); strings.Count(got, "disable --now -- lumiqot-artifactdex.timer") != 1 {
		t.Fatalf("legacy timer disabled wrongly: %s", got)
	}

	// Removal is idempotent and keeps user hooks.
	user := filepath.Join(home, ".config/lumiqot/hooks.d/repository.synced/mine")
	writeFile(t, user, "#!/bin/sh\n", 0755)
	for range 2 {
		if err := disableIndexMaintenance(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(user); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config/lumiqot/hooks.d/repository.synced", indexHookName("taskdex"))); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("managed hook remains: %v", err)
	}
	// Reinstall after removal.
	if err := enableIndexMaintenance(t.Context(), home, "/opt/lumiqo/distribution"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config/lumiqot/hooks.d/repository.removed", indexHookName("taskdex"))); err != nil {
		t.Fatal(err)
	}
}

func TestDiffdexIsOptional(t *testing.T) {
	root, work := t.TempDir(), t.TempDir()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	log := fakeCLIs(t, work, "v1")
	cliDir := filepath.Join(work, "cli")
	hook := filepath.Join(root, "repository.synced", indexHookName("diffdex"))
	writeFile(t, filepath.Join(home, ".local/heads/o/r/.git"), "", 0644)
	var out bytes.Buffer
	m := indexMaintainer{home: home, cliDir: cliDir, out: &out}

	// Without the CLI: no hook, no maintenance, no error; the others still work.
	if err := installIndexHooks(root, cliDir, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hook); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("hook for a missing CLI: %v", err)
	}
	if err := m.maintain(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls(t, log), "|"); strings.Contains(got, "diffdex") || !strings.Contains(got, "taskdex index rebuild") {
		t.Fatalf("calls: %s", got)
	}

	// Introduced by an update: hooks appear, first build, then reconcile.
	fakeCLIs(t, work, "v1", true)
	os.Remove(log)
	for range 2 {
		if err := installIndexHooks(root, cliDir, &out); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := os.ReadFile(hook); !strings.Contains(string(got), filepath.Join(cliDir, "diffdex")+"' index update --event") {
		t.Fatalf("hook: %q", got)
	}
	if err := m.maintain(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls(t, log), "|"); !strings.Contains(got, "diffdex index rebuild") {
		t.Fatalf("first build: %s", got)
	}
	os.Remove(log)
	if err := m.maintain(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls(t, log), "|"); !strings.Contains(got, "diffdex index reconcile") {
		t.Fatalf("reconcile: %s", got)
	}

	// A user hook of the same name survives; a release that drops the CLI
	// removes only the managed hook.
	user := filepath.Join(root, "repository.removed", indexHookName("diffdex"))
	writeFile(t, user, "#!/bin/sh\necho mine\n", 0755)
	os.Remove(filepath.Join(cliDir, "diffdex"))
	if err := installIndexHooks(root, cliDir, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hook); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("managed hook of a dropped CLI remains: %v", err)
	}
	if got, _ := os.ReadFile(user); string(got) != "#!/bin/sh\necho mine\n" {
		t.Fatalf("user hook changed: %q", got)
	}

	// A failing diffdex reconcile does not stop the others and is reported.
	fakeCLIs(t, work, "v1", true)
	writeFile(t, filepath.Join(work, "diffdex.fail"), "4", 0644)
	if err := m.maintain(t.Context(), false); err == nil || !strings.Contains(err.Error(), "diffdex") {
		t.Fatalf("expected diffdex error: %v", err)
	}
}

// writePyz writes a shebang-prefixed zip archive like a .pyz; mtime varies
// between "builds" while the sources stay the same.
func writePyz(t *testing.T, path, log, source string, mtime time.Time) {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("#!/bin/sh\necho \"diffdex $*\" >> '" + log + "'\nexit 0\n")
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "__main__.py", Method: zip.Deflate, Modified: mtime})
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(source))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, buf.String(), 0755)
}

func TestIndexMaintenanceKeepsIndexOnRepackagedArchive(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	log := fakeCLIs(t, work, "v1", true)
	writeFile(t, filepath.Join(home, ".local/heads/o/r/.git"), "", 0644)
	diffdex := filepath.Join(work, "cli", "diffdex")
	m := indexMaintainer{home: home, cliDir: filepath.Join(work, "cli"), out: &bytes.Buffer{}}
	stateDir := indexStateDir(home)
	t1 := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

	writePyz(t, diffdex, log, "print(1)", t1)
	if err := m.maintain(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	st, _ := readIndexStamp(stateDir, "diffdex")
	if st.Fingerprint == "" {
		t.Fatalf("no fingerprint: %+v", st)
	}

	run := func() []string {
		os.Remove(log)
		if err := m.maintain(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		return calls(t, log)
	}
	has := func(got []string, want string) bool { return strings.Contains(strings.Join(got, "|"), want) }

	// Same sources repackaged with another timestamp (and another CLI updated).
	writePyz(t, diffdex, log, "print(1)", t1.Add(time.Hour))
	fakeCLIs(t, work, "v2", false)
	got := run()
	if has(got, "diffdex index rebuild") || !has(got, "diffdex index reconcile") || !has(got, "taskdex index rebuild") {
		t.Fatalf("repackaged: %v", got)
	}
	if st2, _ := readIndexStamp(stateDir, "diffdex"); st2.Fingerprint != st.Fingerprint {
		t.Fatal("fingerprint changed")
	}

	// A legacy stamp (whole-file digest only) migrates without a rebuild.
	if err := writeIndexStamp(stateDir, "diffdex", indexStamp{Version: "old-digest"}); err != nil {
		t.Fatal(err)
	}
	if got := run(); has(got, "diffdex index rebuild") {
		t.Fatalf("legacy migration rebuilt: %v", got)
	}
	if st3, _ := readIndexStamp(stateDir, "diffdex"); st3.Fingerprint != st.Fingerprint {
		t.Fatalf("legacy stamp not migrated: %+v", st3)
	}

	// Changed sources are incompatible and rebuild; --rebuild still forces one.
	writePyz(t, diffdex, log, "print(2)", t1)
	if got := run(); !has(got, "diffdex index rebuild") {
		t.Fatalf("changed source: %v", got)
	}
	os.Remove(log)
	if err := m.maintain(t.Context(), true); err != nil || !has(calls(t, log), "diffdex index rebuild") {
		t.Fatalf("forced: %v", err)
	}
}

func TestOpsHookLifecycle(t *testing.T) {
	root := filepath.Join(t.TempDir(), "hooks.d")
	taskHook := opsHookPath(root, "task.finished", "lumiqot-task-proposal")
	testHook := opsHookPath(root, "test.finished", "lumiqot-test-proposal")
	config := filepath.Join(filepath.Dir(root), "task-proposal.json")
	writeFile(t, config, "existing", 0600)
	var warn bytes.Buffer
	// An earlier release's script is replaced under the same name.
	writeFile(t, taskHook, "#!/bin/sh\n"+proposalMarker+"\nexec '/old' hooks task-proposal\n", 0755)
	for _, cli := range []string{"/old", "/new", "/new"} {
		if err := installOpsHooks(root, cli, true, &warn); err != nil {
			t.Fatal(err)
		}
		for path, event := range map[string]string{taskHook: "task.finished", testHook: "test.finished"} {
			data, err := os.ReadFile(path)
			info, statErr := os.Stat(path)
			want := "exec '" + cli + "' ops event " + event + "\n"
			if err != nil || statErr != nil || info.Mode().Perm() != 0755 || !strings.HasSuffix(string(data), want) || strings.Contains(string(data), "hooks task-proposal") {
				t.Fatalf("hook %q %v %v", data, err, statErr)
			}
		}
	}
	for range 2 {
		if err := removeOpsHooks(root); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{taskHook, testHook} {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("managed hook remains")
		}
	}
	// User hooks of the same name are neither replaced nor removed.
	writeFile(t, taskHook, "manual", 0755)
	writeFile(t, testHook, "manual", 0755)
	if err := installOpsHooks(root, "/new", true, &warn); err != nil {
		t.Fatal(err)
	}
	if err := removeOpsHooks(root); err != nil {
		t.Fatal(err)
	}
	if err := installOpsHooks(root, "/new", false, &warn); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{taskHook: "manual", testHook: "manual", config: "existing"} {
		if data, err := os.ReadFile(file); err != nil || string(data) != want {
			t.Fatalf("changed %s", file)
		}
	}
	// A package without lumiqo-ops removes its managed hooks only.
	if err := os.Remove(testHook); err != nil {
		t.Fatal(err)
	}
	if err := installOpsHooks(root, "/new", false, &warn); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(taskHook); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(taskHook); err != nil {
		t.Fatal(err)
	}
	if err := installOpsHooks(root, "/new", true, &warn); err != nil {
		t.Fatal(err)
	}
	if err := installOpsHooks(root, "/new", false, &warn); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(taskHook); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("hook of a package without lumiqo-ops remains")
	}
	if data, err := os.ReadFile(config); err != nil || string(data) != "existing" {
		t.Fatal("config changed")
	}
}

func TestOpsTimerFollowsPackage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	calls := fakeSystemctl(t, home)
	units := filepath.Join(home, ".config", "systemd", "user")
	read := func(path string) string { b, _ := os.ReadFile(path); return string(b) }
	root := filepath.Join(t.TempDir(), "distribution")
	cliDir := filepath.Join(root, "current", "libexec", "lumiqot")
	hooksRoot := filepath.Join(home, ".config/lumiqot/hooks.d")
	taskHook := opsHookPath(hooksRoot, "task.finished", "lumiqot-task-proposal")

	// Without lumiqo-ops nothing is installed and no unit call is made.
	for range 2 {
		if err := enableIndexMaintenance(t.Context(), home, root); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(units, opsTimer)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("timer installed without lumiqo-ops")
	}
	if strings.Contains(read(calls), "lumiqot-ops") {
		t.Fatalf("calls: %s", read(calls))
	}
	if _, err := os.Stat(taskHook); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("hook installed without lumiqo-ops")
	}

	// With it, hooks and timer are installed and config is untouched.
	config := filepath.Join(home, ".config/lumiqot/task-proposal.json")
	writeFile(t, config, "existing", 0600)
	writeFile(t, filepath.Join(cliDir, opsBinary), "#!/bin/sh\n", 0755)
	for range 2 {
		if err := enableIndexMaintenance(t.Context(), home, root); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(read(filepath.Join(units, opsService)), "lumiqot ops proposals process") {
		t.Fatal("service does not process the queue")
	}
	if got := read(calls); !strings.Contains(got, "enable -- lumiqot-ops.timer") || !strings.Contains(got, "restart -- lumiqot-ops.timer") {
		t.Fatalf("calls: %s", got)
	}
	if !strings.Contains(read(taskHook), "ops event task.finished") {
		t.Fatalf("hook: %s", read(taskHook))
	}

	// Stopping (rollback or update) removes hooks and timer; the queue is not touched.
	if err := disableIndexMaintenance(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := read(calls); !strings.Contains(got, "disable --now -- lumiqot-ops.timer") {
		t.Fatalf("calls: %s", got)
	}
	if _, err := os.Stat(taskHook); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("hook remains")
	}
	if read(config) != "existing" {
		t.Fatal("config changed")
	}

	// A later package without lumiqo-ops stops a timer left by an earlier one.
	if err := os.Remove(filepath.Join(cliDir, opsBinary)); err != nil {
		t.Fatal(err)
	}
	before := strings.Count(read(calls), "disable --now -- lumiqot-ops.timer")
	if err := enableIndexMaintenance(t.Context(), home, root); err != nil {
		t.Fatal(err)
	}
	if strings.Count(read(calls), "disable --now -- lumiqot-ops.timer") != before+1 {
		t.Fatalf("timer not stopped: %s", read(calls))
	}
}
