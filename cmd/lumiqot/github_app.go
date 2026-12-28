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
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const githubAppUsage = `  lumiqot github-app save < credentials.json
  lumiqot github-app token
  lumiqot github-app preview INSTALLATION
  lumiqot github-app {apply|discard} PREVIEW
  lumiqot github-app webhook APP INSTALLATION
  lumiqot github-app disconnect
`

var (
	githubAppSlug    = regexp.MustCompile(`^[A-Za-z0-9-]{1,100}$`)
	githubAppPreview = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

type githubApp struct {
	ID             int64           `json:"app_id"`
	Slug           string          `json:"app_slug"`
	PEM            string          `json:"private_key_pem"`
	WorkflowsWrite *bool           `json:"workflows_write,omitempty"`
	RepoDefaults   json.RawMessage `json:"repo_defaults,omitempty"`
	Repos          json.RawMessage `json:"repos,omitempty"`
}

// githubAppStore edits the GitHub App credentials and the Worker settings that select an installation.
// run executes this CLI; tests replace it.
type githubAppStore struct {
	home string
	run  func(ctx context.Context, args ...string) ([]byte, error)
}

func githubAppCommand(args []string, in io.Reader, out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	s := githubAppStore{home: home, run: runSelf}
	if err := os.MkdirAll(s.path(""), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(s.path(".github-app.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("another GitHub App operation is in progress")
	}
	var result any = map[string]any{"ok": true}
	switch {
	case len(args) == 1 && args[0] == "save":
		err = s.save(in)
	case len(args) == 1 && args[0] == "token":
		var app githubApp
		if app, err = s.load(); err == nil {
			var token string
			token, err = app.token(time.Now())
			result = map[string]any{"ok": true, "token": token}
		}
	case len(args) == 1 && args[0] == "disconnect":
		err = s.disconnect()
	case len(args) == 2 && args[0] == "preview":
		id, parseErr := strconv.ParseInt(args[1], 10, 64)
		if parseErr != nil || id <= 0 {
			return errUsage
		}
		result, err = s.preview(id)
	case len(args) == 2 && args[0] == "apply" && githubAppPreview.MatchString(args[1]):
		err = s.apply(args[1])
	case len(args) == 2 && args[0] == "discard" && githubAppPreview.MatchString(args[1]):
		s.discard(args[1])
	case len(args) == 3 && args[0] == "webhook":
		app, appErr := strconv.ParseInt(args[1], 10, 64)
		installation, idErr := strconv.ParseInt(args[2], 10, 64)
		if appErr != nil || idErr != nil {
			return errUsage
		}
		result, err = s.webhook(app, installation)
	default:
		return fmt.Errorf("%w: see lumiqot --help", errUsage)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

func runSelf(ctx context.Context, args ...string) ([]byte, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, self, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return nil, fmt.Errorf("%w: %s", err, detail[:min(len(detail), 2000)])
		}
		return nil, err
	}
	return stdout, nil
}

func (s githubAppStore) path(name string) string {
	return filepath.Join(s.home, ".config", "lumiqot", name)
}

func (s githubAppStore) write(name string, data []byte) error {
	file, err := os.CreateTemp(s.path(""), ".config-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), s.path(name))
}

func (a githubApp) key() (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(a.PEM))
	if block == nil {
		return nil, errors.New("invalid private key")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("invalid private key")
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("the GitHub App key must be an RSA key")
	}
	return key, nil
}

func (a githubApp) token(now time.Time) (string, error) {
	key, err := a.key()
	if err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	claims, err := json.Marshal(map[string]any{"iat": now.Unix() - 60, "exp": now.Unix() + 540, "iss": strconv.FormatInt(a.ID, 10)})
	if err != nil {
		return "", err
	}
	message := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode(claims)
	sum := sha256.Sum256([]byte(message))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return message + "." + encode(signature), nil
}

// keyName must match statusGitHubApp, which uses it to recognize the applied App.
func (a githubApp) keyName() string {
	return fmt.Sprintf("github-app-%d-%x.pem", a.ID, sha256.Sum256([]byte(a.PEM)))
}

func (a githubApp) fingerprint() string {
	return fmt.Sprintf("%d %s %s", a.ID, a.Slug, a.keyName())
}

func (s githubAppStore) load() (githubApp, error) {
	var app githubApp
	data, err := os.ReadFile(s.path("github-app.json"))
	if errors.Is(err, os.ErrNotExist) {
		return app, errors.New("configure the GitHub App first")
	}
	if err != nil {
		return app, err
	}
	if json.Unmarshal(data, &app) != nil {
		return app, errors.New("cannot read the saved GitHub App")
	}
	return app, nil
}

func (s githubAppStore) save(in io.Reader) error {
	data, err := io.ReadAll(io.LimitReader(in, 65537))
	if err != nil {
		return err
	}
	var app githubApp
	invalid := errors.New("check the GitHub App ID, slug and private key")
	if len(data) > 65536 || json.Unmarshal(data, &app) != nil || app.ID <= 0 || !githubAppSlug.MatchString(app.Slug) {
		return invalid
	}
	if _, err := app.key(); err != nil {
		return invalid
	}
	// A new key for the same App keeps the settings that this input does not mention.
	if previous, err := s.load(); err == nil && previous.ID == app.ID {
		if app.WorkflowsWrite == nil {
			app.WorkflowsWrite = previous.WorkflowsWrite
		}
		if app.RepoDefaults == nil {
			app.RepoDefaults = previous.RepoDefaults
		}
		if app.Repos == nil {
			app.Repos = previous.Repos
		}
	}
	if data, err = json.Marshal(app); err != nil {
		return err
	}
	return s.write("github-app.json", data)
}

func readWorkerConfig(path string) (map[string]json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var config map[string]json.RawMessage
	if json.Unmarshal(data, &config) != nil || config == nil {
		return nil, errors.New("invalid Worker settings")
	}
	return config, nil
}

// checkStateDir returns the Worker's state directory. It must be outside the replaceable package.
func checkStateDir(config map[string]json.RawMessage) (string, error) {
	var state string
	invalid := errors.New("state_dir must be a writable absolute path outside the Lumiqot distribution")
	if json.Unmarshal(config["state_dir"], &state) != nil || !filepath.IsAbs(state) || strings.ContainsFunc(state, unicode.IsControl) {
		return "", invalid
	}
	parent := filepath.Clean(state)
	for {
		if _, err := os.Stat(parent); err == nil {
			break
		}
		parent = filepath.Dir(parent)
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved == packageRoot || strings.HasPrefix(resolved+"/", packageRoot+"/") {
		return "", invalid
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() || syscall.Access(resolved, 3) != nil { // W_OK | X_OK
		return "", invalid
	}
	return state, nil
}

func (s githubAppStore) preview(installation int64) (any, error) {
	app, err := s.load()
	if err != nil {
		return nil, err
	}
	config, err := readWorkerConfig(s.path("worker.json"))
	if errors.Is(err, os.ErrNotExist) {
		config = map[string]json.RawMessage{}
	} else if err != nil {
		return nil, err
	}
	set := func(name string, value any) {
		if _, ok := config[name]; !ok {
			config[name], _ = json.Marshal(value)
		}
	}
	set("state_dir", filepath.Join(s.home, ".local/share/lumiqot/worker"))
	set("codex_binary", filepath.Join(s.home, ".local/bin/codex"))
	set("auth_file", filepath.Join(s.home, ".codex/auth.json"))
	set("poll_seconds", 300)
	set("repository_discovery", map[string]any{"enabled": true, "interval_seconds": 300})
	// Repository settings of the App are initial values. Later edits of the Worker settings win.
	if len(app.RepoDefaults) > 0 && app.RepoDefaults[0] == '{' {
		set("repo_defaults", app.RepoDefaults)
	}
	if len(app.Repos) > 0 && app.Repos[0] == '[' {
		set("repos", app.Repos)
	}
	state, err := checkStateDir(config)
	if err != nil {
		return nil, err
	}
	set("heads_path", defaultHeadsPath(s.home, state))
	config["github"], err = json.Marshal(map[string]any{
		"auth": "app", "app_id": app.ID, "app_slug": app.Slug, "installation_id": installation,
		"private_key_file": s.path(app.keyName()), "workflows_write": app.WorkflowsWrite != nil && *app.WorkflowsWrite,
	})
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	var random [16]byte
	rand.Read(random[:])
	id := hex.EncodeToString(random[:])
	if err := errors.Join(s.write(app.keyName(), []byte(app.PEM)), s.write(previewFile(id), data),
		s.write(previewReceipt(id), []byte(app.fingerprint()))); err != nil {
		s.discard(id)
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	report, err := s.run(ctx, "run-worker", "-config", s.path(previewFile(id)), "-mode", "repositories")
	if err == nil && !json.Valid(report) {
		err = errors.New("Worker returned an invalid repository report")
	}
	if err != nil {
		s.discard(id)
		return nil, err
	}
	return map[string]any{"ok": true, "previewId": id, "installationId": installation, "report": json.RawMessage(report)}, nil
}

func previewFile(id string) string    { return "worker-preview-" + id + ".json" }
func previewReceipt(id string) string { return "worker-preview-" + id + ".receipt" }

func (s githubAppStore) discard(id string) {
	os.Remove(s.path(previewFile(id)))
	os.Remove(s.path(previewReceipt(id)))
}

func (s githubAppStore) apply(id string) error {
	app, err := s.load()
	if err != nil {
		return err
	}
	receipt, err := os.ReadFile(s.path(previewReceipt(id)))
	if err != nil || string(receipt) != app.fingerprint() {
		return errors.New("preview the installation again")
	}
	file := s.path(previewFile(id))
	config, err := readWorkerConfig(file)
	if err != nil {
		return errors.New("preview the installation again")
	}
	state, err := checkStateDir(config)
	if err != nil {
		return err
	}
	// The Worker keeps its jobs there, so the setting must not have moved since the preview.
	current, err := readWorkerConfig(s.path("worker.json"))
	if err == nil {
		if saved, err := checkStateDir(current); err != nil || saved != state {
			return errors.New("the Worker state_dir changed; preview the installation again")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var auth string
	if json.Unmarshal(config["auth_file"], &auth) != nil {
		return errors.New("invalid Worker auth_file")
	}
	if info, err := os.Stat(auth); err != nil || info.Size() == 0 {
		return errors.New("sign in to Codex first")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if _, err := s.run(ctx, "run-worker", "-config", file, "-mode", "config-check"); err != nil {
		return fmt.Errorf("Worker rejected the settings: %w", err)
	}
	if err := os.Rename(file, s.path("worker.json")); err != nil {
		return err
	}
	s.discard(id)
	if _, err := s.run(context.Background(), "service", "restart", "worker", "--if-enabled"); err != nil {
		// A drain that timed out leaves Worker refusing new jobs.
		_, _ = s.run(context.Background(), "service", "resume", "worker")
		return errors.New("the settings are saved, but Worker did not restart; restart it when its jobs have finished")
	}
	return nil
}

func (s githubAppStore) disconnect() error {
	app, err := s.load()
	if err != nil {
		return err
	}
	if _, err := s.run(context.Background(), "service", "disable", "worker", "--timeout", "900"); err != nil {
		_, _ = s.run(context.Background(), "service", "enable", "worker")
		return errors.New("Worker still has active jobs; disconnect the App when they have finished")
	}
	config, err := readWorkerConfig(s.path("worker.json"))
	if err == nil {
		var github struct {
			AppID json.RawMessage `json:"app_id"`
		}
		_ = json.Unmarshal(config["github"], &github)
		if strings.Trim(string(github.AppID), `"`) == strconv.FormatInt(app.ID, 10) {
			// Keep Profiles and other settings; only this App's access goes away.
			delete(config, "github")
			data, err := json.Marshal(config)
			if err != nil {
				return err
			}
			if err := s.write("worker.json", data); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Remove(s.path("github-app.json"))
}

func (s githubAppStore) webhook(appID, installation int64) (any, error) {
	app, err := s.load()
	if err != nil {
		return nil, err
	}
	status, err := statusGitHubApp(s.home, s.path("worker.json"))
	if err != nil {
		return nil, err
	}
	applied, _ := status.(map[string]any)["installationId"].(int64)
	if app.ID != appID || applied != installation || installation <= 0 {
		return nil, errors.New("the Worker's GitHub App installation changed; refresh and try again")
	}
	file := s.path(fmt.Sprintf("github-webhook-%d.secret", app.ID))
	if _, err := os.Lstat(file); errors.Is(err, os.ErrNotExist) {
		var random [32]byte
		rand.Read(random[:])
		if err := s.write(filepath.Base(file), fmt.Appendf(nil, "%X", random)); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	secret, err := readWorkerWebhookFile(file, 4096)
	value := strings.TrimSpace(string(secret))
	if err != nil || len(value) != 64 || strings.Trim(value, "0123456789ABCDEF") != "" {
		return nil, errors.New("the managed webhook secret file is invalid")
	}
	if err := saveWorkerWebhook(file, installation); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "state": "saved", "secret": value}, nil
}
