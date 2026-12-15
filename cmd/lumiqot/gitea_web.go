package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const giteaWebUsage = `  lumiqot gitea web enable --host HOST [--timeout SECONDS]
  lumiqot gitea web disable [--timeout SECONDS]
  lumiqot gitea web login
`

// Gitea browser access uses one Gateway session domain, one Gateway OIDC
// client and one Gitea OAuth2 source, all with fixed names.
const (
	giteaOIDCClient = "gitea"
	giteaAuthSource = "lumiqot"
	giteaAppINI     = "/data/gitea/conf/app.ini"
)

var (
	giteaHostPattern      = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	giteaContainerPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
)

// giteaWebOAuthSettings are the [oauth2_client] values that let the single
// Gateway identity sign in as the existing lumiqo account. Gateway always
// returns sub "lumiqo" and that account's fixed email.
var giteaWebOAuthSettings = []iniSetting{
	{"oauth2_client", "ENABLE_AUTO_REGISTRATION", "true"},
	{"oauth2_client", "ACCOUNT_LINKING", "auto"},
	{"oauth2_client", "USERNAME", "userid"},
	{"oauth2_client", "UPDATE_AVATAR", "false"},
}

type managedGiteaStatus struct {
	InstanceID string `json:"instance_id"`
	URL        string `json:"url"`
	Phase      string `json:"phase"`
	Container  string `json:"container"`
	DataDir    string `json:"data_dir"`
}

type gatewayOIDCClient struct {
	ID                 string `json:"id"`
	RedirectURI        string `json:"redirect_uri"`
	GiteaCompatibility bool   `json:"gitea_compatibility"`
}

type gatewayResult struct {
	OK     bool   `json:"ok"`
	State  string `json:"state"`
	Error  string `json:"error"`
	Config *struct {
		RouteHost           string `json:"route_host"`
		TrustedReverseProxy *struct {
			Origins []string `json:"origins"`
		} `json:"trusted_reverse_proxy"`
		Domains []struct {
			Host     string `json:"host"`
			Upstream string `json:"upstream"`
		} `json:"domains"`
	} `json:"config"`
	OIDC *struct {
		Enabled bool                `json:"enabled"`
		Issuer  string              `json:"issuer"`
		Clients []gatewayOIDCClient `json:"clients"`
		Secret  string              `json:"client_secret"`
	} `json:"oidc"`
	Session *struct {
		URL string `json:"url"`
	} `json:"session"`
}

// giteaWeb holds the side effects so tests can replace them.
type giteaWeb struct {
	status         func(context.Context) (managedGiteaStatus, error)
	gateway        func(context.Context, ...string) (gatewayResult, error)
	docker         func(context.Context, string, ...string) (string, error)
	stopServices   func(context.Context) error
	startGateway   func(context.Context) error
	startWorker    func(context.Context) error
	healthy        func(context.Context, string) error
	requireGateway func() error
}

func giteaCommand(args []string) error {
	if len(args) < 2 || args[0] != "web" {
		return fmt.Errorf("%w: see lumiqot --help", errUsage)
	}
	action := args[1]
	flags := flag.NewFlagSet("gitea web "+action, flag.ContinueOnError)
	host := ""
	if action == "enable" {
		flags.StringVar(&host, "host", "", "dedicated HTTPS hostname for Gitea")
	}
	timeout := 0
	if action == "enable" || action == "disable" {
		flags.IntVar(&timeout, "timeout", 1200, "operation deadline in seconds (after acquiring the update lock)")
	}
	if err := flags.Parse(args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if flags.NArg() != 0 {
		return errUsage
	}
	w := newGiteaWeb()
	switch action {
	case "enable":
		host = strings.ToLower(host)
		if !giteaHostPattern.MatchString(host) || len(host) > 253 || timeout < 1 || timeout > 86400 {
			return fmt.Errorf("%w: supply a DNS hostname with --host", errUsage)
		}
		return mutate(append([]string{"gitea"}, args...), timeout, func(ctx context.Context) error {
			return w.enable(ctx, host, os.Stdout)
		})
	case "disable":
		if timeout < 1 || timeout > 86400 {
			return errUsage
		}
		return mutate(append([]string{"gitea"}, args...), timeout, func(ctx context.Context) error {
			return w.disable(ctx, os.Stdout)
		})
	case "login":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return w.login(ctx, os.Stdout)
	}
	return fmt.Errorf("%w: unknown gitea web action %q", errUsage, action)
}

func newGiteaWeb() *giteaWeb {
	return &giteaWeb{
		status: workerGiteaStatus,
		gateway: func(ctx context.Context, args ...string) (gatewayResult, error) {
			cmd, err := newGatewayCommand(ctx, args...)
			if err != nil {
				return gatewayResult{}, err
			}
			return runGatewayJSON(cmd, args)
		},
		docker: func(ctx context.Context, stdin string, args ...string) (string, error) {
			cmd := exec.CommandContext(ctx, "docker", args...)
			cmd.Stdin = strings.NewReader(stdin)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				return "", fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
			}
			return string(out), nil
		},
		stopServices: func(ctx context.Context) error {
			if err := stopWorker(ctx); err != nil {
				return fmt.Errorf("stop worker: %w", err)
			}
			if err := stopUnit(ctx, gatewayUnit); err != nil {
				return fmt.Errorf("stop gateway: %w", err)
			}
			return nil
		},
		startGateway: func(ctx context.Context) error { return startGateway(ctx, true) },
		startWorker: func(ctx context.Context) error {
			for _, s := range services {
				if s.name == "worker" {
					return s.converge(ctx)
				}
			}
			return errors.New("worker service is not registered")
		},
		healthy:        waitGiteaHealthy,
		requireGateway: requireGatewayService,
	}
}

func runGatewayJSON(cmd *exec.Cmd, args []string) (gatewayResult, error) {
	out, err := cmd.Output()
	var result gatewayResult
	decodeErr := json.Unmarshal(out, &result)
	label := strings.Join(args[:min(len(args), 3)], " ")
	if result.Error != "" {
		return result, fmt.Errorf("gateway %s: %s", label, result.Error)
	}
	if err != nil {
		return result, fmt.Errorf("gateway %s: %w", label, err)
	}
	if decodeErr != nil || !result.OK {
		return result, fmt.Errorf("gateway %s did not succeed", label)
	}
	return result, nil
}

func workerGiteaStatus(ctx context.Context) (managedGiteaStatus, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return managedGiteaStatus{}, err
	}
	worker, err := installedCLIPath("..", "libexec", "lumiqot", "lumiqo-worker")
	if err != nil {
		return managedGiteaStatus{}, err
	}
	config := filepath.Join(home, ".config", "lumiqot", "worker.json")
	out, err := exec.CommandContext(ctx, worker, "-config", config, "-mode", "gitea-status", "-gitea-connection-only").Output()
	if err != nil {
		return managedGiteaStatus{}, errors.New("Managed Gitea is unavailable; check Worker gitea-status or run gitea-setup")
	}
	var status managedGiteaStatus
	if err := json.Unmarshal(out, &status); err != nil {
		return managedGiteaStatus{}, errors.New("invalid Worker gitea-status response")
	}
	return status, nil
}

// checkManagedGitea validates the Worker layout this command depends on.
func checkManagedGitea(s managedGiteaStatus) (port string, ini string, err error) {
	u, parseErr := url.Parse(s.URL)
	if parseErr != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", "", errors.New("Managed Gitea must listen on a loopback HTTP URL")
	}
	if s.Phase != "ready" || !giteaContainerPattern.MatchString(s.Container) || !filepath.IsAbs(s.DataDir) {
		return "", "", errors.New("Managed Gitea is not ready or its status is incomplete")
	}
	ini = filepath.Join(s.DataDir, "data", "gitea", "conf", "app.ini")
	info, statErr := os.Lstat(ini)
	if statErr != nil || !info.Mode().IsRegular() {
		return "", "", errors.New("Managed Gitea app.ini was not found at the expected Worker location")
	}
	return u.Port(), ini, nil
}

func giteaCallback(host string) string {
	return "https://" + host + "/user/oauth2/" + giteaAuthSource + "/callback"
}

func (w *giteaWeb) enable(ctx context.Context, host string, out io.Writer) error {
	gitea, err := w.status(ctx)
	if err != nil {
		return err
	}
	port, ini, err := checkManagedGitea(gitea)
	if err != nil {
		return err
	}
	if err := w.requireGateway(); err != nil {
		return err
	}
	upstream := "http://127.0.0.1:" + port
	origin := "https://" + host
	shown, err := w.gateway(ctx, "config", "show")
	if err != nil {
		return err
	}
	cfg := shown.Config
	if cfg == nil || cfg.TrustedReverseProxy == nil || cfg.RouteHost == "" {
		return errors.New("Gitea web access requires Gateway trusted reverse proxy mode with route_host")
	}
	if strings.EqualFold(cfg.RouteHost, host) {
		return errors.New("Gitea needs a dedicated hostname that differs from the Gateway route_host")
	}
	domainExists := false
	for _, d := range cfg.Domains {
		if strings.EqualFold(d.Host, host) {
			if d.Upstream != upstream {
				return fmt.Errorf("Gateway domain %s already forwards to another upstream", host)
			}
			domainExists = true
		}
	}
	listed, err := w.gateway(ctx, "oidc", "client", "list")
	if err != nil {
		return err
	}
	if listed.OIDC == nil {
		return errors.New("Gateway did not report OIDC settings")
	}
	issuer := listed.OIDC.Issuer
	if !listed.OIDC.Enabled {
		if issuer != "" {
			return errors.New("Gateway OIDC was disabled explicitly; enable it with lumiqot gateway oidc enable first")
		}
		issuer = "https://" + strings.ToLower(cfg.RouteHost) + "/oidc"
	}
	var existing *gatewayOIDCClient
	for i, c := range listed.OIDC.Clients {
		if c.ID == giteaOIDCClient {
			existing = &listed.OIDC.Clients[i]
		}
	}

	if err := w.stopServices(ctx); err != nil {
		return w.recover(err)
	}
	gatewayStarted := false
	secret, err := w.configureGateway(ctx, host, upstream, origin, issuer, !listed.OIDC.Enabled, domainExists, existing)
	if err == nil {
		err = w.startGateway(ctx)
		gatewayStarted = err == nil
	}
	if err == nil {
		err = w.configureGitea(ctx, gitea, ini, origin, issuer, secret)
	}
	if err != nil {
		if !gatewayStarted {
			err = errors.Join(err, w.startGateway(context.Background()))
		}
		return w.recover(err)
	}
	if err := w.startWorker(ctx); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]any{
		"ok": true, "url": origin + "/", "issuer": issuer,
		"next": "lumiqot gitea web login",
	})
}

// recover restarts the Worker after a failure. Gateway is restarted by the caller.
func (w *giteaWeb) recover(err error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return errors.Join(err, w.startWorker(ctx))
}

func (w *giteaWeb) configureGateway(ctx context.Context, host, upstream, origin, issuer string, enableOIDC, domainExists bool, existing *gatewayOIDCClient) (string, error) {
	if _, err := w.gateway(ctx, "proxy-origin", "add", "--origin", origin); err != nil {
		return "", err
	}
	if !domainExists {
		if _, err := w.gateway(ctx, "domain", "add", "--host", host, "--upstream", upstream); err != nil {
			return "", err
		}
	}
	if enableOIDC {
		if _, err := w.gateway(ctx, "oidc", "enable", "--issuer", issuer); err != nil {
			return "", err
		}
	}
	callback := giteaCallback(host)
	var result gatewayResult
	var err error
	if existing != nil && existing.RedirectURI == callback && existing.GiteaCompatibility {
		result, err = w.gateway(ctx, "oidc", "client", "rotate-secret", "--id", giteaOIDCClient)
	} else {
		if existing != nil {
			if _, err := w.gateway(ctx, "oidc", "client", "remove", "--id", giteaOIDCClient); err != nil {
				return "", err
			}
		}
		result, err = w.gateway(ctx, "oidc", "client", "add", "--id", giteaOIDCClient,
			"--redirect-uri", callback, "--gitea-compatibility", "--preapproved")
	}
	if err != nil {
		return "", err
	}
	if result.OIDC == nil || result.OIDC.Secret == "" {
		return "", errors.New("Gateway did not return the Gitea client secret")
	}
	return result.OIDC.Secret, nil
}

func (w *giteaWeb) configureGitea(ctx context.Context, gitea managedGiteaStatus, ini, origin, issuer, secret string) error {
	settings := append([]iniSetting{
		{"server", "ROOT_URL", origin + "/"},
		{"server", "PUBLIC_URL_DETECTION", "auto"},
	}, giteaWebOAuthSettings...)
	if err := editINIFile(ini, settings, nil); err != nil {
		return err
	}
	id, err := w.authSourceID(ctx, gitea.Container)
	if err != nil {
		return err
	}
	args := []string{"add-oauth"}
	if id != "" {
		args = []string{"update-oauth", "--id", id}
	}
	args = append(args, "--name", giteaAuthSource, "--provider", "openidConnect", "--key", giteaOIDCClient,
		"--auto-discover-url", issuer+"/.well-known/openid-configuration",
		"--scopes", "openid", "--scopes", "profile", "--scopes", "email")
	// The secret stays out of the docker command line.
	script := `IFS= read -r secret; exec gitea --config ` + giteaAppINI + ` admin auth "$@" --secret "$secret"`
	if _, err := w.docker(ctx, secret+"\n", append([]string{"exec", "--interactive", "--user", "git", gitea.Container, "sh", "-c", script, "sh"}, args...)...); err != nil {
		return err
	}
	return w.restartGitea(ctx, gitea)
}

func (w *giteaWeb) restartGitea(ctx context.Context, gitea managedGiteaStatus) error {
	if _, err := w.docker(ctx, "", "restart", gitea.Container); err != nil {
		return err
	}
	return w.healthy(ctx, gitea.URL)
}

func (w *giteaWeb) authSourceID(ctx context.Context, container string) (string, error) {
	out, err := w.docker(ctx, "", "exec", "--user", "git", container, "gitea", "--config", giteaAppINI, "admin", "auth", "list")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) >= 3 && strings.TrimSpace(fields[1]) == giteaAuthSource {
			id := strings.TrimSpace(fields[0])
			if _, err := strconv.ParseUint(id, 10, 63); err != nil {
				return "", errors.New("cannot read Gitea authentication sources")
			}
			if strings.TrimSpace(fields[2]) != "OAuth2" {
				return "", fmt.Errorf("Gitea authentication source %q is not OAuth2", giteaAuthSource)
			}
			return id, nil
		}
	}
	return "", nil
}

func (w *giteaWeb) disable(ctx context.Context, out io.Writer) error {
	gitea, err := w.status(ctx)
	if err != nil {
		return err
	}
	_, ini, err := checkManagedGitea(gitea)
	if err != nil {
		return err
	}
	listed, err := w.gateway(ctx, "oidc", "client", "list")
	if err != nil {
		return err
	}
	host := ""
	if listed.OIDC != nil {
		for _, c := range listed.OIDC.Clients {
			if c.ID == giteaOIDCClient {
				if u, err := url.Parse(c.RedirectURI); err == nil {
					host = u.Hostname()
				}
			}
		}
	}
	if err := w.stopServices(ctx); err != nil {
		return w.recover(err)
	}
	err = w.unconfigureGateway(ctx, host, gitea.URL)
	err = errors.Join(err, w.startGateway(ctx))
	if err == nil {
		err = w.unconfigureGitea(ctx, gitea, ini)
	}
	if err != nil {
		return w.recover(err)
	}
	if err := w.startWorker(ctx); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]any{"ok": true})
}

func (w *giteaWeb) unconfigureGateway(ctx context.Context, host, upstream string) error {
	if host == "" {
		return nil
	}
	if _, err := w.gateway(ctx, "oidc", "client", "remove", "--id", giteaOIDCClient); err != nil {
		return err
	}
	shown, err := w.gateway(ctx, "config", "show")
	if err != nil {
		return err
	}
	if shown.Config != nil {
		for _, d := range shown.Config.Domains {
			if strings.EqualFold(d.Host, host) && d.Upstream == upstream {
				if _, err := w.gateway(ctx, "domain", "remove", "--host", host); err != nil {
					return err
				}
			}
		}
	}
	_, err = w.gateway(ctx, "proxy-origin", "remove", "--origin", "https://"+host)
	return err
}

func (w *giteaWeb) unconfigureGitea(ctx context.Context, gitea managedGiteaStatus, ini string) error {
	id, err := w.authSourceID(ctx, gitea.Container)
	if err != nil {
		return err
	}
	if id != "" {
		if _, err := w.docker(ctx, "", "exec", "--user", "git", gitea.Container, "gitea", "--config", giteaAppINI, "admin", "auth", "delete", "--id", id); err != nil {
			return err
		}
	}
	remove := []iniSetting{{"server", "PUBLIC_URL_DETECTION", ""}}
	for _, s := range giteaWebOAuthSettings {
		remove = append(remove, iniSetting{s.section, s.key, ""})
	}
	if err := editINIFile(ini, []iniSetting{{"server", "ROOT_URL", gitea.URL + "/"}}, remove); err != nil {
		return err
	}
	return w.restartGitea(ctx, gitea)
}

func (w *giteaWeb) login(ctx context.Context, out io.Writer) error {
	listed, err := w.gateway(ctx, "oidc", "client", "list")
	if err != nil {
		return err
	}
	host := ""
	if listed.OIDC != nil {
		for _, c := range listed.OIDC.Clients {
			if c.ID == giteaOIDCClient {
				if u, err := url.Parse(c.RedirectURI); err == nil {
					host = u.Hostname()
				}
			}
		}
	}
	if host == "" {
		return errors.New("Gitea web access is not enabled; run lumiqot gitea web enable --host HOST")
	}
	issued, err := w.gateway(ctx, "session", "issue", "--host", host, "--path", "/user/login")
	if err != nil {
		return err
	}
	if issued.Session == nil || issued.Session.URL == "" {
		return errors.New("Gateway did not return a sign-in URL")
	}
	_, err = fmt.Fprintln(out, issued.Session.URL)
	return err
}

func waitGiteaHealthy(ctx context.Context, base string) error {
	client := http.Client{Timeout: 5 * time.Second}
	return waitFor(ctx, func() (bool, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/healthz", nil)
		if err != nil {
			return false, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return false, nil
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK, nil
	})
}

func requireGatewayService() error {
	for _, s := range services {
		if s.name == "gateway" {
			enabled, err := s.enabled()
			if err != nil {
				return err
			}
			if !enabled {
				return errors.New("Gitea web access requires the gateway service; run lumiqot service enable gateway")
			}
			return nil
		}
	}
	return errors.New("gateway service is not registered")
}
