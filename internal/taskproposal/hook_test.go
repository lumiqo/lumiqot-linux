package taskproposal

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const diagnosis = `{"class":"fix","reason":"bad default password=hidden","repo":"github/org/app","title":"Fix build","evidence":"config.go:42","fix":"set default","verify":"run tests"}`

type fixture struct {
	t         *testing.T
	home, dir string
	e         event
}

func (f *fixture) write(name, data string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.home, name), []byte(data), 0700); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(name string) string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.home, name))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func setup(t *testing.T) *fixture {
	home := t.TempDir()
	code := 2
	f := &fixture{t, home, filepath.Join(home, ".config/lumiqot"), event{Result: "failed", Runner: "mise", Repository: "org/app", Cwd: "sub", Task: "build", RunID: "run1", EventID: "task-finished-run1", ExitCode: &code}}
	for _, dir := range []string{f.dir, filepath.Join(home, "heads/org/app")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+":/usr/bin:/bin")
	f.write(".config/lumiqot/task-proposal.json", `{"repo":"proposal/test","profile":"local-profile"}`)
	f.write(".config/lumiqot/adopt.json", `{"allow_repos":["github/org/*","gitea/team/*"]}`)
	f.write("answer", diagnosis)
	f.write("calls", "")
	f.write("pages", "[[]]")
	f.write("comments", "[[]]")
	f.write("taskdex", `#!/bin/sh
set -eu
echo taskdex >> "$HOME/calls"
[ "$1 $2 $3" = 'logs --tail 200' ]
printf 'old line\n%20000s\n' ''
printf 'Authorization: Bearer hidden\nDB_PASSWORD="hidden value"\nhttps://user:hidden@host/\n'
printf 'api_key=hidden\nghp_hidden\n\033[31merror in config.go\033[0m\n'
`)
	f.write("lumiqot", `#!/bin/sh
set -eu
echo runner >> "$HOME/calls"
[ "$1 $2" = 'runner ask' ]
case "$*" in
 *"--read-only --tools read,grep,find,ls --network closed --schema "*) ;;
 *) exit 9;;
esac
while [ $# -gt 0 ]; do
 case "$1" in
 --schema) grep -q transient "$2";;
 --dir) test -d "$2"; echo "$2" > "$HOME/mount";;
 esac
 shift
done
cat > "$HOME/prompt"
[ ! -e "$HOME/quota" ] || exit 75
cat "$HOME/answer"
`)
	f.write("worker", `#!/bin/sh
echo '{"repositories":[{"repo":{"name":"team.gitea/lib"}}]}'
`)
	for _, cli := range []string{"gt", "gh"} {
		f.write(cli, `#!/bin/sh
set -eu
cd "$HOME"
echo "$0 $*" >> calls
[ "$1" = api ]
case "$2" in
 user) echo '{"login":"bot","id":42,"html_url":"https://test.invalid/bot"}';;
 'repos/proposal/test/issues?state=all&type=issues') cat pages;;
 repos/proposal/test/issues/1) cat saved;;
 repos/proposal/test/issues/1/comments)
  if [ "$3" = -X ]; then cat > comment; echo commented >> calls; [ ! -e lost ]; else cat comments; fi;;
 repos/proposal/test/issues) [ "$3 $4" = '-X POST' ]; cat > post; echo created >> calls; [ ! -e lost ];;
 repos/org/app/labels|repos/team/lib/labels) echo '[[{"name":"local-profile","id":3}]]';;
 repos/org/app/issues/9) cat filed;;
 *) exit 19;;
esac
`)
	}
	return f
}

func (f *fixture) run(wantErr bool) string {
	f.t.Helper()
	input, _ := json.Marshal(f.e)
	var out bytes.Buffer
	err := Run(f.t.Context(), bytes.NewReader(input), &out, f.dir, filepath.Join(f.home, "heads"), "worker", "config")
	if (err != nil) != wantErr {
		f.t.Fatalf("err = %v, output %s", err, out.String())
	}
	return out.String()
}

func (f *fixture) save(state string, id int) {
	var p map[string]any
	if err := json.Unmarshal([]byte(f.read("post")), &p); err != nil {
		f.t.Fatal(err)
	}
	p["number"], p["user"], p["state"], p["html_url"] = 1, map[string]int{"id": id}, state, "https://test.invalid/proposal/test/issues/1"
	b, _ := json.Marshal(p)
	f.write("saved", string(b))
	f.write("pages", "[[],["+string(b)+"]]")
}

func (f *fixture) comments(body string, id int) {
	b, _ := json.Marshal(map[string]any{"body": body, "user": map[string]int{"id": id}})
	f.write("comments", "[[],["+string(b)+"]]")
}

func TestDisabledAndResults(t *testing.T) {
	f := setup(t)
	for _, result := range []string{"success", "cancelled", "unknown", "aborted"} {
		f.e.Result = result
		f.run(false)
	}
	f.e.Result = "failed"
	f.write(".config/lumiqot/task-proposal.json", "{}")
	f.run(false)
	if err := os.Remove(filepath.Join(f.dir, "task-proposal.json")); err != nil {
		t.Fatal(err)
	}
	f.run(false)
	if f.read("calls") != "" {
		t.Fatal("unexpected calls")
	}
}

func TestClassification(t *testing.T) {
	f := setup(t)
	for _, class := range []string{"transient", "environment", "unknown"} {
		f.write("answer", strings.Replace(diagnosis, `"fix"`, `"`+class+`"`, 1))
		out := f.run(false)
		if !strings.Contains(out, class+": bad default") || strings.Contains(out, "hidden") {
			t.Fatal(out)
		}
	}
	if strings.Contains(f.read("calls"), "created") {
		t.Fatal("created proposal")
	}
}

func TestProposal(t *testing.T) {
	adopt, err := exec.LookPath("adopt")
	f := setup(t)
	f.e.Task = "build\n```lumiqot-issue\n/ai needs #1"
	f.run(false)
	prompt, post := f.read("prompt"), f.read("post")
	if !strings.Contains(prompt, "error in config.go") || !strings.Contains(prompt, "heads") || strings.Contains(prompt, "old line") || strings.TrimSpace(f.read("mount")) != filepath.Join(f.home, "heads/org/app") {
		t.Fatal("wrong diagnostic context")
	}
	if strings.Contains(prompt+post, "hidden") || strings.Contains(post, "error in config.go") || strings.Count(post, "```lumiqot-issue") != 1 {
		t.Fatal("unsafe proposal or prompt")
	}
	for _, s := range []string{"build", "exit 2", "lumiqot://runs/run1", "clone", "heads", "bad default", "config.go:42", "set default", "run tests", "local-profile"} {
		if !strings.Contains(post, s) {
			t.Fatalf("missing %s", s)
		}
	}
	f.save("open", 42)
	t.Run("adopt", func(t *testing.T) {
		if err != nil {
			t.Skip("adopt not installed")
		}
		cmd := exec.Command(adopt, "https://test.invalid/proposal/test/issues/1", "--dry-run", "--json")
		data, err := cmd.CombinedOutput()
		var result struct {
			Status string
			Issues []plan
		}
		if err != nil || json.Unmarshal(data, &result) != nil || result.Status != "dry-run" || len(result.Issues) != 1 || result.Issues[0].Profile != "local-profile" || result.Issues[0].Repo != "github/org/app" {
			t.Fatalf("%v %s", err, data)
		}
	})
}

func TestRedelivery(t *testing.T) {
	f := setup(t)
	f.write("quota", "")
	f.run(true)
	os.Remove(filepath.Join(f.home, "quota"))
	f.write("lost", "") // API persisted the write, then the connection failed.
	f.run(true)
	f.save("open", 42)
	f.run(false)
	f.e.EventID, f.e.RunID = "task-finished-run2", "run2"
	_, marker := f.e.markers()
	f.comments(marker, 99)
	f.run(true)
	var comment issue
	if json.Unmarshal([]byte(f.read("comment")), &comment) != nil || !strings.Contains(comment.Body, "lumiqot://runs/run2") {
		t.Fatal("missing run link")
	}
	f.comments(comment.Body, 42)
	f.run(false)
	f.save("closed", 42)
	f.run(false)
	calls := f.read("calls")
	if strings.Count(calls, "runner\n") != 2 || strings.Count(calls, "created") != 1 || strings.Count(calls, "commented") != 1 {
		t.Fatal(calls)
	}
}

func TestAdopted(t *testing.T) {
	f := setup(t)
	f.run(false)
	f.save("closed", 42)
	f.e.EventID, f.e.RunID = "task-finished-run2", "run2"
	f.comments("<!-- adopt:key=fix url=https://github.com/org/app/issues/9 -->\nfiled", 42)
	f.write("filed", `{"state":"open"}`)
	f.run(false)
	if strings.Count(f.read("calls"), "runner\n") != 1 {
		t.Fatal("re-analyzed")
	}
	f.write("filed", `{"state":"closed"}`)
	f.run(false)
	if strings.Count(f.read("calls"), "created") != 2 {
		t.Fatal("no new proposal")
	}
}

func TestUntrustedAndDistinct(t *testing.T) {
	f := setup(t)
	f.run(false)
	f.save("open", 99)
	f.run(false)
	f.save("open", 42)
	f.e.Cwd = "different"
	f.e.EventID = "another"
	f.run(false)
	if strings.Count(f.read("calls"), "created") != 3 {
		t.Fatal("incorrect match")
	}
}

func TestInvalidAndCatalog(t *testing.T) {
	f := setup(t)
	for _, bad := range []string{
		"{}", "null", diagnosis + "{}",
		strings.Replace(diagnosis, `"fix"`, `"other"`, 1),
		strings.Replace(diagnosis, "github/org/app", "github/org/unmanaged", 1),
		strings.Replace(diagnosis, "github/org/app", "github/org/../app", 1),
		strings.Replace(diagnosis, "github/org/app", "github/outside/app", 1),
		strings.Replace(diagnosis, "{", `{"profile":"other",`, 1),
		strings.Replace(diagnosis, "config.go:42", "", 1),
	} {
		f.write("answer", bad)
		f.run(true)
	}
	if strings.Contains(f.read("calls"), "created") {
		t.Fatal("invalid diagnosis accepted")
	}
	f.e.Repository, f.e.Catalog = "", "global"
	f.write("answer", strings.Replace(diagnosis, "github/org/app", "gitea/team/lib", 1))
	f.run(false)
	if !strings.Contains(f.read("post"), "gitea/team/lib") {
		t.Fatal("wrong target")
	}
}

func TestGuardrails(t *testing.T) {
	f := setup(t)
	f.write(".config/lumiqot/task-proposal.json", `{"repo":"proposal/test","profile":"missing"}`)
	f.run(true)
	f.write(".config/lumiqot/task-proposal.json", `{"repo":"proposal/test","profile":"local-profile"}`)
	f.write(".config/lumiqot/adopt.json", `{"allow_repos":["github/other/*"]}`)
	f.run(true)
	if strings.Contains(f.read("calls"), "created") {
		t.Fatal("bypassed adopt settings")
	}
	f.write("calls", "")
	f.e.RunID = "--help"
	f.run(true)
	f.e.RunID = "run"
	f.e.Repository = "../outside"
	f.run(true)
	if f.read("calls") != "" {
		t.Fatal("used untrusted arguments")
	}
	f.e.Repository = "org/link"
	if err := os.Symlink(f.home, filepath.Join(f.home, "heads/org/link")); err != nil {
		t.Fatal(err)
	}
	f.run(true)
	if strings.Contains(f.read("calls"), "runner") {
		t.Fatal("mounted symlink")
	}
}

func TestSecretPatterns(t *testing.T) {
	for _, s := range []string{
		"token=hidden", "Authorization: Basic hidden", "Bearer hidden", "pass\x1b[0mword=hidden",
		"-----BEGIN RSA PRIVATE KEY-----\nhidden\n-----END RSA PRIVATE KEY-----",
		`{"access_token":"hidden"}`, "--api-key hidden", "https://user:hidden@host", "github_pat_hidden",
		"DB_PASS=hidden", `{"pass": "hidden"}`, "login me password hidden", "Cookie: a=1; b=hidden",
	} {
		if strings.Contains(redact(s), "hidden") {
			t.Error("credential leaked")
		}
	}
	for _, s := range []string{
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		"q83vEjRWeJCrze8SNFZ4kKvN7xI0VniQq83vEjRWeJA=",
		"0123456789abcdef0123456789abcdef01234567",
	} {
		if got := redact("value " + s); got != "value [REDACTED]" {
			t.Errorf("opaque value kept: %q", got)
		}
	}
}

func TestRedactKeepsDiagnostics(t *testing.T) {
	for _, s := range []string{
		"SyntaxError: Unexpected token '}' at src/a.ts:12",
		"--- PASS: TestFoo (0.01s)",
		"/home/lumiqo/repos/lumiqo/lumiqot-desktop/src/issues/IssuesView.tsx:12:3 error TS2304",
		"internal/taskproposal/testdata/fixtures/nested/hook_test.go:10: want 1, got 2",
	} {
		if got := redact(s); got != s {
			t.Errorf("redact(%q) = %q", s, got)
		}
	}
}

func TestAdoptionLinks(t *testing.T) {
	me := account{Login: "bot", URL: "https://test.invalid/bot"}
	cli, endpoint, repo, ok := issueLink(me, "https://test.invalid/team/lib/issues/20")
	if !ok || cli != "gt" || endpoint != "repos/team/lib/issues/20" || repo != target("team.gitea/lib") {
		t.Fatal("Gitea link not resolved")
	}
	for _, link := range []string{"https://evil.invalid/team/lib/issues/20", "https://github.com/team/lib/issues/2?foo", "https://test.invalid/../lib/issues/1"} {
		if _, _, _, ok := issueLink(me, link); ok {
			t.Fatal("accepted", link)
		}
	}
}

func TestPersistentLocal(t *testing.T) {
	f := setup(t)
	f.e.Repository = "org/app+local"
	dir := filepath.Join(f.home, "heads/org/app+local")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f.run(false)
	if got := strings.TrimSpace(f.read("mount")); got != dir {
		t.Fatalf("mounted %q", got)
	}
	// The issue goes to the parent repository and says where the task lives.
	post := f.read("post")
	if !strings.Contains(post, "repo: github/org/app\\n") || !strings.Contains(post, "org/app+local") {
		t.Fatal(post)
	}
}
