package workflow

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/lumiqo/lumiqot-linux/internal/shortcut"
)

type fakeUnits struct {
	files      map[string]string
	failReload int
	failRemove bool
}

func (s *fakeUnits) check(_ context.Context, unit, marker string, allowOwned bool) error {
	if raw := s.files[unit]; raw != "" && (!allowOwned || !strings.HasPrefix(raw, "# "+marker+"\n")) {
		return errors.New("unit collision")
	}
	return nil
}

func (s *fakeUnits) register(_ context.Context, unit, contents string) error {
	if old := s.files[unit]; old != "" && old != contents {
		return errors.New("unit changed")
	}
	s.files[unit] = contents
	return nil
}

func (s *fakeUnits) remove(ctx context.Context, unit, marker string) error {
	if s.failRemove {
		s.failRemove = false
		return errors.New("simulated stop failure")
	}
	if err := s.check(ctx, unit, marker, true); err != nil {
		return err
	}
	delete(s.files, unit)
	return nil
}

func (s *fakeUnits) reload(context.Context) error {
	if s.failReload > 0 {
		s.failReload--
		return errors.New("simulated reload failure")
	}
	return nil
}

type fakeGitea struct {
	mu                 sync.Mutex
	t                  *testing.T
	root               string
	server             *httptest.Server
	g                  *gitea
	repos              map[string]remoteRepo
	org                bool
	loseCreateResponse bool
	creates            int
	backend            http.Handler
	packageSource      http.Handler
}

func newFakeGitea(t *testing.T) *fakeGitea {
	t.Helper()
	root := t.TempDir()
	tea := filepath.Join(root, "tea")
	writeFile(t, tea, "#!/bin/sh\nexit 0\n", 0755)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(gitPath, "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(string(out)), "git-http-backend"),
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=workflow-test"},
	}
	fake := &fakeGitea{t: t, root: root, repos: make(map[string]remoteRepo), backend: backend}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	fake.g = &gitea{URL: fake.server.URL, InstanceID: "test-instance", token: "test-token", Tea: tea}
	return fake
}

func (f *fakeGitea) serve(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
		f.backend.ServeHTTP(w, r)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "token test-token" {
		http.Error(w, "unauthorized", 401)
		return
	}
	if f.packageSource != nil && strings.HasPrefix(r.URL.Path, "/api/v1/repos/owner/workflow/") {
		f.packageSource.ServeHTTP(w, r)
		return
	}
	output := json.NewEncoder(w)
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v1/orgs/workflow":
		if !f.org {
			http.NotFound(w, r)
			return
		}
		_ = output.Encode(map[string]any{"id": 44, "visibility": "private", "description": orgMarker})
	case "POST /api/v1/orgs":
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["username"] != "workflow" ||
			body["description"] != orgMarker || body["visibility"] != "private" || f.org {
			http.Error(w, "invalid organization", 422)
			return
		}
		f.org = true
		_ = output.Encode(map[string]any{"id": 44, "visibility": "private", "description": orgMarker})
	case "POST /api/v1/orgs/workflow/repos":
		var body struct {
			Name          string `json:"name"`
			Private       bool   `json:"private"`
			AutoInit      bool   `json:"auto_init"`
			DefaultBranch string `json:"default_branch"`
			Description   string `json:"description"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || !body.Private || body.AutoInit ||
			body.DefaultBranch != "main" || !f.org {
			http.Error(w, "invalid repository", 422)
			return
		}
		name := "workflow/" + body.Name
		if f.repos[name].ID != 0 {
			http.Error(w, "already exists", 409)
			return
		}
		path := f.gitPath(name)
		if err := os.MkdirAll(path, 0700); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if _, err := git(r.Context(), path, nil, "init", "--bare", "--initial-branch=main", "--quiet"); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if _, err := git(r.Context(), path, nil, "config", "http.receivepack", "true"); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		f.creates++
		repo := remoteRepo{ID: int64(f.creates), Name: name, Private: true, Description: body.Description, DefaultBranch: "main"}
		f.repos[name] = repo
		if f.loseCreateResponse {
			f.loseCreateResponse = false
			http.Error(w, "simulated lost create response", 500)
			return
		}
		_ = output.Encode(repo)
	default:
		name := strings.TrimPrefix(r.URL.Path, "/api/v1/repos/")
		repo, exists := f.repos[name]
		if !exists {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case "PATCH":
			var body map[string]bool
			if json.NewDecoder(r.Body).Decode(&body) != nil || !reflect.DeepEqual(body, map[string]bool{"has_issues": true}) {
				http.Error(w, "invalid Issue setting", 422)
				return
			}
			repo.HasIssues = true
			f.repos[name] = repo
		case "GET":
		default:
			http.Error(w, "unexpected method", 405)
			return
		}
		_ = output.Encode(repo)
	}
}

func (f *fakeGitea) gitPath(name string) string {
	return filepath.Join(f.root, name+".git")
}

func makeInstaller(t *testing.T, data []byte) (*Installer, *fakeUnits) {
	t.Helper()
	if os.Getuid() == 0 || os.Geteuid() == 0 {
		t.Skip("workflow installation requires a non-root user")
	}
	home := filepath.Join(t.TempDir(), "home % workflow")
	installer, err := New(home, "", "")
	if err != nil {
		t.Fatal(err)
	}
	installer.resolve = func(context.Context, string, string) (string, error) { return strings.Repeat("f", 40), nil }
	installer.download = func(_ context.Context, _, _, directory string) error {
		return extractPackage(bytes.NewReader(data), directory)
	}
	installer.natsEnvironment = filepath.Join(t.TempDir(), "client.env")
	writeFile(t, installer.natsEnvironment, "NATS_URL=nats://127.0.0.1:12345\nNATS_TOKEN="+workflowTestToken+"\n", 0600)
	units := &fakeUnits{files: make(map[string]string)}
	installer.units = units
	return installer, units
}

const workflowTestToken = "abababababababababababababababababababababababababababababababab"

const demoManifest = `version: 1
name: demo
parameters:
  target_repository:
    required: true
repositories:
  research:
    template: tasks/research
setup:
  - [./prepare, "$HOME", ";", "two words"]
services:
  - name: discovery
    command: [/usr/bin/true, "$HOME", ";"]
`

func demoArchive(t *testing.T) []byte {
	t.Helper()
	return archive(t,
		archiveFile{"demo/.lumiqo/workflow.yaml", demoManifest, tar.TypeReg, 0644},
		archiveFile{"demo/tasks/research/AGENTS.md", "# Research\n", tar.TypeReg, 0644},
		archiveFile{"demo/tasks/research/.lumiqo/artifacts.yaml", "version: 1\n", tar.TypeReg, 0644},
		archiveFile{"demo/package-only", "not in the template", tar.TypeReg, 0644},
		archiveFile{"demo/prepare", `#!/bin/sh
set -eu
test "$#" -eq 3
test "$1" = '$HOME'
test "$2" = ';'
test "$3" = 'two words'
test "$NATS_URL" = nats://127.0.0.1:12345
test "$NATS_TOKEN" = ` + workflowTestToken + `
test -f "$LUMIQOT_WORKFLOW_CONFIG"
test -f .lumiqo/workflow.yaml
printf 'run\n' >> "$LUMIQOT_WORKFLOW_STATE_DIR/count"
if [ ! -f "$LUMIQOT_WORKFLOW_STATE_DIR/attempted" ]; then
   touch "$LUMIQOT_WORKFLOW_STATE_DIR/attempted"
   exit 1
fi
`, tar.TypeReg, 0755},
	)
}

func TestWorkflowLifecycle(t *testing.T) {
	for _, provider := range []string{"github", "gitea"} {
		t.Run(provider, func(t *testing.T) { testWorkflowLifecycle(t, provider) })
	}
}

func testWorkflowLifecycle(t *testing.T, provider string) {
	ctx := t.Context()
	t.Setenv("NATS_URL", "nats://inherited.invalid:4222")
	t.Setenv("NATS_TOKEN", "inherited-token")
	data := demoArchive(t)
	i, units := makeInstaller(t, data)
	fake := newFakeGitea(t)
	revision := strings.Repeat("f", 40)
	var sourceInstanceID string
	if provider == "gitea" {
		sourceInstanceID = fake.g.InstanceID
		fake.packageSource = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.EscapedPath() {
			case "GET /api/v1/repos/owner/workflow/git/commits/release%2Fv1":
				_ = json.NewEncoder(w).Encode(map[string]string{"sha": revision})
			case "GET /api/v1/repos/owner/workflow/archive/" + revision + ".tar.gz":
				_, _ = w.Write(data)
			default:
				t.Errorf("unexpected source request %s %s", r.Method, r.URL)
				http.NotFound(w, r)
			}
		})
	}
	install := func(id string, params map[string]string) (*Installation, error) {
		return i.InstallFrom(ctx, provider, "owner/workflow", "release/v1", id, params)
	}
	fake.loseCreateResponse = true
	i.gitea = func(context.Context) (*gitea, error) { return fake.g, nil }
	dir := filepath.Join(i.home, ".local", "share", "lumiqot", "workflows", "pd")
	registry := shortcut.Registry{Path: filepath.Join(i.home, ".config", "lumiqot", "shortcuts.yaml")}
	params := map[string]string{"target_repository": "unrelated/existing"}
	if _, err := install("", nil); err == nil {
		t.Fatal("accepted missing parameter")
	}
	if _, err := os.Stat(i.root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid manifest changed local state: %v", err)
	}
	cfg, err := install("PD", params)
	if err == nil || cfg == nil || cfg.ID != "pd" || cfg.Status != "failed" || cfg.Stage != "repositories" {
		t.Fatalf("lost create response: %+v, %v", cfg, err)
	}
	record, err := registry.Resolve("pd")
	if err != nil || record.Type != "workflow" || record.Target != filepath.Join(dir, recordName) {
		t.Fatalf("registry: %+v, %v", record, err)
	}
	packageSource := fake.packageSource
	if provider == "gitea" {
		fake.mu.Lock()
		fake.packageSource = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("resume requested the source again: %s", r.URL)
			http.NotFound(w, r)
		})
		fake.mu.Unlock()
		other := *fake.g
		other.InstanceID = "replacement-instance"
		i.gitea = func(context.Context) (*gitea, error) { return &other, nil }
		if _, err := i.Resume(ctx, "pd"); err == nil || !strings.Contains(err.Error(), "identity changed") {
			t.Fatalf("resume with replaced task repository server: %v", err)
		}
		i.gitea = func(context.Context) (*gitea, error) { return fake.g, nil }
	}
	cfg, err = i.Resume(ctx, "pd")
	if err == nil || cfg.Status != "failed" || cfg.Stage != "setup" || !cfg.Repositories["research"].Published {
		t.Fatalf("setup failure: %+v, %v", cfg, err)
	}
	repo := cfg.Repositories["research"]
	if repo.Name != "workflow/pd-research" || repo.ID != 1 || repo.Provider != "gitea" ||
		repo.Host != fake.server.URL || repo.InstanceID != fake.g.InstanceID {
		t.Fatalf("repository mapping: %+v", repo)
	}
	gitPath := fake.gitPath(repo.Name)
	got, err := git(ctx, gitPath, nil, "rev-parse", "refs/heads/main")
	if err != nil || strings.TrimSpace(got) != repo.Commit {
		t.Fatalf("pushed branch: %q, %v", got, err)
	}
	remote, err := fake.g.repository(ctx, repo.Name)
	if err != nil || !remote.Private || !remote.HasIssues || remote.DefaultBranch != "main" || remote.Archived || remote.Mirror {
		t.Fatalf("repository is not eligible for Worker discovery: %+v, %v", remote, err)
	}
	tree, err := git(ctx, gitPath, nil, "ls-tree", "-r", "--name-only", "main")
	if err != nil || tree != ".lumiqo/artifacts.yaml\nAGENTS.md\n" {
		t.Fatalf("template tree: %q, %v", tree, err)
	}
	units.failReload = 1
	cfg, err = i.Resume(ctx, "pd")
	if err == nil || cfg.Status != "failed" || cfg.Stage != "units" || cfg.SetupDone != 1 || len(units.files) != 1 {
		t.Fatalf("reload failure: %+v, %v", cfg, err)
	}
	cfg, err = i.Resume(ctx, "pd")
	if err != nil || cfg.Status != "installed" || cfg.Parameters["target_repository"] != params["target_repository"] {
		t.Fatalf("resume: %+v, %v", cfg, err)
	}
	if cfg.Source != "owner/workflow" || cfg.SourceProvider != provider ||
		cfg.SourceInstanceID != sourceInstanceID || cfg.Revision != revision {
		t.Fatalf("saved source changed during resume: %+v", cfg)
	}
	stateDir := filepath.Join(dir, "state")
	if cfg.StateDirectory != stateDir {
		t.Fatalf("state directory: got %q, want %q", cfg.StateDirectory, stateDir)
	}
	unit := units.files["lumiqot-workflow-pd-discovery.service"]
	for _, want := range []string{
		"WorkingDirectory=" + strings.ReplaceAll(filepath.Join(dir, "program"), "%", "%%"),
		"Environment=" + unitQuote("LUMIQOT_WORKFLOW_CONFIG="+filepath.Join(dir, recordName)),
		"Environment=" + unitQuote("LUMIQOT_WORKFLOW_STATE_DIR="+stateDir),
	} {
		if !strings.Contains(unit, want+"\n") {
			t.Errorf("generated unit is missing %q", want)
		}
	}
	stateFile := filepath.Join(stateDir, "count")
	count, err := os.ReadFile(stateFile)
	if err != nil || string(count) != "run\nrun\n" {
		t.Fatalf("unexpected setup retries: %q, %v", count, err)
	}
	saved, err := os.ReadFile(filepath.Join(dir, recordName))
	if err != nil || bytes.Contains(saved, []byte(fake.g.token)) || !bytes.Contains(saved, []byte(cfg.Revision)) {
		t.Fatalf("bad installation record: %v", err)
	}
	units.failRemove = true
	if err := i.Uninstall(ctx, "pd"); err == nil {
		t.Fatal("stop failure was ignored")
	}
	cfg, err = i.Info("pd")
	if err != nil || cfg.Status != "uninstalling" || len(units.files) != 1 {
		t.Fatalf("uninstall progress: %+v, %v", cfg, err)
	}
	if err := i.Uninstall(ctx, "pd"); err != nil {
		t.Fatal(err)
	}
	if err := i.Uninstall(ctx, "PD"); err != nil {
		t.Fatalf("repeated uninstall: %v", err)
	}
	cfg, err = i.Info("pd")
	if err != nil || cfg.Status != "uninstalled" || len(units.files) != 0 {
		t.Fatalf("uninstalled state: %+v, %v", cfg, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "program")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("program was retained: %v", err)
	}
	for _, retained := range []string{stateFile, gitPath} {
		if _, err := os.Stat(retained); err != nil {
			t.Errorf("lost retained data %s: %v", retained, err)
		}
	}
	fake.mu.Lock()
	fake.packageSource = packageSource
	fake.mu.Unlock()
	if _, err := install("pd", params); !errors.Is(err, shortcut.ErrRetired) {
		t.Fatalf("reused retired shortcut: %v", err)
	}
}

func TestWorkflowPreflightProtectsExistingResources(t *testing.T) {
	i, units := makeInstaller(t, demoArchive(t))
	fake := newFakeGitea(t)
	fake.org = true
	fake.repos["workflow/w1-research"] = remoteRepo{ID: 99, Name: "workflow/w1-research", Description: "existing"}
	i.gitea = func(context.Context) (*gitea, error) { return fake.g, nil }
	params := map[string]string{"target_repository": "owner/repo"}
	if _, err := i.Install(t.Context(), "owner/workflow", "", "", params); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing repository was accepted: %v", err)
	}
	if _, err := i.registry.Resolve("w1"); !errors.Is(err, shortcut.ErrUnknown) {
		t.Fatalf("reserved shortcut on collision: %v", err)
	}
	remote, err := fake.g.repository(t.Context(), "workflow/w1-research")
	if err != nil || remote.ID != 99 || remote.HasIssues || remote.Description != "existing" {
		t.Fatalf("changed existing repo: %+v, %v", remote, err)
	}
	units.files[unitName("ab", "discovery")] = "# external unit"
	if _, err := i.Install(t.Context(), "owner/workflow", "", "ab", params); err == nil || !strings.Contains(err.Error(), "unit collision") {
		t.Fatalf("existing unit was accepted: %v", err)
	}
	if _, err := fake.g.repository(t.Context(), "workflow/ab-research"); !errors.Is(err, errMissing) {
		t.Fatalf("created repository despite unit collision: %v", err)
	}
	if _, err := i.registry.Register("cd", "", "other", "somewhere"); err != nil {
		t.Fatal(err)
	}
	if _, err := i.Install(t.Context(), "owner/workflow", "", "cd", params); !errors.Is(err, shortcut.ErrExists) {
		t.Fatalf("existing shortcut was accepted: %v", err)
	}
}

func TestParallelInstancesAndAutomaticIDs(t *testing.T) {
	data := archive(t, archiveFile{"demo/.lumiqo/workflow.yaml", `version: 1
name: demo
repositories:
  task:
    template: tasks
services:
  - name: timerlike
    command: [/usr/bin/true]
`, tar.TypeReg, 0644}, archiveFile{"demo/tasks/.gitignore", "ignored\n", tar.TypeReg, 0644})
	i, units := makeInstaller(t, data)
	fake := newFakeGitea(t)
	i.gitea = func(context.Context) (*gitea, error) { return fake.g, nil }
	results := make(chan error, 4)
	for _, id := range []string{"", "", "demo", "DEMO"} {
		go func() {
			_, err := i.Install(t.Context(), "owner/workflow", "", id, nil)
			results <- err
		}()
	}
	var duplicate int
	for range 4 {
		if err := <-results; errors.Is(err, shortcut.ErrExists) {
			duplicate++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	records, err := i.List()
	if err != nil || duplicate != 1 || len(records) != 3 || len(units.files) != 3 {
		t.Fatalf("parallel results: %+v, %v, duplicate=%d units=%d", records, err, duplicate, len(units.files))
	}
	for _, id := range []string{"demo", "w1", "w2"} {
		cfg, err := i.Info(id)
		if err != nil || cfg.Status != "installed" || cfg.Repositories["task"].Name != fmt.Sprintf("workflow/%s-task", id) {
			t.Fatalf("instance %s: %+v, %v", id, cfg, err)
		}
	}
	if err := i.Uninstall(t.Context(), "w1"); err != nil {
		t.Fatal(err)
	}
	cfg, err := i.Install(t.Context(), "owner/workflow", "", "", nil)
	if err != nil || cfg.ID != "w3" || len(units.files) != 3 {
		t.Fatalf("allocation after retirement: %+v, %v", cfg, err)
	}
	for _, id := range []string{"demo", "w2", "w3"} {
		if units.files[unitName(id, "timerlike")] == "" {
			t.Errorf("missing unit for %s", id)
		}
	}
}

func TestWorkflowResumesReservation(t *testing.T) {
	i, _ := makeInstaller(t, nil)
	dir := i.path("w1")
	if err := os.MkdirAll(filepath.Join(dir, "program"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := &Installation{
		Version: 1, ID: "w1", UID: os.Getuid(), Home: i.home, Status: "reserved",
		Source: "owner/workflow", Revision: strings.Repeat("d", 40), Name: "Test",
		StateDirectory: filepath.Join(dir, "state"), Ownership: strings.Repeat("b", 32),
	}
	if err := save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := i.registry.Resolve("w1"); !errors.Is(err, shortcut.ErrUnknown) {
		t.Fatalf("expected a reservation interrupted before registry write: %v", err)
	}
	installed, err := i.Resume(t.Context(), "w1")
	if err != nil || installed.Status != "installed" || installed.Revision != cfg.Revision {
		t.Fatalf("resume reservation: %+v, %v", installed, err)
	}
	record, err := i.registry.Resolve("w1")
	if err != nil || record.Type != "workflow" || record.Target != filepath.Join(dir, recordName) {
		t.Fatalf("recovered registry target: %+v, %v", record, err)
	}
	cfg.Ownership = "\n" + strings.Repeat("x", 31)
	if err := save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := i.Resume(t.Context(), "w1"); err == nil {
		t.Fatal("accepted a malformed unit ownership marker")
	}
}

func TestManagedGiteaCredentials(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "worker.json")
	worker := filepath.Join(dir, "lumiqo-worker")
	info, err := json.Marshal(gitea{URL: "http://127.0.0.1:3031", InstanceID: "test-instance", DataDir: dir, Tea: filepath.Join(dir, "tea")})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "status.json"), string(info), 0600)
	t.Setenv("TEST_GITEA_STATUS", filepath.Join(dir, "status.json"))
	t.Setenv("TEST_WORKER_CONFIG", config)
	writeFile(t, worker, `#!/bin/sh
test "$#" -eq 4 && test "$1" = -config && test "$2" = "$TEST_WORKER_CONFIG" &&
test "$3" = -mode && test "$4" = gitea-status && cat "$TEST_GITEA_STATUS"
`, 0755)
	credPath := filepath.Join(dir, "credentials.json")
	writeFile(t, credPath, `{"token":"test","instance_id":"test-instance","port":3031}`, 0600)
	g, err := managedGitea(t.Context(), worker, config)
	if err != nil || g.URL != "http://127.0.0.1:3031" || g.token != "test" {
		t.Fatalf("could not consume existing Managed Gitea config: %v", err)
	}
	writeFile(t, credPath, `{"token":"test","instance_id":"different-instance","port":3031}`, 0600)
	if _, err := managedGitea(t.Context(), worker, config); err == nil {
		t.Fatal("accepted credentials for another instance")
	}
}
