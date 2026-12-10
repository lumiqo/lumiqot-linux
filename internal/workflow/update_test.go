package workflow

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// fakeUV answers the SDK control commands from files in the workflow state directory.
const fakeUV = `#!/bin/sh
state="$LUMIQOT_WORKFLOW_STATE_DIR"
case "$*" in
*" runs")
  if [ -f "$state/runs.json" ]; then cat "$state/runs.json"; else printf '{"runs":[]}'; fi ;;
*" submit")
  cat > "$state/input"
  n=$(cat "$state/count" 2>/dev/null || echo 0); n=$((n+1)); echo $n > "$state/count"
  echo "$LUMIQOT_WORKFLOW_REVISION $LUMIQOT_WORKFLOW_SOURCE_SHA256 $LUMIQOT_WORKFLOW_LOCK_SHA256" >> "$state/bindings"
  printf '{"run_id":"run-%s","state":"submitted","revision":%s}' "$n" "$LUMIQOT_WORKFLOW_REVISION" ;;
"run --locked --no-config --script workflow.py") exit 0 ;;
*) exit 1 ;;
esac
`

var dependencyLine = regexp.MustCompile(`(?m)^# dependencies = .*$`)

// fakeResolve writes a lock derived from the dependency line and keeps an existing lock when it still matches.
func fakeResolve(failures *int) func(context.Context, registration, string, bool) error {
	return func(_ context.Context, _ registration, dir string, _ bool) error {
		if *failures > 0 {
			*failures--
			return errors.New("dependency resolution failed")
		}
		source, err := os.ReadFile(filepath.Join(dir, "workflow.py"))
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, lockName), []byte("lock "+dependencyLine.FindString(string(source))+"\n"), 0600)
	}
}

func updateFixture(t *testing.T) (*Installer, *fakeUnits, *fakeGitea, string, *int) {
	t.Helper()
	f := newFakeGitea(t)
	i, units := testInstaller(t, f)
	writeFile(t, filepath.Join(i.home, ".local", "bin", "uv"), fakeUV, 0755)
	uv := filepath.Join(i.home, ".local", "bin", "uv")
	i.findUV = func(string) (string, error) { return uv, nil }
	failures := new(int)
	i.resolve = fakeResolve(failures)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	return i, units, f, filepath.Join(i.root, "demo"), failures
}

func readState(t *testing.T, dir, name string) string {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(dir, "state", name))
	return string(data)
}

// RunRegistered changes the process environment and execs uv on successful startup.
func TestWorkflowStartupHelper(t *testing.T) {
	home := os.Getenv("LUMIQOT_TEST_WORKFLOW_STARTUP_HOME")
	if home == "" {
		return
	}
	if err := RunRegistered(home, "demo"); err != nil {
		t.Fatal(err)
	}
}

func TestSubmitUpdatesAndPreservesHistory(t *testing.T) {
	i, units, f, dir, failures := updateFixture(t)
	ctx := t.Context()
	source := []byte(demoScript)

	// A failed first installation starts no run.
	*failures = 1
	if _, err := i.Submit(ctx, source, []byte("null")); err == nil || readState(t, dir, "count") != "" {
		t.Fatalf("failed install started a run: %v", err)
	}
	first, err := i.Submit(ctx, source, []byte("null"))
	if err != nil || first.Revision != 1 || first.RunID != "run-1" || first.Workflow != "demo" || first.State != "submitted" {
		t.Fatalf("first submit: %+v, %v", first, err)
	}
	if readState(t, dir, "input") != "null" {
		t.Fatalf("input = %q", readState(t, dir, "input"))
	}
	// Repeating the same script reuses everything but still starts a run.
	again, err := i.Submit(ctx, source, []byte(`{"n":2}`))
	if err != nil || again.Revision != 1 || again.RunID != "run-2" || again.CommitSHA != first.CommitSHA ||
		f.creates != 1 || units.restarts != 0 || readState(t, dir, "input") != `{"n":2}` {
		t.Fatalf("repeat submit: %+v, %v", again, err)
	}
	if _, err := i.Submit(ctx, source, []byte("{")); err == nil {
		t.Fatal("accepted invalid input")
	}
	bare := f.gitPath("workflow/demo")
	count := func() string {
		out, err := git(ctx, bare, nil, "rev-list", "--count", "main")
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	if count() != "1" {
		t.Fatalf("redundant commit: %s", count())
	}

	// Unfinished runs block a revision change and nothing changes.
	runs := filepath.Join(dir, "state", "runs.json")
	writeFile(t, runs, `{"runs":[{"run_id":"run-2","state":"running"},{"run_id":"run-1","state":"completed"}]}`, 0600)
	changed := []byte(strings.Replace(demoScript, "dependencies = []", `dependencies = ["requests"]`, 1))
	before, _ := os.ReadFile(filepath.Join(dir, recordName))
	if _, err := i.Submit(ctx, changed, []byte("null")); err == nil || !strings.Contains(err.Error(), "run-2 (running)") {
		t.Fatalf("active-run update was not rejected clearly: %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, recordName))
	if string(before) != string(after) || count() != "1" || readState(t, dir, "count") != "2\n" || units.restarts != 0 {
		t.Fatal("rejected update changed state")
	}
	// The identical revision is still accepted while a run is active.
	if r, err := i.Submit(ctx, source, []byte("null")); err != nil || r.RunID != "run-3" {
		t.Fatalf("same-revision submit while active: %+v, %v", r, err)
	}

	// A failed update (dependency resolution, then service restart) keeps the old registration usable.
	writeFile(t, runs, `{"runs":[{"run_id":"run-2","state":"failed"}]}`, 0600)
	*failures = 1
	if _, err := i.Submit(ctx, changed, []byte("null")); err == nil || count() != "1" {
		t.Fatalf("resolution failure: %v", err)
	}
	restartFailure := errors.New("simulated restart failure after startup validation")
	var startupRevisions []int
	restartAttempts := 0
	units.onRestart = func(ctx context.Context) error {
		restartAttempts++
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkflowStartupHelper$")
		cmd.Env = append(os.Environ(), "LUMIQOT_TEST_WORKFLOW_STARTUP_HOME="+i.home)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("startup validation: %w\n%s", err, out)
		}
		r, err := load(dir)
		if err != nil {
			return err
		}
		startupRevisions = append(startupRevisions, r.revision())
		if restartAttempts == 1 {
			return restartFailure
		}
		return nil
	}
	if _, err := i.Submit(ctx, changed, []byte("null")); !errors.Is(err, restartFailure) {
		t.Fatalf("expected a readiness failure after startup validation: %v", err)
	}
	if !slices.Equal(startupRevisions, []int{2, 1}) || units.restarts != 1 {
		t.Fatalf("activation and rollback startup revisions: %v", startupRevisions)
	}
	after, err = os.ReadFile(filepath.Join(dir, recordName))
	if err != nil || string(before) != string(after) {
		t.Fatalf("previous registration not restored: %v", err)
	}
	r, err := load(dir)
	if err != nil || r.Digest != sha256Hex(source) || r.revision() != 1 ||
		r.LockDigest != lockDigest(filepath.Join(dir, "program")) {
		t.Fatalf("registration after failed update: %+v, %v", r, err)
	}
	if _, err := registeredSource(dir, r.Digest); err != nil || readState(t, dir, "count") != "3\n" {
		t.Fatalf("previous program not restored: %v", err)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, ".previous-*")); len(matches) != 0 {
		t.Fatalf("backup left behind: %v", matches)
	}
	pushed, err := git(ctx, bare, nil, "rev-parse", "main")
	if err != nil || count() != "2" {
		t.Fatalf("expected revision to remain pushed after rollback: %v", err)
	}

	// Retrying activates the revision already in Gitea and submits exactly one run.
	second, err := i.Submit(ctx, changed, []byte(`"after"`))
	if err != nil || second.Revision != 2 || second.RunID != "run-4" || second.CommitSHA != strings.TrimSpace(pushed) ||
		readState(t, dir, "input") != `"after"` || !slices.Equal(startupRevisions, []int{2, 1, 2}) {
		t.Fatalf("update: %+v, %v", second, err)
	}
	if count() != "2" || f.creates != 1 {
		t.Fatalf("history not preserved: commits=%s creates=%d", count(), f.creates)
	}
	tree, _ := git(ctx, bare, nil, "show", "main:workflow.py")
	lock, _ := git(ctx, bare, nil, "show", "main:"+lockName)
	if tree != string(changed) || !strings.Contains(lock, "requests") {
		t.Fatalf("committed source %q lock %q", tree, lock)
	}
	if _, err := git(ctx, bare, nil, "cat-file", "-e", first.CommitSHA); err != nil {
		t.Fatal("initial commit lost")
	}
	bindings := strings.Split(strings.TrimSpace(readState(t, dir, "bindings")), "\n")
	if len(bindings) != 4 || !strings.HasPrefix(bindings[0], "1 ") || !strings.HasPrefix(bindings[3], "2 ") ||
		strings.Fields(bindings[0])[1] == strings.Fields(bindings[3])[1] ||
		strings.Fields(bindings[0])[2] == strings.Fields(bindings[3])[2] {
		t.Fatalf("runs not bound to revisions: %q", bindings)
	}
	if units.restarts != 2 { // the rollback restart and the update
		t.Fatalf("restarts = %d", units.restarts)
	}
	// install of the unchanged revision is a no-op; changing back is revision 3.
	same, err := i.Install(ctx, changed)
	if err != nil || same.Revision != 2 || same.CommitSHA != second.CommitSHA || count() != "2" {
		t.Fatalf("install of current revision: %+v, %v", same, err)
	}
	third, err := i.Install(ctx, source)
	if err != nil || third.Revision != 3 || count() != "3" || units.restarts != 3 {
		t.Fatalf("install changed back: %+v, %v", third, err)
	}
}

// A registration written before revisions existed (and whose SDK cannot report runs) can still be updated.
func TestUpdateLegacyRegistration(t *testing.T) {
	i, units, f, dir, _ := updateFixture(t)
	ctx := t.Context()
	source := []byte(demoScript)
	if _, err := i.Install(ctx, source); err != nil {
		t.Fatal(err)
	}
	r, _ := load(dir)
	r.Revision, r.Head, r.LockDigest = 0, "", ""
	if err := save(dir, r); err != nil {
		t.Fatal(err)
	}
	if r.revision() != 1 || r.head() != r.Repository.Commit {
		t.Fatal("legacy defaults")
	}
	// The old program cannot answer, the staged one can.
	old := i.activeRuns
	i.activeRuns = func(ctx context.Context, r registration, d, program string) ([]runInfo, error) {
		if program == filepath.Join(dir, "program") {
			return nil, errors.New(oldSDKHint)
		}
		return old(ctx, r, d, program)
	}
	changed := []byte(strings.Replace(demoScript, "dependencies = []", `dependencies = ["httpx"]`, 1))
	result, err := i.Install(ctx, changed)
	if err != nil || result.Revision != 2 || units.restarts != 1 || f.creates != 1 {
		t.Fatalf("legacy update: %+v, %v", result, err)
	}
	// Unknown state blocks the update rather than risking active runs.
	i.activeRuns = func(context.Context, registration, string, string) ([]runInfo, error) { return nil, errors.New("boom") }
	if _, err := i.Install(ctx, source); err == nil || !strings.Contains(err.Error(), "cannot determine") {
		t.Fatalf("update with unknown runs: %v", err)
	}
}

func sha256Hex(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
