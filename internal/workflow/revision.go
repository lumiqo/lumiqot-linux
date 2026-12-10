package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/lumiqo/lumiqot-linux/internal/gitidentity"
)

const lockName = "workflow.py.lock"

func (r registration) revision() int {
	if r.Revision < 1 {
		return 1
	}
	return r.Revision
}

func (r registration) head() string {
	if r.Head != "" {
		return r.Head
	}
	return r.Repository.Commit
}

// lockDigest returns the SHA-256 of the dependency lock in a program directory,
// or "" when it has none.
func lockDigest(program string) string {
	data, err := os.ReadFile(filepath.Join(program, lockName))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// runInfo is the part of a run summary the installer needs.
type runInfo struct {
	ID    string `json:"run_id"`
	State string `json:"state"`
}

func (r runInfo) terminal() bool { return r.State == "completed" || r.State == "failed" }

func queryRuns(ctx context.Context, home string, r registration, dir, program string) ([]runInfo, error) {
	out, err := runControl(ctx, home, r, dir, program, []string{"runs"}, nil, nil)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Runs []runInfo `json:"runs"`
	}
	if json.Unmarshal(out, &parsed) != nil {
		return nil, errors.New("unexpected runs output")
	}
	return parsed.Runs, nil
}

// SubmitResult describes a run queued by submit or run.
type SubmitResult struct {
	Workflow  string `json:"workflow"`
	Revision  int    `json:"revision"`
	CommitSHA string `json:"commit_sha"`
	RunID     string `json:"run_id"`
	State     string `json:"state"`
}

// checkInput validates a run input the same way the SDK will, before anything is installed.
func checkInput(input []byte) error {
	if len(input) > 1<<20 {
		return errors.New("workflow input is larger than 1 MiB")
	}
	if !json.Valid(input) {
		return errors.New("input must be one valid JSON value")
	}
	return nil
}

// revisionEnv binds a new run to the registered source revision and dependency lock.
func revisionEnv(r registration, dir string) []string {
	return []string{
		fmt.Sprintf("LUMIQOT_WORKFLOW_REVISION=%d", r.revision()),
		"LUMIQOT_WORKFLOW_SOURCE_SHA256=" + r.Digest,
		"LUMIQOT_WORKFLOW_LOCK_SHA256=" + lockDigest(filepath.Join(dir, "program")),
	}
}

// submitLocked queues a run. The caller holds the workflow lock.
func submitLocked(ctx context.Context, home, name string, input io.Reader) (SubmitResult, error) {
	var result SubmitResult
	if os.Geteuid() == 0 || !filepath.IsAbs(home) {
		return result, errors.New("run workflow commands as the non-root Lumiqot user")
	}
	r, dir, err := installed(home, name)
	if err != nil {
		return result, err
	}
	if _, err := registeredSource(dir, r.Digest); err != nil {
		return result, err
	}
	out, err := runControl(ctx, home, r, dir, filepath.Join(dir, "program"), []string{"submit"}, input, revisionEnv(r, dir))
	if err != nil {
		return result, err
	}
	if json.Unmarshal(out, &result) != nil || result.RunID == "" {
		return result, errors.New("unexpected submit output")
	}
	result.Workflow, result.Revision, result.CommitSHA = name, r.revision(), r.head()
	return result, nil
}

// Submit queues a new run of an installed workflow. It is serialized with updates
// of the same workflow, so a run never starts while its source is being replaced.
func Submit(ctx context.Context, home, name string, input io.Reader) (SubmitResult, error) {
	data, err := io.ReadAll(io.LimitReader(input, 1<<20+1))
	if err != nil {
		return SubmitResult{}, err
	}
	if err := checkInput(data); err != nil {
		return SubmitResult{}, err
	}
	root := filepath.Join(home, ".local", "share", "lumiqot", "script-workflows")
	var result SubmitResult
	err = withLock(ctx, root, name, func(string) (err error) {
		result, err = submitLocked(ctx, home, name, bytes.NewReader(data))
		return err
	})
	return result, err
}

// update replaces the source of an installed workflow with a new revision,
// restoring the previous revision if activation fails.
func (i *Installer) update(ctx context.Context, dir string, r registration, meta Metadata, digest string, source []byte) (Result, error) {
	var result Result
	if r.Status != "installed" {
		return result, errors.New("workflow installation is incomplete; install the original script again before changing it")
	}
	if _, err := natsEnvironment(r.WorkerConfig); err != nil {
		return result, err
	}
	if err := i.units.check(ctx, r.unit(), r.marker(), true); err != nil {
		return result, err
	}
	old, err := registeredSource(dir, r.Digest)
	if err != nil {
		return result, err
	}
	var resources workerResources
	if err := i.step("verify Gitea repository and Persistent Local", func() error {
		var err error
		resources, err = i.provision(ctx, dir, &r, old)
		return err
	}); err != nil {
		return result, err
	}

	matches, _ := filepath.Glob(filepath.Join(dir, ".update-*"))
	for _, stale := range matches {
		os.RemoveAll(stale)
	}
	stage, err := os.MkdirTemp(dir, ".update-*")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(stage)
	program := filepath.Join(stage, "program")
	prepared := false
	prepare := func() error {
		if prepared {
			return nil
		}
		if err := os.Mkdir(program, 0700); err != nil {
			return err
		}
		if err := writeSource(filepath.Join(stage, "workflow.py"), source); err != nil {
			return err
		}
		if err := writeSource(filepath.Join(program, "workflow.py"), runtimeSource(source)); err != nil {
			return err
		}
		// Starting from the current lock keeps unchanged dependencies on their locked versions.
		if lock, err := os.ReadFile(filepath.Join(dir, "program", lockName)); err == nil {
			if err := writeSource(filepath.Join(program, lockName), lock); err != nil {
				return err
			}
		}
		if err := i.step("resolve dependencies", func() error { return i.resolve(ctx, r, program, false) }); err != nil {
			return err
		}
		prepared = true
		return nil
	}

	// Admission is serialized with the caller's lock, so no run can be submitted meanwhile.
	runs, err := i.activeRuns(ctx, r, dir, filepath.Join(dir, "program"))
	if err != nil {
		// A script from an older SDK cannot report its runs. Its replacement can read the same state.
		if err := prepare(); err != nil {
			return result, err
		}
		if runs, err = i.activeRuns(ctx, r, dir, program); err != nil {
			return result, fmt.Errorf("cannot determine whether %s has active runs: %w", r.Name, err)
		}
	}
	var active []string
	for _, run := range runs {
		if !run.terminal() {
			active = append(active, run.ID+" ("+run.State+")")
		}
	}
	if len(active) > 0 {
		return result, fmt.Errorf("workflow %s has %d unfinished run(s): %s; wait for them to finish before changing its source or dependencies",
			r.Name, len(active), strings.Join(active, ", "))
	}
	if err := prepare(); err != nil {
		return result, err
	}
	lock, err := os.ReadFile(filepath.Join(program, lockName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, err
	}

	g, err := i.gitea(ctx)
	if err != nil {
		return result, err
	}
	next := r
	next.Metadata, next.Digest = meta, digest
	next.Revision, next.LockDigest = r.revision()+1, lockDigest(program)
	if err := i.step("commit revision to Gitea", func() error {
		var err error
		next.Head, err = commitRevision(ctx, g, dir, next, source, lock)
		return err
	}); err != nil {
		return result, err
	}

	restore, discard, err := activate(dir, stage)
	if err != nil {
		return result, err
	}
	rollback := func(cause error) error {
		if err := restore(); err != nil {
			return errors.Join(cause, fmt.Errorf("restore previous workflow revision: %w", err))
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
		defer cancel()
		return errors.Join(cause, i.units.restart(cleanup, r.unit()))
	}
	if err := i.step("install dependencies", func() error { return i.resolve(ctx, next, filepath.Join(dir, "program"), true) }); err != nil {
		return result, errors.Join(err, restore())
	}
	if _, err := registeredSource(dir, digest); err != nil {
		return result, errors.Join(err, restore())
	}
	if err := save(dir, next); err != nil {
		return result, errors.Join(err, restore())
	}
	if err := i.step("restart and wait for consumer readiness", func() error { return i.units.restart(ctx, r.unit()) }); err != nil {
		return result, rollback(fmt.Errorf("workflow did not become ready; inspect journalctl -u %s: %w", r.unit(), err))
	}
	discard()
	return next.result(resources), nil
}

// activate swaps the staged source and program into the workflow directory.
// restore puts the previous files and registration back; discard deletes the backup.
func activate(dir, stage string) (restore func() error, discard func(), err error) {
	backup, err := os.MkdirTemp(dir, ".previous-*")
	if err != nil {
		return nil, nil, err
	}
	// save replaces the registration atomically, so this link retains the original file.
	if err := os.Link(filepath.Join(dir, recordName), filepath.Join(backup, recordName)); err != nil {
		os.RemoveAll(backup)
		return nil, nil, err
	}
	pairs := []string{"workflow.py", "program"}
	var moved, installed []string
	undo := func() error {
		var errs []error
		for _, name := range installed {
			errs = append(errs, os.RemoveAll(filepath.Join(dir, name)))
		}
		for _, name := range moved {
			errs = append(errs, os.Rename(filepath.Join(backup, name), filepath.Join(dir, name)))
		}
		errs = append(errs, os.Rename(filepath.Join(backup, recordName), filepath.Join(dir, recordName)), syncDirectory(dir))
		if err := errors.Join(errs...); err != nil {
			return err
		}
		os.RemoveAll(backup)
		return nil
	}
	for _, name := range pairs {
		if err := os.Rename(filepath.Join(dir, name), filepath.Join(backup, name)); err != nil {
			return nil, nil, errors.Join(err, undo())
		}
		moved = append(moved, name)
	}
	for _, name := range pairs {
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(dir, name)); err != nil {
			return nil, nil, errors.Join(err, undo())
		}
		installed = append(installed, name)
	}
	if err := syncDirectory(dir); err != nil {
		return nil, nil, errors.Join(err, undo())
	}
	return undo, func() { os.RemoveAll(backup) }, nil
}

// commitRevision adds a commit with the new source and lock on top of the repository's
// current main and pushes it. History is preserved; an unchanged tree creates no commit.
func commitRevision(ctx context.Context, g *gitea, dir string, r registration, source, lock []byte) (string, error) {
	scratch, err := os.MkdirTemp(dir, ".publish-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(scratch)
	bare := filepath.Join(scratch, "git")
	if err := os.Mkdir(bare, 0700); err != nil {
		return "", err
	}
	if _, err := git(ctx, bare, nil, "init", "--quiet", "--bare", "--initial-branch=main", "--object-format=sha1", "--template="); err != nil {
		return "", err
	}
	run := g.runner(ctx, bare)
	remote := g.URL + "/" + r.Repository.Name + ".git"
	if _, err := run("fetch", "--quiet", remote, "+refs/heads/main:refs/heads/main"); err != nil {
		return "", err
	}
	parent, err := git(ctx, bare, nil, "rev-parse", "--verify", "refs/heads/main")
	if err != nil {
		return "", err
	}
	parent = strings.TrimSpace(parent)
	if parent != r.head() {
		if _, err := git(ctx, bare, nil, "merge-base", "--is-ancestor", r.head(), parent); err != nil {
			return "", errors.New("repository main no longer contains the registered revision; refusing to modify it")
		}
	}
	if _, err := git(ctx, bare, nil, "read-tree", parent); err != nil {
		return "", err
	}
	put := func(path string, data []byte) error {
		hash, err := git(ctx, bare, bytes.NewReader(data), "hash-object", "-w", "--stdin", "--no-filters")
		if err != nil {
			return err
		}
		_, err = git(ctx, bare, nil, "update-index", "--add", "--cacheinfo", "100644,"+strings.TrimSpace(hash)+","+path)
		return err
	}
	if err := put("workflow.py", source); err != nil {
		return "", err
	}
	if len(lock) > 0 {
		if err := put(lockName, lock); err != nil {
			return "", err
		}
	}
	if len(r.Repositories)+len(r.WriteRepositories) == 0 {
		if _, err := git(ctx, bare, nil, "update-index", "--force-remove", ".lumiqo/workspace.yaml"); err != nil {
			return "", err
		}
	} else {
		manifest, err := r.Metadata.workspace()
		if err != nil {
			return "", err
		}
		if err := put(".lumiqo/workspace.yaml", manifest); err != nil {
			return "", err
		}
	}
	tree, err := git(ctx, bare, nil, "write-tree")
	if err != nil {
		return "", err
	}
	current, err := git(ctx, bare, nil, "rev-parse", "--verify", parent+"^{tree}")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(tree) == strings.TrimSpace(current) {
		return parent, nil
	}
	identity, err := gitidentity.Resolve(ctx, bare, gitEnvironment(), true)
	if err != nil {
		return "", err
	}
	message := fmt.Sprintf("Update workflow %s to revision %d", r.Name, r.revision())
	cmd := exec.CommandContext(ctx, "git", "commit-tree", strings.TrimSpace(tree), "-p", parent, "-m", message)
	cmd.Dir, cmd.Env = bare, identity.Environment(gitEnvironment())
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("create revision Git commit: %w", err)
	}
	commit := strings.TrimSpace(string(out))
	if !shaPattern.MatchString(commit) {
		return "", errors.New("invalid revision Git commit")
	}
	if _, err := run("push", remote, commit+":refs/heads/main"); err != nil {
		return "", err
	}
	return commit, nil
}
