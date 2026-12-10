package workflow

import (
	"context"
	"encoding/json"
	"errors"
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
	"time"

	"github.com/lumiqo/lumiqot-linux/internal/gitidentity"
	"gopkg.in/yaml.v3"
)

type fakeUnits struct {
	files      map[string]string
	failReload int
	failRemove bool
	failStart  bool
	onRestart  func(context.Context) error
	restarts   int
	starts     int
	enabled    bool
	active     bool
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
	s.enabled, s.active = false, false
	return nil
}

func (s *fakeUnits) reload(context.Context) error {
	if s.failReload > 0 {
		s.failReload--
		return errors.New("simulated reload failure")
	}
	return nil
}

func (s *fakeUnits) start(context.Context, string) error {
	if s.failStart {
		s.failStart = false
		return errors.New("simulated readiness failure")
	}
	if !s.active {
		s.active = true
		s.starts++
	}
	return nil
}

func (s *fakeUnits) restart(ctx context.Context, _ string) error {
	if s.onRestart != nil {
		if err := s.onRestart(ctx); err != nil {
			return err
		}
	}
	s.restarts++
	s.active = true
	return nil
}

func (s *fakeUnits) enable(context.Context, string) error {
	s.enabled = true
	return nil
}

type fakeGitea struct {
	mu                 sync.Mutex
	t                  *testing.T
	root               string
	server             *httptest.Server
	g                  *gitea
	repos              map[string]remoteRepo
	loseCreateResponse bool
	creates            int
	backend            http.Handler
}

func newFakeGitea(t *testing.T) *fakeGitea {
	t.Helper()
	root := t.TempDir()
	helper := filepath.Join(root, "fixture-credential-helper")
	writeFile(t, helper, "#!/bin/sh\nexit 0\n", 0755)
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
	fake.g = &gitea{URL: fake.server.URL, InstanceID: strings.Repeat("a", 32), token: "test-token", GitCredentialHelper: "!" + helper}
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
	output := json.NewEncoder(w)
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v1/user":
		_ = output.Encode(map[string]int{"id": 17})
	case "POST /api/v1/orgs/workflow/repos":
		var body struct {
			Name          string `json:"name"`
			Private       bool   `json:"private"`
			AutoInit      bool   `json:"auto_init"`
			DefaultBranch string `json:"default_branch"`
			Description   string `json:"description"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || !body.Private || body.AutoInit ||
			body.DefaultBranch != "main" {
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
			_, err := git(r.Context(), f.gitPath(name), nil, "rev-parse", "--verify", "refs/heads/main")
			repo.Empty = err != nil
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

func writeFile(t *testing.T, name, content string, perm os.FileMode) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
}

const demoScript = `# /// script
# requires-python = ">=3.11"
# dependencies = []
# ///
# /// lumiqot
# name = "demo"
# description = "Workflow test"
# repositories = ["other.gitea/review", "owner/shared"]
# ///
raise AssertionError("The fixture must never execute this source")
`

func testInstaller(t *testing.T, service *fakeGitea) (*Installer, *fakeUnits) {
	t.Helper()
	if os.Getuid() == 0 || os.Geteuid() == 0 {
		t.Skip("workflow installation requires a non-root user")
	}
	home := filepath.Join(t.TempDir(), "home % workflow")
	config := filepath.Join(home, "worker.json")
	installer, err := New(home, "/bin/true", "/bin/true", config)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(bin, "uv"), "#!/bin/sh\nexit 0\n", 0755)
	units := &fakeUnits{files: make(map[string]string)}
	installer.units = units
	installer.resolve = func(context.Context, registration, string, bool) error { return nil }
	credentials := filepath.Join(home, "client.env")
	data, err := json.Marshal(map[string]any{"nats": map[string]string{"credentials_file": credentials}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, config, string(data), 0600)
	writeFile(t, credentials, "NATS_URL=nats://127.0.0.1:12345\nNATS_TOKEN="+strings.Repeat("ab", 32)+"\n", 0600)
	installer.gitea = func(context.Context) (*gitea, error) { return service.g, nil }
	installer.workerCall = func(_ context.Context, args ...string) ([]byte, error) {
		switch args[1] {
		case "workflow-organization":
			return nil, nil
		case "workflow-prepare":
			return []byte(`{"artifact_repository":"workflow.local.gitea/gitea.demo.local","artifact_repository_id":2,"codex_label_id":42}`), nil
		default:
			t.Fatalf("unexpected Worker invocation: %v", args)
			return nil, nil
		}
	}
	return installer, units
}

func TestScriptInstallerResumesAndRetires(t *testing.T) {
	f := newFakeGitea(t)
	i, units := testInstaller(t, f)
	ctx := t.Context()
	source := []byte(demoScript)

	resolve := i.resolve
	i.resolve = func(context.Context, registration, string, bool) error {
		return errors.New("dependency resolution failed")
	}
	if _, err := i.Install(ctx, source); err == nil || f.creates != 0 || len(units.files) != 0 {
		t.Fatalf("dependency failure created remote resources or a unit: %v", err)
	}
	i.resolve = resolve

	// The initial commit uses the user's Git identity at creation time.
	t.Setenv("HOME", t.TempDir())
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	setGitUser := func(name, email string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(config, "git"), 0700); err != nil {
			t.Fatal(err)
		}
		value := "[user]\n\tname = " + name + "\n\temail = " + email + "\n"
		if err := os.WriteFile(filepath.Join(config, "git", "config"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	setGitUser("Workflow Test", "initial@example.test")
	f.loseCreateResponse = true
	if _, err := i.Install(ctx, source); err == nil || f.creates != 1 {
		t.Fatalf("lost create response was not recorded: %v", err)
	}
	setGitUser("Updated Test", "changed@example.test")
	units.failStart = true
	if _, err := i.Install(ctx, source); err == nil || len(units.files) != 0 || units.enabled {
		t.Fatalf("readiness failure did not remove the uncommitted unit: %v", err)
	}
	result, err := i.Install(ctx, source)
	if err != nil || f.creates != 1 || !units.active || !units.enabled || units.starts != 1 {
		t.Fatalf("same script did not converge on one service and repo: %+v, %v", result, err)
	}
	if result.Repository != "workflow.gitea/demo" || result.RootIssue.LabelID != 42 ||
		!reflect.DeepEqual(result.RootIssue.AuthorIDs, []int64{17}) ||
		!strings.Contains(result.RootIssue.Body, "<!-- lumiqot-workflow-root:"+result.WorkflowID+" -->\n/ai artifact-type workflow-results\n") ||
		!strings.Contains(result.RootIssue.Body, "results.jsonl") {
		t.Fatalf("invalid root issue contract: %+v", result)
	}
	identity, err := git(ctx, f.gitPath(result.Slug), nil, "log", "-1", "--format=%an <%ae> / %cn <%ce>", result.CommitSHA)
	if err != nil || strings.TrimSpace(identity) != "Workflow Test <initial@example.test> / Workflow Test <initial@example.test>" {
		t.Fatalf("workflow retry changed initial commit identity: %q, %v", identity, err)
	}
	for file, want := range map[string]string{
		"workflow.py": demoScript, ".lumiqo/artifacts/workflow-results.yaml": "results.jsonl",
		".lumiqo/workspace.yaml": "provider: gitea",
	} {
		out, err := git(ctx, f.gitPath(result.Slug), nil, "show", result.CommitSHA+":"+file)
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("committed %s: %q, %v", file, out, err)
		}
	}
	agents, err := git(ctx, f.gitPath(result.Slug), nil, "show", result.CommitSHA+":AGENTS.md")
	if err != nil || agents != string(taskAgents) {
		t.Fatalf("initial commit lacks the task instructions: %v", err)
	}
	// The generated file must describe the same output used by the root
	// Issue and SDK child Issues, including the stricter SDK verification.
	for _, want := range []string{
		"both root and child Issues", "workflow-results",
		"$LUMIQO_ARTIFACT_DIR/results.jsonl", "UTF-8", "one valid JSON value per physical line",
		"no blank lines", "zero-byte", "8 MiB", "files/report.md", "Git LFS pointer",
		"LUMIQO_ARTIFACT_TYPE", "LUMIQO_ARTIFACT_DEFINITION", "LUMIQO_ISSUE_NUMBER", "LUMIQO_REPOSITORY",
		"repository, commit SHA, and path", "one-based physical JSONL line",
	} {
		if !strings.Contains(agents, want) {
			t.Errorf("committed AGENTS.md lacks %q", want)
		}
	}
	_, example, ok := strings.Cut(agents, "```jsonl\n")
	example, _, closed := strings.Cut(example, "\n```")
	if !ok || !closed {
		t.Fatal("AGENTS.md lacks a fenced JSONL example")
	}
	for _, line := range strings.Split(example, "\n") {
		if !json.Valid([]byte(line)) {
			t.Errorf("invalid JSONL example line: %q", line)
		}
	}
	bare := f.gitPath(result.Slug)
	userTree := filepath.Join(t.TempDir(), "user-tree")
	if _, err := git(ctx, bare, nil, "worktree", "add", "--detach", userTree, "main"); err != nil {
		t.Fatal(err)
	}
	const userInstructions = "# User-maintained task instructions\n"
	writeFile(t, filepath.Join(userTree, "AGENTS.md"), userInstructions, 0644)
	if _, err := git(ctx, userTree, nil, "add", "AGENTS.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, userTree, nil, "-c", "user.name=Test User", "-c", "user.email=user@example.test",
		"commit", "-m", "Customize task instructions"); err != nil {
		t.Fatal(err)
	}
	userHead, err := git(ctx, userTree, nil, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := git(ctx, bare, nil, "update-ref", "refs/heads/main", strings.TrimSpace(userHead), result.CommitSHA); err != nil {
		t.Fatal(err)
	}
	again, err := i.Install(ctx, source)
	if err != nil || !reflect.DeepEqual(again, result) || units.starts != 1 {
		t.Fatalf("active retry changed the result: %+v, %v", again, err)
	}
	agents, err = git(ctx, bare, nil, "show", "main:AGENTS.md")
	if err != nil || agents != userInstructions {
		t.Fatalf("reinstall changed user instructions: %q, %v", agents, err)
	}
	units.active = false
	restarted, err := i.Install(ctx, source)
	if err != nil || !reflect.DeepEqual(restarted, result) || units.starts != 2 {
		t.Fatalf("restart changed registration identity: %+v, %v", restarted, err)
	}
	units.failRemove = true
	if err := i.Uninstall(ctx, result.Name); err == nil {
		t.Fatal("uninstall reported success after stop failed")
	}
	if _, err := i.Install(ctx, source); err == nil {
		t.Fatal("install resurrected a retiring workflow")
	}
	for range 2 {
		if err := i.Uninstall(ctx, result.Name); err != nil {
			t.Fatal(err)
		}
	}
	if units.active || units.enabled || len(units.files) != 0 {
		t.Fatal("uninstall kept the service registered")
	}
	if _, err := git(ctx, f.gitPath(result.Slug), nil, "cat-file", "-e", result.CommitSHA); err != nil {
		t.Fatal("uninstall removed the source commit")
	}
	cfg, err := load(filepath.Join(i.root, result.Name))
	if err != nil || cfg.Status != "retired" {
		t.Fatalf("missing tombstone: %v, %v", cfg.Status, err)
	}
}

func TestInitialTaskCommitResumesLegacyIntent(t *testing.T) {
	source := []byte(demoScript)
	meta, err := Parse(source)
	if err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(t.TempDir(), "tree")
	if err := writeTree(tree, meta, source); err != nil {
		t.Fatal(err)
	}
	r := registration{CreatedAt: time.Unix(1700000000, 0), Repository: taskRepository{Name: "workflow/demo"}}
	value := gitidentity.Identity{Name: "Lumiqot Workflow", Email: "workflow@lumiqot.local"}
	legacy, err := initialCommit(t.Context(), t.TempDir(), tree, r.Repository.Name, r.CreatedAt,
		gitidentity.Roles{Author: value, Committer: value})
	if err != nil {
		t.Fatal(err)
	}
	r.Repository.Commit = legacy
	bare := t.TempDir()
	got, err := initialTaskCommit(t.Context(), bare, tree, r)
	if err != nil || got != legacy {
		t.Fatalf("changed the saved creation intent: %q, %v", got, err)
	}
	paths, err := git(t.Context(), bare, nil, "ls-tree", "--name-only", got)
	if err != nil || strings.Contains(paths, "AGENTS.md") {
		t.Fatalf("unexpected legacy commit tree: %q, %v", paths, err)
	}
}

func TestScriptMetadata(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"missing block", "# /// lumiqot", "# other"},
		{"invalid TOML", `name = "demo"`, "name = ["},
		{"invalid name", `name = "demo"`, `name = "../foo"`},
		{"unknown key", `name = "demo"`, `nmae = "demo"`},
		{"duplicate block", "raise AssertionError", "# /// lumiqot\n# ///\nraise AssertionError"},
		{"invalid dependency", "dependencies = []", "dependencies = [17]"},
		{"invalid repo", "other.gitea/review", "https://gitea/review"},
		{"duplicate repo", "owner/shared", "OTHER.gitea/review"},
		{"local repo", "other.gitea/review", "other.local.gitea/review"},
		{"legacy metadata", `name = "demo"`, "name = \"demo\"\n# root_types = [\"report\"]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(strings.Replace(demoScript, tc.old, tc.replacement, 1))); err == nil {
				t.Fatal("accepted invalid metadata")
			}
		})
	}
	if _, err := Parse([]byte(strings.ReplaceAll(demoScript, "\n", "\r\n"))); err != nil {
		t.Fatal(err)
	}
	minimal := "# /// script\n# requires-python = \">=3.11\"\n# dependencies = []\n# ///\n\n" +
		"# /// lumiqot\n# name = \"minimal\"\n# ///\n"
	if _, err := Parse([]byte(minimal)); err != nil {
		t.Fatal(err)
	}
}

func TestResolveDependenciesFailure(t *testing.T) {
	uv, err := exec.LookPath("uv")
	if err != nil {
		t.Skip("requires uv")
	}
	if err := exec.Command(uv, "python", "find", "--system", ">=3.11").Run(); err != nil {
		t.Skip("requires Python 3.11 or newer")
	}
	dir, home := t.TempDir(), t.TempDir()
	source := strings.Replace(demoScript, "dependencies = []", `dependencies = ["missing-fixture @ file:///nonexistent-lumiqot-wheel.whl"]`, 1)
	writeFile(t, filepath.Join(dir, "workflow.py"), string(runtimeSource([]byte(source))), 0600)
	if err := resolveDependencies(t.Context(), home, registration{UVPath: uv}, dir, true); err == nil || strings.Contains(err.Error(), "nonexistent-lumiqot") {
		t.Fatalf("expected a redacted dependency error: %v", err)
	}
	writeFile(t, filepath.Join(dir, "workflow.py"), string(runtimeSource([]byte(demoScript))), 0600)
	if err := resolveDependencies(t.Context(), home, registration{UVPath: uv}, dir, true); err != nil {
		t.Fatalf("uv could not resolve the corrected script: %v", err)
	}
}

func TestWriteRepositoriesWorkspace(t *testing.T) {
	script := func(extra string) []byte {
		return []byte(strings.Replace(demoScript, `# repositories = ["other.gitea/review", "owner/shared"]`,
			`# repositories = ["other.gitea/review", "owner/shared"]`+"\n"+extra, 1))
	}
	meta, err := Parse(script("# write_repositories = [\"owner/target\", \"mine.gitea/docs\"]"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := meta.workspace()
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Repositories map[string]map[string]string `yaml:"repositories"`
	}
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	want := map[string][3]string{
		"related-1": {"gitea", "review", "read"}, "related-2": {"github", "shared", "read"},
		"related-3": {"github", "target", "write"}, "related-4": {"gitea", "docs", "write"},
	}
	if len(manifest.Repositories) != len(want) {
		t.Fatalf("unexpected members: %v", manifest.Repositories)
	}
	for alias, w := range want {
		got := manifest.Repositories[alias]
		if got["provider"] != w[0] || got["repository"] != w[1] || got["access"] != w[2] {
			t.Fatalf("%s = %v, want %v", alias, got, w)
		}
	}
	tree := filepath.Join(t.TempDir(), "tree")
	if err := writeTree(tree, meta, script("")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tree, ".lumiqo", "workspace.yaml")); err != nil {
		t.Fatal(err)
	}
	// Write-only metadata still generates a manifest.
	only := Metadata{Name: "demo", WriteRepositories: []string{"owner/target"}}
	if err := only.validate(); err != nil {
		t.Fatal(err)
	}
	tree = filepath.Join(t.TempDir(), "tree")
	if err := writeTree(tree, only, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tree, ".lumiqo", "workspace.yaml")); err != nil {
		t.Fatal(err)
	}
	for name, extra := range map[string]string{
		"duplicate across arrays": `# write_repositories = ["OWNER/Shared"]`,
		"duplicate within write":  `# write_repositories = ["a/b", "A/B"]`,
		"local":                   `# write_repositories = ["a.local.gitea/b"]`,
		"too many combined":       `# write_repositories = [` + `"a/1","a/2","a/3","a/4","a/5","a/6","a/7","a/8","a/9","a/10","a/11","a/12","a/13","a/14","a/15"]`,
	} {
		if _, err := Parse(script(extra)); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	// 2 read + 14 write = 16 is allowed.
	if _, err := Parse(script(`# write_repositories = ["a/1","a/2","a/3","a/4","a/5","a/6","a/7","a/8","a/9","a/10","a/11","a/12","a/13","a/14"]`)); err != nil {
		t.Fatal(err)
	}
}
