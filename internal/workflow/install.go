// Package workflow provisions and runs trusted single-script workflows.
package workflow

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lumiqo/lumiqot-linux/internal/gitidentity"
)

const recordName = "registration.json"

//go:embed task-agents.md
var taskAgents []byte

type taskRepository struct {
	Host       string             `json:"host"`
	InstanceID string             `json:"instance_id"`
	Name       string             `json:"slug"`
	ID         int64              `json:"repository_id"`
	Commit     string             `json:"initial_commit"`
	Published  bool               `json:"published"`
	Identity   *gitidentity.Roles `json:"initial_identity,omitempty"`
}

type registration struct {
	Metadata
	RootAuthor   int64          `json:"root_author"`
	Version      int            `json:"version"`
	WorkflowID   string         `json:"workflow_id"`
	Digest       string         `json:"source_sha256"`
	Status       string         `json:"status"`
	CreatedAt    time.Time      `json:"created_at"`
	Repository   taskRepository `json:"repository"`
	StateDir     string         `json:"state_directory"`
	WorkerPath   string         `json:"worker_path"`
	WorkerConfig string         `json:"worker_config"`
	UVPath       string         `json:"uv_path"`
	UID          int            `json:"uid"`
	// Revision counts source/lock revisions from 1. Registrations written before
	// revisions existed have zero, which means revision 1 at the initial commit.
	Revision   int    `json:"revision,omitempty"`
	Head       string `json:"head_commit,omitempty"`
	LockDigest string `json:"lock_sha256,omitempty"`
}

func (r registration) marker() string { return "lumiqot-workflow-script:" + r.WorkflowID }
func (r registration) unit() string   { return "lumiqot-workflow-script-" + r.Name + ".service" }

type workerResources struct {
	ArtifactRepository string `json:"artifact_repository"`
	ArtifactRepoID     int64  `json:"artifact_repository_id"`
	CodexLabelID       int64  `json:"codex_label_id"`
}

type RootIssue struct {
	URL       string  `json:"url"`
	Label     string  `json:"label"`
	LabelID   int64   `json:"label_id"`
	AuthorIDs []int64 `json:"author_ids"`
	Body      string  `json:"body"`
}

type Result struct {
	Name               string    `json:"name"`
	Description        string    `json:"description"`
	WorkflowID         string    `json:"workflow_id"`
	Repository         string    `json:"repository"`
	RepositoryID       int64     `json:"repository_id"`
	InstanceID         string    `json:"instance_id"`
	Slug               string    `json:"slug"`
	URL                string    `json:"url"`
	CommitSHA          string    `json:"commit_sha"`
	Revision           int       `json:"revision"`
	ArtifactRepository string    `json:"artifact_repository"`
	ArtifactRepoID     int64     `json:"artifact_repository_id"`
	Unit               string    `json:"unit"`
	RootIssue          RootIssue `json:"root_issue"`
}

func (r registration) result(resources workerResources) Result {
	url := r.Repository.Host + "/" + r.Repository.Name
	marker := "<!-- lumiqot-workflow-root:" + r.WorkflowID + " -->"
	root := RootIssue{
		URL:   r.Repository.Host + "/api/v1/repos/" + r.Repository.Name + "/issues",
		Label: "codex", LabelID: resources.CodexLabelID, AuthorIDs: []int64{r.RootAuthor},
		Body: marker + "\n/ai artifact-type " + artifactType + "\n\n" + outputInstructions + "\n",
	}
	return Result{
		Name: r.Name, Description: r.Description, WorkflowID: r.WorkflowID, Repository: "workflow.gitea/" + r.Name,
		RepositoryID: r.Repository.ID, InstanceID: r.Repository.InstanceID, Slug: r.Repository.Name,
		URL: url, CommitSHA: r.head(), Revision: r.revision(), ArtifactRepository: resources.ArtifactRepository,
		ArtifactRepoID: resources.ArtifactRepoID, Unit: r.unit(), RootIssue: root,
	}
}

type Installer struct {
	root, home, launcher, worker, workerConfig string
	units                                      units
	gitea                                      func(context.Context) (*gitea, error)
	workerCall                                 func(context.Context, ...string) ([]byte, error)
	resolve                                    func(context.Context, registration, string, bool) error
	findUV                                     func(string) (string, error)
	activeRuns                                 func(context.Context, registration, string, string) ([]runInfo, error)
	Timings                                    io.Writer
}

func New(home, launcher, worker, workerConfig string) (*Installer, error) {
	for _, p := range []string{home, launcher, worker, workerConfig} {
		if !filepath.IsAbs(p) || !utf8.ValidString(p) || strings.ContainsFunc(p, unicode.IsControl) {
			return nil, errors.New("workflow requires absolute, valid platform paths")
		}
	}
	home = filepath.Clean(home)
	return &Installer{
		root: filepath.Join(home, ".local", "share", "lumiqot", "script-workflows"),
		home: home, launcher: launcher, worker: worker, workerConfig: workerConfig,
		units: systemUnits{directory: "/etc/systemd/system", call: systemCall},
		gitea: func(ctx context.Context) (*gitea, error) { return managedGitea(ctx, worker, workerConfig) },
		workerCall: func(ctx context.Context, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, worker, append([]string{"-config", workerConfig}, args...)...).Output()
		},
		resolve: func(ctx context.Context, r registration, dir string, sync bool) error {
			return resolveDependencies(ctx, home, r, dir, sync)
		},
		findUV: func(home string) (string, error) { return unitExecutable("uv", home) },
		activeRuns: func(ctx context.Context, r registration, dir, program string) ([]runInfo, error) {
			return queryRuns(ctx, home, r, dir, program)
		},
	}, nil
}

func (i *Installer) step(label string, run func() error) error {
	start := time.Now()
	err := run()
	if i.Timings != nil {
		status := "ok"
		if err != nil {
			status = "failed"
		}
		fmt.Fprintf(i.Timings, "workflow %s: %s (%s)\n", label, status, time.Since(start).Round(time.Millisecond))
	}
	return err
}

func (i *Installer) locked(ctx context.Context, name string, operation func(string) error) error {
	return withLock(ctx, i.root, name, operation)
}

// withLock serializes every mutation and run admission of one workflow.
func withLock(ctx context.Context, root, name string, operation func(string) error) error {
	if os.Geteuid() == 0 || os.Getuid() == 0 || os.Geteuid() != os.Getuid() {
		return errors.New("run workflow mutations as the non-root Lumiqot user")
	}
	if !namePattern.MatchString(name) {
		return errors.New("invalid workflow name")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(root, "."+name+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return operation(filepath.Join(root, name))
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func save(dir string, r registration) error {
	file, err := os.CreateTemp(dir, ".registration-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := json.NewEncoder(file).Encode(r); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), filepath.Join(dir, recordName)); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func load(dir string) (registration, error) {
	var r registration
	data, err := os.ReadFile(filepath.Join(dir, recordName))
	if err != nil {
		return r, err
	}
	if json.Unmarshal(data, &r) != nil || (r.Version != 1 && r.Version != 2) || r.Name != filepath.Base(dir) ||
		r.Metadata.validate() != nil || r.UID != os.Getuid() ||
		r.StateDir != filepath.Join(dir, "state") ||
		!instancePattern.MatchString(strings.TrimPrefix(r.WorkflowID, "wf-")) || !strings.HasPrefix(r.WorkflowID, "wf-") ||
		r.Repository.Name != namespace+"/"+r.Name {
		return r, errors.New("invalid workflow registration")
	}
	switch r.Status {
	case "installing", "installed", "retiring", "retired":
		return r, nil
	default:
		return r, errors.New("invalid workflow registration state")
	}
}

func create(dir string, r registration, source []byte) error {
	parent := filepath.Dir(dir)
	stage, err := os.MkdirTemp(parent, ".workflow-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := os.Mkdir(filepath.Join(stage, "state"), 0700); err != nil {
		return err
	}
	program := filepath.Join(stage, "program")
	if err := os.Mkdir(program, 0700); err != nil {
		return err
	}
	if err := writeSource(filepath.Join(stage, "workflow.py"), source); err != nil {
		return err
	}
	if err := writeSource(filepath.Join(program, "workflow.py"), runtimeSource(source)); err != nil {
		return err
	}
	if err := syncDirectory(program); err != nil {
		return err
	}
	if err := save(stage, r); err != nil {
		return err
	}
	if err := os.Rename(stage, dir); err != nil {
		return err
	}
	return syncDirectory(parent)
}

func writeSource(path string, source []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(source); err != nil {
		return err
	}
	return file.Sync()
}

func (i *Installer) Install(ctx context.Context, source []byte) (Result, error) {
	var result Result
	meta, err := Parse(source)
	if err != nil {
		return result, err
	}
	err = i.locked(ctx, meta.Name, func(dir string) (err error) {
		result, err = i.installLocked(ctx, dir, meta, source)
		return err
	})
	return result, err
}

// Submit installs or updates the script and queues a run, all under the workflow lock.
// No run starts unless the installation or update succeeded.
func (i *Installer) Submit(ctx context.Context, source, input []byte) (SubmitResult, error) {
	var result SubmitResult
	meta, err := Parse(source)
	if err != nil {
		return result, err
	}
	if err := checkInput(input); err != nil {
		return result, err
	}
	err = i.locked(ctx, meta.Name, func(dir string) error {
		if _, err := i.installLocked(ctx, dir, meta, source); err != nil {
			return err
		}
		var err error
		result, err = submitLocked(ctx, i.home, meta.Name, bytes.NewReader(input))
		return err
	})
	return result, err
}

func (i *Installer) installLocked(ctx context.Context, dir string, meta Metadata, source []byte) (Result, error) {
	var result Result
	digest := fmt.Sprintf("%x", sha256.Sum256(source))
	r, err := load(dir)
	if errors.Is(err, os.ErrNotExist) {
		uv, err := i.findUV(i.home)
		if err != nil {
			return result, err
		}
		r = registration{
			Version: 2, Metadata: meta, WorkflowID: fmt.Sprintf("wf-%x", randBytes()), Digest: digest,
			Status: "installing", CreatedAt: time.Now().UTC().Truncate(time.Second), Revision: 1,
			Repository: taskRepository{Name: namespace + "/" + meta.Name},
			StateDir:   filepath.Join(dir, "state"), WorkerPath: i.worker, WorkerConfig: i.workerConfig,
			UVPath: uv, UID: os.Getuid(),
		}
		if err := create(dir, r, source); err != nil {
			return result, err
		}
	} else if err != nil {
		return result, err
	}
	if r.Version != 2 {
		return result, errors.New("workflow name belongs to a previous SDK registration; use a new name")
	}
	if r.Status == "retired" || r.Status == "retiring" {
		return result, errors.New("workflow name is retired; use a new name")
	}
	if r.Digest != digest {
		return i.update(ctx, dir, r, meta, digest, source)
	}
	saved, err := registeredSource(dir, r.Digest)
	if err != nil {
		return result, err
	}
	if _, err := natsEnvironment(r.WorkerConfig); err != nil {
		return result, err
	}
	if err := i.units.check(ctx, r.unit(), r.marker(), true); err != nil {
		return result, err
	}
	if r.Status == "installing" {
		if err := i.step("resolve dependencies", func() error { return i.resolve(ctx, r, filepath.Join(dir, "program"), true) }); err != nil {
			return result, err
		}
		r.LockDigest = lockDigest(filepath.Join(dir, "program"))
	}
	var resources workerResources
	if err := i.step("provision Gitea repository and Persistent Local", func() error {
		var err error
		resources, err = i.provision(ctx, dir, &r, saved)
		return err
	}); err != nil {
		return result, err
	}
	if err := i.step("start and wait for consumer readiness", func() error {
		return i.start(ctx, dir, &r)
	}); err != nil {
		return result, err
	}
	return r.result(resources), nil
}

// rand.Read in Go 1.25 always fills the buffer or terminates.
func randBytes() [16]byte {
	var b [16]byte
	rand.Read(b[:])
	return b
}

// resolveDependencies locks the script's dependencies in dir and, with sync, installs them.
func resolveDependencies(ctx context.Context, home string, r registration, dir string, sync bool) error {
	steps := [][]string{{"lock", "--no-config", "--script", "workflow.py"}}
	if sync {
		steps = append(steps, []string{"sync", "--locked", "--no-config", "--script", "workflow.py"})
	}
	for _, args := range steps {
		cmd := exec.CommandContext(ctx, r.UVPath, args...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + home, "PATH=" + workflowPath(home), "UV_CACHE_DIR=" + uvCache(home)}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			return err
		}
		// The resolver may include dependency URLs in diagnostics.
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("uv %s failed: %w", args[0], err)
		}
	}
	return nil
}

func (i *Installer) provision(ctx context.Context, dir string, r *registration, source []byte) (workerResources, error) {
	var resources workerResources
	g, err := i.gitea(ctx)
	if err != nil {
		return resources, err
	}
	repo := &r.Repository
	if repo.InstanceID == "" {
		repo.InstanceID, repo.Host = g.InstanceID, g.URL
		if err := save(dir, *r); err != nil {
			return resources, err
		}
	}
	if repo.InstanceID != g.InstanceID || repo.Host != g.URL {
		return resources, errors.New("managed Gitea instance differs from the registration")
	}
	var actor struct {
		ID int64 `json:"id"`
	}
	if err := g.request(ctx, "GET", "user", nil, &actor); err != nil || actor.ID <= 0 {
		return resources, errors.New("cannot verify managed Gitea account for root Issue admission")
	}
	if r.RootAuthor == 0 {
		r.RootAuthor = actor.ID
		if err := save(dir, *r); err != nil {
			return resources, err
		}
	} else if r.RootAuthor != actor.ID {
		return resources, errors.New("managed Gitea account differs from the registered root author")
	}
	if !repo.Published {
		if _, err := i.workerCall(ctx, "-mode", "workflow-organization"); err != nil {
			return resources, errors.New("Worker could not reserve the private workflow organization")
		}
		if err := publishSource(ctx, dir, r, g, source); err != nil {
			return resources, err
		}
	} else {
		remote, err := g.repository(ctx, repo.Name)
		if err != nil || remote.ID != repo.ID || remote.Name != repo.Name || remote.Description != r.marker() {
			return resources, errors.New("previously published workflow repository changed identity or is unavailable")
		}
	}
	data, err := i.workerCall(ctx, "-mode", "workflow-prepare", "-workflow-repo", repo.Name,
		"-workflow-instance", repo.InstanceID, "-workflow-repo-id", fmt.Sprint(repo.ID))
	if err != nil {
		return resources, errors.New("Worker could not provision workflow repository resources")
	}
	if json.Unmarshal(data, &resources) != nil || resources.ArtifactRepository == "" ||
		resources.ArtifactRepoID <= 0 || resources.CodexLabelID <= 0 {
		return resources, errors.New("invalid Worker workflow-prepare response")
	}
	return resources, nil
}

func publishSource(ctx context.Context, dir string, r *registration, g *gitea, source []byte) error {
	scratch, err := os.MkdirTemp(dir, ".publish-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	tree := filepath.Join(scratch, "tree")
	if err := writeTree(tree, r.Metadata, source); err != nil {
		return err
	}
	bare := filepath.Join(scratch, "git")
	if err := os.Mkdir(bare, 0700); err != nil {
		return err
	}
	repo := &r.Repository
	if repo.Commit == "" {
		identity, err := gitidentity.Resolve(ctx, bare, gitEnvironment(), true)
		if err != nil {
			return err
		}
		repo.Identity = &identity
	}
	commit, err := initialTaskCommit(ctx, bare, tree, *r)
	if err != nil {
		return err
	}
	if repo.Commit != "" && repo.Commit != commit {
		return errors.New("initial workflow commit differs from the saved creation intent")
	}
	repo.Commit = commit
	if err := save(dir, *r); err != nil {
		return err
	}
	id, err := g.ensureRepository(ctx, *repo, r.marker())
	if err != nil {
		return err
	}
	repo.ID = id
	if err := save(dir, *r); err != nil {
		return err
	}
	if err := g.publish(ctx, *repo, bare); err != nil {
		return err
	}
	if err := g.verifyPublished(ctx, *repo, r.marker()); err != nil {
		return err
	}
	repo.Published = true
	return save(dir, *r)
}

func initialTaskCommit(ctx context.Context, bare, tree string, r registration) (string, error) {
	repo := r.Repository
	identity := repo.Identity
	if identity == nil {
		// Pending registrations written by older releases only saved the SHA.
		// Recreate those objects with their original metadata for retries.
		legacy := gitidentity.Identity{Name: "Lumiqot Workflow", Email: "workflow@lumiqot.local"}
		identity = &gitidentity.Roles{Author: legacy, Committer: legacy}
	}
	if repo.Commit != "" {
		// An older installer may have saved the original commit before
		// finishing publication. Resume with that exact tree if it matches.
		commit, err := initialCommit(ctx, bare, tree, repo.Name, r.CreatedAt, *identity)
		if err != nil || commit == repo.Commit {
			return commit, err
		}
	}
	if err := writeSource(filepath.Join(tree, "AGENTS.md"), taskAgents); err != nil {
		return "", err
	}
	// When resuming, the index already contains the other task files.
	return initialCommit(ctx, bare, tree, repo.Name, r.CreatedAt, *identity)
}

func writeTree(tree string, m Metadata, source []byte) error {
	artifacts := filepath.Join(tree, ".lumiqo", "artifacts")
	if err := os.MkdirAll(artifacts, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tree, "workflow.py"), source, 0600); err != nil {
		return err
	}
	data, err := artifactDefinition()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(artifacts, artifactType+".yaml"), data, 0600); err != nil {
		return err
	}
	if len(m.Repositories)+len(m.WriteRepositories) == 0 {
		return nil
	}
	manifest, err := m.workspace()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(tree, ".lumiqo", "workspace.yaml"), manifest, 0600)
}

func (i *Installer) start(ctx context.Context, dir string, r *registration) (err error) {
	pending := r.Status == "installing"
	if pending {
		defer func() {
			if err != nil {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
				defer cancel()
				err = errors.Join(err, i.units.remove(cleanup, r.unit(), r.marker()), i.units.reload(cleanup))
			}
		}()
	}
	if err := i.units.register(ctx, r.unit(), renderUnit(*r, i.launcher, i.home)); err != nil {
		return err
	}
	if err := i.units.reload(ctx); err != nil {
		return err
	}
	if err := i.units.start(ctx, r.unit()); err != nil {
		return fmt.Errorf("workflow did not become ready; inspect journalctl -u %s", r.unit())
	}
	if err := i.units.enable(ctx, r.unit()); err != nil {
		return err
	}
	if pending {
		r.Status = "installed"
		return save(dir, *r)
	}
	return nil
}

func (i *Installer) Uninstall(ctx context.Context, name string) error {
	return i.locked(ctx, name, func(dir string) error {
		r, err := load(dir)
		if err != nil {
			return err
		}
		if r.Status == "retired" {
			return nil
		}
		r.Status = "retiring"
		if err := save(dir, r); err != nil {
			return err
		}
		if err := i.units.remove(ctx, r.unit(), r.marker()); err != nil {
			return err
		}
		if err := i.units.reload(ctx); err != nil {
			return err
		}
		r.Status = "retired"
		return save(dir, r)
	})
}
