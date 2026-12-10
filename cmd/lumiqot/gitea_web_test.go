package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestEditINI(t *testing.T) {
	const document = `APP_NAME = Lumiqo
[server]
PROTOCOL = http
ROOT_URL = http://127.0.0.1:3031/
root_url = duplicate
; comment = kept

[service]
DISABLE_REGISTRATION = true
`
	set := []iniSetting{
		{"server", "ROOT_URL", "https://gitea.example.test/"},
		{"server", "PUBLIC_URL_DETECTION", "auto"},
		{"oauth2_client", "ACCOUNT_LINKING", "auto"},
	}
	got := editINI(document, set, []iniSetting{{"service", "DISABLE_REGISTRATION", ""}})
	want := `APP_NAME = Lumiqo
[server]
PROTOCOL = http
ROOT_URL = https://gitea.example.test/
; comment = kept
PUBLIC_URL_DETECTION = auto

[oauth2_client]
ACCOUNT_LINKING = auto
`
	if got != want {
		t.Fatalf("unexpected document:\n%s", got)
	}
	if again := editINI(got, set, nil); again != got {
		t.Fatalf("editing must be idempotent:\n%s", again)
	}
	restored := editINI(got, []iniSetting{{"server", "ROOT_URL", "http://127.0.0.1:3031/"}},
		[]iniSetting{{"server", "PUBLIC_URL_DETECTION", ""}, {"oauth2_client", "ACCOUNT_LINKING", ""}})
	if strings.Contains(restored, "PUBLIC_URL_DETECTION") || strings.Contains(restored, "ACCOUNT_LINKING") ||
		!strings.Contains(restored, "ROOT_URL = http://127.0.0.1:3031/\n") {
		t.Fatalf("unexpected restored document:\n%s", restored)
	}
}

func TestEditINIFileKeepsMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.ini")
	if err := os.WriteFile(path, []byte("[server]\nROOT_URL = old\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := editINIFile(path, []iniSetting{{"server", "ROOT_URL", "new"}}, nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	data, _ := os.ReadFile(path)
	if err != nil || info.Mode().Perm() != 0600 || string(data) != "[server]\nROOT_URL = new\n" {
		t.Fatalf("unexpected file %q mode %v: %v", data, info.Mode(), err)
	}
}

type fakeGiteaWeb struct {
	t        *testing.T
	calls    []string
	ini      string
	clients  []gatewayOIDCClient
	enabled  bool
	issuer   string
	domains  []string
	origins  []string
	sources  string
	stdin    []string
	failOn   string
	services []string
}

func (f *fakeGiteaWeb) web() *giteaWeb {
	return &giteaWeb{
		status: func(context.Context) (managedGiteaStatus, error) {
			return managedGiteaStatus{URL: "http://127.0.0.1:3031", Phase: "ready", Container: "lumiqo-gitea-abc", DataDir: filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(f.ini))))}, nil
		},
		gateway:        f.gateway,
		docker:         f.docker,
		stopServices:   func(context.Context) error { f.services = append(f.services, "stop"); return nil },
		startGateway:   func(context.Context) error { f.services = append(f.services, "gateway"); return nil },
		startWorker:    func(context.Context) error { f.services = append(f.services, "worker"); return nil },
		healthy:        func(context.Context, string) error { return nil },
		requireGateway: func() error { return nil },
	}
}

func (f *fakeGiteaWeb) gateway(_ context.Context, args ...string) (gatewayResult, error) {
	call := strings.Join(args, " ")
	f.calls = append(f.calls, "gateway "+call)
	if f.failOn != "" && strings.HasPrefix(call, f.failOn) {
		return gatewayResult{}, errors.New("injected failure")
	}
	var result gatewayResult
	raw := `{"ok":true}`
	switch {
	case call == "config show":
		domains := []map[string]string{}
		for _, d := range f.domains {
			domains = append(domains, map[string]string{"host": d, "upstream": "http://127.0.0.1:3031"})
		}
		b, _ := json.Marshal(map[string]any{"ok": true, "config": map[string]any{
			"route_host": "gateway.example.test", "domains": domains,
			"trusted_reverse_proxy": map[string]any{"origins": f.origins},
		}})
		raw = string(b)
	case call == "oidc client list":
		b, _ := json.Marshal(map[string]any{"ok": true, "oidc": map[string]any{"enabled": f.enabled, "issuer": f.issuer, "clients": f.clients}})
		raw = string(b)
	case strings.HasPrefix(call, "oidc enable --issuer "):
		f.enabled, f.issuer = true, args[3]
	case strings.HasPrefix(call, "oidc client add"), strings.HasPrefix(call, "oidc client rotate-secret"):
		if strings.HasPrefix(call, "oidc client add") {
			f.clients = append(f.clients, gatewayOIDCClient{ID: "gitea", RedirectURI: args[6], GiteaCompatibility: true})
		}
		raw = `{"ok":true,"oidc":{"enabled":true,"client_secret":"generated-secret"}}`
	case strings.HasPrefix(call, "oidc client remove"):
		f.clients = nil
	case strings.HasPrefix(call, "domain add"):
		f.domains = append(f.domains, args[3])
	case strings.HasPrefix(call, "domain remove"):
		f.domains = nil
	case strings.HasPrefix(call, "proxy-origin add"):
		if !slices.Contains(f.origins, args[3]) {
			f.origins = append(f.origins, args[3])
		}
	case strings.HasPrefix(call, "proxy-origin remove"):
		f.origins = slices.DeleteFunc(f.origins, func(o string) bool { return o == args[3] })
	case strings.HasPrefix(call, "session issue"):
		raw = `{"ok":true,"session":{"url":"https://gitea.example.test/.lumiqot/login#token=t"}}`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		f.t.Fatal(err)
	}
	return result, nil
}

func (f *fakeGiteaWeb) docker(_ context.Context, stdin string, args ...string) (string, error) {
	call := strings.Join(args, " ")
	f.calls = append(f.calls, "docker "+call)
	if stdin != "" {
		f.stdin = append(f.stdin, stdin)
	}
	switch {
	case strings.HasSuffix(call, "admin auth list"):
		return "ID\tName\tType\tEnabled\n" + f.sources, nil
	case strings.Contains(call, "add-oauth"):
		f.sources = "4\tlumiqot\tOAuth2\ttrue\n"
	case strings.Contains(call, "admin auth delete"):
		f.sources = ""
	}
	return "", nil
}

func newFakeGiteaWeb(t *testing.T) *fakeGiteaWeb {
	conf := filepath.Join(t.TempDir(), "data", "gitea", "conf")
	if err := os.MkdirAll(conf, 0700); err != nil {
		t.Fatal(err)
	}
	ini := filepath.Join(conf, "app.ini")
	if err := os.WriteFile(ini, []byte("[server]\nROOT_URL = http://127.0.0.1:3031/\n[service]\nDISABLE_REGISTRATION = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return &fakeGiteaWeb{t: t, ini: ini, origins: []string{"https://gateway.example.test"}}
}

func TestGiteaWebEnableDisable(t *testing.T) {
	f := newFakeGiteaWeb(t)
	w := f.web()
	var out bytes.Buffer
	if err := w.enable(context.Background(), "gitea.example.test", &out); err != nil {
		t.Fatal(err)
	}
	if f.issuer != "https://gateway.example.test/oidc" || !slices.Contains(f.origins, "https://gitea.example.test") ||
		!slices.Equal(f.domains, []string{"gitea.example.test"}) || len(f.clients) != 1 ||
		f.clients[0].RedirectURI != "https://gitea.example.test/user/oauth2/lumiqot/callback" {
		t.Fatalf("unexpected Gateway state: %+v", f)
	}
	if !slices.Equal(f.services, []string{"stop", "gateway", "worker"}) {
		t.Fatalf("unexpected service order %v", f.services)
	}
	data, _ := os.ReadFile(f.ini)
	for _, want := range []string{"ROOT_URL = https://gitea.example.test/", "PUBLIC_URL_DETECTION = auto",
		"[oauth2_client]", "ENABLE_AUTO_REGISTRATION = true", "ACCOUNT_LINKING = auto", "USERNAME = userid", "DISABLE_REGISTRATION = true"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("app.ini lacks %q:\n%s", want, data)
		}
	}
	if !slices.Equal(f.stdin, []string{"generated-secret\n"}) {
		t.Fatal("client secret must reach Gitea only through stdin")
	}
	for _, call := range f.calls {
		if strings.Contains(call, "generated-secret") {
			t.Fatalf("secret leaked into arguments: %s", call)
		}
	}
	addOAuth := slices.IndexFunc(f.calls, func(c string) bool { return strings.Contains(c, "add-oauth") })
	restart := slices.Index(f.calls, "docker restart lumiqo-gitea-abc")
	if addOAuth < 0 || restart < addOAuth ||
		!strings.Contains(f.calls[addOAuth], "--auto-discover-url https://gateway.example.test/oidc/.well-known/openid-configuration") ||
		!strings.Contains(f.calls[addOAuth], "--scopes email") {
		t.Fatalf("unexpected Gitea calls %v", f.calls)
	}
	if !strings.Contains(out.String(), `"url":"https://gitea.example.test/"`) {
		t.Fatalf("unexpected output %s", out.String())
	}

	// A repeated enable rotates the secret and updates the existing source.
	f.calls, f.stdin, f.services = nil, nil, nil
	if err := w.enable(context.Background(), "gitea.example.test", &out); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls, "gateway oidc client rotate-secret --id gitea") ||
		!slices.ContainsFunc(f.calls, func(c string) bool { return strings.Contains(c, "update-oauth --id 4") }) ||
		slices.ContainsFunc(f.calls, func(c string) bool {
			return strings.HasPrefix(c, "gateway domain add") || strings.HasPrefix(c, "gateway oidc enable")
		}) {
		t.Fatalf("unexpected repeated enable calls %v", f.calls)
	}

	out.Reset()
	if err := w.login(context.Background(), &out); err != nil || !strings.Contains(out.String(), "#token=") {
		t.Fatalf("login failed: %v %s", err, out.String())
	}
	if !slices.Contains(f.calls, "gateway session issue --host gitea.example.test --path /user/login") {
		t.Fatal("login must issue a session for the Gitea login page")
	}

	f.services = nil
	if err := w.disable(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	if len(f.clients) != 0 || len(f.domains) != 0 || slices.Contains(f.origins, "https://gitea.example.test") || f.sources != "" {
		t.Fatalf("disable left configuration: %+v", f)
	}
	data, _ = os.ReadFile(f.ini)
	if string(data) != "[server]\nROOT_URL = http://127.0.0.1:3031/\n[service]\nDISABLE_REGISTRATION = true\n" {
		t.Fatalf("disable did not restore app.ini:\n%s", data)
	}
	if !slices.Equal(f.services, []string{"stop", "gateway", "worker"}) {
		t.Fatalf("unexpected service order %v", f.services)
	}
	if err := w.login(context.Background(), &out); err == nil {
		t.Fatal("login must fail after disable")
	}
}

func TestGiteaWebEnableRecovers(t *testing.T) {
	f := newFakeGiteaWeb(t)
	f.failOn = "oidc client add"
	if err := f.web().enable(context.Background(), "gitea.example.test", &bytes.Buffer{}); err == nil {
		t.Fatal("expected failure")
	}
	if !slices.Equal(f.services, []string{"stop", "gateway", "worker"}) {
		t.Fatalf("services must be restarted after failure: %v", f.services)
	}
	data, _ := os.ReadFile(f.ini)
	if strings.Contains(string(data), "gitea.example.test") {
		t.Fatal("Gitea must not change when Gateway setup fails")
	}
}

func TestGiteaWebEnableRejects(t *testing.T) {
	for name, setup := range map[string]func(*fakeGiteaWeb){
		"explicitly disabled OIDC": func(f *fakeGiteaWeb) { f.issuer = "https://gateway.example.test/oidc" },
		"route host":               func(f *fakeGiteaWeb) {},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeGiteaWeb(t)
			setup(f)
			host := "gitea.example.test"
			if name == "route host" {
				host = "gateway.example.test"
			}
			if err := f.web().enable(context.Background(), host, &bytes.Buffer{}); err == nil {
				t.Fatal("expected rejection")
			}
			if len(f.services) != 0 {
				t.Fatal("services must not stop when validation fails")
			}
		})
	}
}

// TestGiteaWebManagedImage runs the Gitea side against a disposable container
// built from the managed image. Set LUMIQOT_TEST_GITEA_IMAGE to an image ID and
// LUMIQOT_TEST_GITEA_ISSUER to an issuer whose Discovery the container can
// reach: Gitea fetches it when the OAuth2 source is saved.
func TestGiteaWebManagedImage(t *testing.T) {
	image := os.Getenv("LUMIQOT_TEST_GITEA_IMAGE")
	if image == "" {
		t.Skip("set LUMIQOT_TEST_GITEA_IMAGE to run against the managed Gitea image")
	}
	ctx := context.Background()
	w := newGiteaWeb()
	dataDir := t.TempDir()
	conf := filepath.Join(dataDir, "data", "gitea", "conf")
	if err := os.MkdirAll(conf, 0700); err != nil {
		t.Fatal(err)
	}
	ini := filepath.Join(conf, "app.ini")
	const port = "39031"
	base := "http://127.0.0.1:" + port
	document := "APP_NAME = test\nRUN_MODE = prod\nRUN_USER = git\n[database]\nDB_TYPE = sqlite3\nPATH = /data/gitea/gitea.db\n" +
		"[server]\nPROTOCOL = http\nHTTP_ADDR = 0.0.0.0\nHTTP_PORT = 3000\nROOT_URL = " + base + "/\nDOMAIN = 127.0.0.1\nDISABLE_SSH = true\n" +
		"[security]\nINSTALL_LOCK = true\nSECRET_KEY = 0123456789abcdef0123456789abcdef\n" +
		"INTERNAL_TOKEN = eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJuYmYiOjE3MDAwMDAwMDB9.ZmFrZXNpZ25hdHVyZWZha2VzaWduYXR1cmVmYWtl\n" +
		"[service]\nDISABLE_REGISTRATION = true\nREQUIRE_SIGNIN_VIEW = true\n[log]\nMODE = console\nLEVEL = Warn\n"
	if err := os.WriteFile(ini, []byte(document), 0600); err != nil {
		t.Fatal(err)
	}
	name := "lumiqot-gitea-web-test-" + filepath.Base(dataDir)
	if _, err := w.docker(ctx, "", "create", "--name", name, "--publish", "127.0.0.1:"+port+":3000",
		"--mount", "type=bind,src="+filepath.Join(dataDir, "data")+",dst=/data",
		"--env", "USER_UID="+strconv.Itoa(os.Getuid()), "--env", "USER_GID="+strconv.Itoa(os.Getgid()), image); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		owner := strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
		w.docker(context.Background(), "", "exec", "--user", "root", name, "chown", "-R", owner, "/data")
		w.docker(context.Background(), "", "rm", "--force", name)
	})
	if _, err := w.docker(ctx, "", "start", name); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := waitGiteaHealthy(wait, base); err != nil {
		t.Fatal(err)
	}
	if _, err := w.docker(ctx, "", "exec", "--user", "git", name, "gitea", "--config", giteaAppINI, "admin", "user", "create",
		"--username", "lumiqo", "--email", "lumiqo@localhost.invalid", "--random-password", "--admin", "--must-change-password=false"); err != nil {
		t.Fatal(err)
	}
	gitea := managedGiteaStatus{URL: base, Phase: "ready", Container: name, DataDir: dataDir}
	_, iniPath, err := checkManagedGitea(gitea)
	if err != nil {
		t.Fatal(err)
	}
	issuer := os.Getenv("LUMIQOT_TEST_GITEA_ISSUER")
	if issuer == "" {
		t.Skip("set LUMIQOT_TEST_GITEA_ISSUER to a reachable OIDC issuer")
	}
	for range 2 {
		if err := w.configureGitea(wait, gitea, iniPath, "https://gitea.example.test", issuer, "test-secret"); err != nil {
			t.Fatal(err)
		}
	}
	configured, _ := os.ReadFile(iniPath)
	for _, want := range []string{"https://gitea.example.test/", "ACCOUNT_LINKING", "auto", "USERNAME", "userid", "PUBLIC_URL_DETECTION"} {
		if !strings.Contains(string(configured), want) {
			t.Fatalf("Gitea dropped %q after restart:\n%s", want, configured)
		}
	}
	id, err := w.authSourceID(ctx, name)
	if err != nil || id == "" {
		t.Fatalf("OAuth2 source missing: %q %v", id, err)
	}
	if err := w.unconfigureGitea(wait, gitea, iniPath); err != nil {
		t.Fatal(err)
	}
	if id, err := w.authSourceID(ctx, name); err != nil || id != "" {
		t.Fatalf("OAuth2 source remained: %q %v", id, err)
	}
	// Gitea rewrites app.ini on start, so compare only the managed keys.
	restored, _ := os.ReadFile(iniPath)
	text := string(restored)
	if !strings.Contains(text, "ROOT_URL") || !strings.Contains(text, base+"/") || strings.Contains(text, "gitea.example.test") ||
		strings.Contains(text, "PUBLIC_URL_DETECTION") || strings.Contains(text, "oauth2_client") || !strings.Contains(text, "DISABLE_REGISTRATION") {
		t.Fatalf("app.ini was not restored:\n%s", restored)
	}
}
