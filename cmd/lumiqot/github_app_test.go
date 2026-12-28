package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type githubAppFixture struct {
	githubAppStore
	key   *rsa.PrivateKey
	calls []string
	fail  map[string]error
}

func newGitHubApp(t *testing.T) *githubAppFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &githubAppFixture{key: key, fail: map[string]error{}}
	f.githubAppStore = githubAppStore{home: home, run: func(_ context.Context, args ...string) ([]byte, error) {
		call := strings.Join(args, " ")
		f.calls = append(f.calls, call)
		for match, err := range f.fail {
			if strings.Contains(call, match) {
				return nil, err
			}
		}
		return []byte(`{"repositories":[{"repo":{"name":"fixture/repo"}}]}`), nil
	}}
	os.MkdirAll(f.path(""), 0700)
	os.MkdirAll(filepath.Join(home, ".codex"), 0700)
	os.WriteFile(filepath.Join(home, ".codex/auth.json"), []byte("{}"), 0600)
	return f
}

func (f *githubAppFixture) credentials(extra string) string {
	block := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(f.key)})
	encoded, _ := json.Marshal(string(block))
	return `{"app_id":7,"app_slug":"fixture-app","private_key_pem":` + string(encoded) + extra + `}`
}

func (f *githubAppFixture) preview(t *testing.T) string {
	t.Helper()
	result, err := f.githubAppStore.preview(42)
	if err != nil {
		t.Fatal(err)
	}
	return result.(map[string]any)["previewId"].(string)
}

func TestGitHubAppCredentials(t *testing.T) {
	f := newGitHubApp(t)
	if _, err := f.load(); err == nil {
		t.Fatal("loaded a missing App")
	}
	for _, bad := range []string{`{}`, `{"app_id":7,"app_slug":"x","private_key_pem":"bad"}`, `{"app_id":7,"app_slug":"../x","private_key_pem":"bad"}`} {
		if f.save(strings.NewReader(bad)) == nil {
			t.Fatal("accepted", bad)
		}
	}
	if err := f.save(strings.NewReader(f.credentials(`,"workflows_write":true,"repos":[{"name":"a/b"}]`))); err != nil {
		t.Fatal(err)
	}
	// Saving the same App from a form keeps what the form does not know.
	if err := f.save(strings.NewReader(f.credentials(""))); err != nil {
		t.Fatal(err)
	}
	app, err := f.load()
	if err != nil || app.WorkflowsWrite == nil || !*app.WorkflowsWrite || string(app.Repos) != `[{"name":"a/b"}]` {
		t.Fatalf("%+v %v", app, err)
	}
	if info, _ := os.Stat(f.path("github-app.json")); info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	now := time.Unix(1_800_000_000, 0)
	token, err := app.token(now)
	parts := strings.Split(token, ".")
	if err != nil || len(parts) != 3 {
		t.Fatal(token, err)
	}
	claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if string(claims) != `{"exp":1800000540,"iat":1799999940,"iss":"7"}` {
		t.Fatal(string(claims))
	}
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&f.key.PublicKey, crypto.SHA256, sum[:], signature) != nil {
		t.Fatal("invalid signature")
	}
}

func TestGitHubAppPreviewAndApply(t *testing.T) {
	f := newGitHubApp(t)
	f.save(strings.NewReader(f.credentials(`,"repos":[{"name":"initial"}]`)))
	original := `{"state_dir":"` + f.home + `/state","profiles":{"codex":{"timeout":"30m"}},"repos":[{"name":"edited"}],"future":12345678901234567890}`
	os.WriteFile(f.path("worker.json"), []byte(original), 0600)

	f.fail["repositories"] = errors.New("denied")
	if _, err := f.githubAppStore.preview(42); err == nil {
		t.Fatal("ignored a failed preview")
	}
	if left, _ := filepath.Glob(f.path("worker-preview-*")); len(left) != 0 {
		t.Fatal("left a failed preview", left)
	}
	delete(f.fail, "repositories")

	id := f.preview(t)
	if data, _ := os.ReadFile(f.path("worker.json")); string(data) != original {
		t.Fatal("preview changed the active settings")
	}
	f.fail["config-check"] = errors.New("rejected")
	if f.apply(id) == nil {
		t.Fatal("applied rejected settings")
	}
	delete(f.fail, "config-check")
	if err := f.apply(id); err != nil {
		t.Fatal(err)
	}
	config, err := readWorkerConfig(f.path("worker.json"))
	if err != nil || string(config["heads_path"]) != `"`+f.home+`/heads"` || string(config["repos"]) != `[{"name":"edited"}]` || string(config["future"]) != "12345678901234567890" ||
		!strings.Contains(string(config["profiles"]), "30m") {
		t.Fatalf("%s %v", config, err)
	}
	status, err := statusGitHubApp(f.home, f.path("worker.json"))
	if err != nil || status.(map[string]any)["installationId"] != int64(42) {
		t.Fatal(status, err)
	}
	if !slices.Contains(f.calls, "service restart worker --if-enabled") {
		t.Fatal(f.calls)
	}
	if f.apply(id) == nil {
		t.Fatal("applied a preview twice")
	}

	// A preview belongs to the credentials and the job directory it was made with.
	id = f.preview(t)
	f.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	f.save(strings.NewReader(f.credentials("")))
	if f.apply(id) == nil {
		t.Fatal("applied a preview of another key")
	}
	id = f.preview(t)
	os.WriteFile(f.path("worker.json"), []byte(`{"state_dir":"`+f.home+`/other"}`), 0600)
	if f.apply(id) == nil {
		t.Fatal("moved state_dir")
	}

	// A busy Worker keeps accepting jobs, and the error says that the settings are saved.
	os.WriteFile(f.path("worker.json"), []byte(original), 0600)
	id = f.preview(t)
	f.fail["service restart"] = context.DeadlineExceeded
	if err := f.apply(id); err == nil || !strings.Contains(err.Error(), "saved") || f.calls[len(f.calls)-1] != "service resume worker" {
		t.Fatal(err, f.calls)
	}
}

func TestGitHubAppStateDir(t *testing.T) {
	f := newGitHubApp(t)
	for state, ok := range map[string]bool{f.home + "/a/b": true, "relative": false, packageRoot + "/x": false, "/proc/x": false, "": false} {
		value, _ := json.Marshal(state)
		if _, err := checkStateDir(map[string]json.RawMessage{"state_dir": value}); (err == nil) != ok {
			t.Fatal(state, err)
		}
	}
}

func TestGitHubAppWebhookAndDisconnect(t *testing.T) {
	f := newGitHubApp(t)
	f.save(strings.NewReader(f.credentials("")))
	os.WriteFile(f.path("worker.json"), []byte(`{"state_dir":"`+f.home+`/state","profiles":{"codex":{}}}`), 0600)
	if _, err := f.webhook(7, 42); err == nil {
		t.Fatal("registered before an installation was applied")
	}
	if err := f.apply(f.preview(t)); err != nil {
		t.Fatal(err)
	}
	first, err := f.webhook(7, 42)
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.webhook(7, 42)
	secret := first.(map[string]any)["secret"].(string)
	if err != nil || len(secret) != 64 || second.(map[string]any)["secret"] != secret {
		t.Fatal("the secret changed", err)
	}
	if _, err := f.webhook(8, 42); err == nil {
		t.Fatal("accepted another App")
	}

	f.fail["service disable"] = context.DeadlineExceeded
	if f.disconnect() == nil || f.calls[len(f.calls)-1] != "service enable worker" {
		t.Fatal("did not restore Worker", f.calls)
	}
	if _, err := f.load(); err != nil {
		t.Fatal("removed credentials while Worker was busy")
	}
	delete(f.fail, "service disable")
	if err := f.disconnect(); err != nil {
		t.Fatal(err)
	}
	config, err := readWorkerConfig(f.path("worker.json"))
	if err != nil || config["github"] != nil || config["profiles"] == nil {
		t.Fatalf("%s %v", config, err)
	}
	if _, err := f.load(); err == nil {
		t.Fatal("credentials remain")
	}
}

func TestGitHubAppCommand(t *testing.T) {
	f := newGitHubApp(t)
	var out bytes.Buffer
	if err := githubAppCommand([]string{"save"}, strings.NewReader(f.credentials("")), &out); err != nil || out.String() != "{\"ok\":true}\n" {
		t.Fatal(err, out.String())
	}
	for _, args := range [][]string{{}, {"preview", "0"}, {"apply", "../x"}, {"discard", "x"}, {"webhook", "7"}, {"token", "x"}} {
		if err := githubAppCommand(args, strings.NewReader(""), &out); !errors.Is(err, errUsage) {
			t.Fatal(args, err)
		}
	}
}
