package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

func statusCommand(ctx context.Context, seconds int, name string, args ...string) ([]byte, error) {
	bounded, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(bounded, name, args...)
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

func statusJSON(ctx context.Context, seconds int, into any, name string, args ...string) error {
	data, err := statusCommand(ctx, seconds, name, args...)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

func statusAddresses(ctx context.Context) (any, error) {
	var devices []struct {
		Addresses []struct{ Local string } `json:"addr_info"`
	}
	if err := statusJSON(ctx, 8, &devices, "ip", "-j", "-4", "address", "show", "up", "scope", "global"); err != nil {
		return nil, err
	}
	addresses := []string{}
	for _, device := range devices {
		for _, address := range device.Addresses {
			if address.Local != "" {
				addresses = append(addresses, address.Local)
			}
		}
	}
	slices.Sort(addresses)
	return slices.Compact(addresses), nil
}

var sshPublicKey = regexp.MustCompile(`^(ssh-|ecdsa-|sk-)\S+ [A-Za-z0-9+/=]+( [^\r\n]*)?$`)

func statusSSHClient(ctx context.Context, home string) (any, error) {
	keys := []string{}
	for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa", "id_dsa", "id_ed25519_sk", "id_ecdsa_sk"} {
		path := filepath.Join(home, ".ssh", name)
		public, err := os.ReadFile(path + ".pub")
		if errors.Is(err, os.ErrNotExist) {
			if info, statErr := os.Stat(path); statErr == nil && info.Mode().IsRegular() {
				public, _ = statusCommand(ctx, 2, "ssh-keygen", "-y", "-P", "", "-f", path)
			}
		} else if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(public)) {
			line = strings.TrimRight(line, "\r\n")
			if sshPublicKey.MatchString(line) && !slices.Contains(keys, line) {
				keys = append(keys, line)
			}
		}
	}
	result := map[string]any{"publicKeys": keys}
	verified, err := os.ReadFile(filepath.Join(home, ".ssh", ".lumiqot-windows-verified"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if at, err := time.Parse(time.RFC3339, strings.TrimSpace(string(verified))); err == nil {
		result["windowsVerifiedAt"] = at.UTC().Format(time.RFC3339)
	}
	return result, nil
}

func statusGateway(ctx context.Context, home string) (any, error) {
	cli, err := os.Executable()
	if err != nil {
		return nil, err
	}
	var report struct {
		OK     bool
		State  string `json:"state"`
		Config *struct {
			Listen       string `json:"listen"`
			Connectivity struct {
				Provider  string `json:"provider"`
				PublicURL string `json:"public_url,omitempty"`
				TunnelID  string `json:"tunnel_id,omitempty"`
			} `json:"connectivity"`
		} `json:"config"`
		Connectivity *struct {
			State      string `json:"state"`
			Diagnostic string `json:"diagnostic,omitempty"`
		} `json:"connectivity,omitempty"`
	}
	err = statusJSON(ctx, 12, &report, filepath.Join(filepath.Dir(cli), gatewayBinary),
		"connectivity", "show", "-config", filepath.Join(home, ".config", "lumiqo-gateway", "gateway.yaml"))
	if err != nil || !report.OK || report.Config == nil || report.Config.Connectivity.Provider == "" {
		return nil, errors.New("Gateway status unavailable")
	}
	return report, nil
}

func statusNetwork(ctx context.Context) any {
	route, err := statusCommand(ctx, 4, "ip", "-4", "route", "show", "default")
	if err != nil || len(bytes.TrimSpace(route)) == 0 {
		route, err = statusCommand(ctx, 4, "ip", "-6", "route", "show", "default")
		if err != nil || len(bytes.TrimSpace(route)) == 0 {
			return map[string]string{"state": "Offline", "detail": networkOfflineDetail(!isWSL())}
		}
	}
	var failures []string
	for _, host := range []string{"www.github.com", "chatgpt.com"} {
		data, err := statusCommand(ctx, 7, "curl", "-sS", "-o", "/dev/null", "-w", "%{http_code}", "--max-time", "5", "https://"+host+"/")
		code := strings.TrimSpace(string(data))
		if err != nil || len(code) != 3 || code < "200" || code >= "500" {
			failures = append(failures, fmt.Sprintf("%s (HTTP %s)", host, code))
		}
	}
	if len(failures) != 0 {
		return map[string]string{"state": "Error", "detail": strings.Join(failures, " / ")}
	}
	return map[string]string{"state": "Online", "detail": "GitHub と Codex の HTTPS 到達性を確認しました。"}
}

func statusManager(ctx context.Context, manager, config string) (any, error) {
	var report struct {
		Version      string
		Distribution json.RawMessage
	}
	if err := statusJSON(ctx, 35, &report, manager, "status", "--json"); err != nil {
		return nil, err
	}
	var distribution struct {
		Protocol      int    `json:"lifecycle_protocol"`
		Installed     string `json:"installed_version"`
		Pending       json.RawMessage
		Integrity     string
		LastError     string `json:"last_error"`
		RecoveryError string `json:"recovery_error"`
		Lifecycle     *lifecycleStatus
	}
	if err := json.Unmarshal(report.Distribution, &distribution); err != nil || distribution.Protocol != 2 {
		return nil, errors.New("unsupported Manager lifecycle report")
	}
	configInfo, err := os.Stat(config)
	configured := err == nil && configInfo.Size() > 0
	installed := distribution.Installed != ""
	state := "uninstalled"
	if installed {
		state = "unknown"
	}
	var worker serviceStatus
	if distribution.Lifecycle != nil {
		state = distribution.Lifecycle.State
		worker = distribution.Lifecycle.Services[workerUnit]
	}
	if worker.Actual != "" {
		state = worker.Actual
	}
	if worker.Load == "" {
		worker.Load = "unknown"
	}
	stopped := worker.Desired == "disabled"
	intentionallyStopped := stopped && worker.Actual == "stopped"
	if intentionallyStopped {
		state = "disabled"
	}
	var healthy any
	switch worker.Health {
	case "healthy":
		healthy = true
	case "unhealthy":
		healthy = false
	}
	return map[string]any{
		"version": report.Version, "workerConfigured": configured,
		"distributionInstalled": installed, "distribution": report.Distribution,
		"installationFailed": (len(distribution.Pending) > 0 && string(distribution.Pending) != "null") ||
			distribution.LastError != "" || distribution.RecoveryError != "" || distribution.Integrity == "damaged",
		"worker": map[string]any{
			"load": worker.Load, "active": worker.Systemd, "state": state,
			"desired": worker.Desired, "actual": worker.Actual, "health": worker.Health, "converged": worker.Converged,
			"running": worker.Actual == "running" || worker.Actual == "draining", "healthy": healthy,
			"draining": worker.Actual == "draining", "stopRequested": stopped, "intentionallyStopped": intentionallyStopped,
		},
	}, nil
}

// Keep this projection limited to Worker settings that contain no credentials.
type statusWorkerSettings struct {
	PollSeconds             int                            `json:"poll_seconds"`
	LeaseSeconds            int                            `json:"lease_seconds"`
	MaxAttempts             int                            `json:"max_attempts"`
	FinalizationMaxAttempts int                            `json:"finalization_max_attempts"`
	Profiles                map[string]statusWorkerProfile `json:"profiles"`
	stateDir                string
}

// statusWorkerProfile mirrors a Worker execution Profile. Its name is the
// issue label that selects it.
type statusWorkerProfile struct {
	Harness     string `json:"harness"`
	Provider    string `json:"provider,omitempty"`
	Model       string `json:"model,omitempty"`
	Effort      string `json:"effort,omitempty"`
	Concurrency int    `json:"concurrency"`
	Timeout     string `json:"timeout"`
	Runtime     string `json:"runtime"`
	Network     string `json:"network,omitempty"`
	GPU         bool   `json:"gpu,omitempty"`
	Description string `json:"description,omitempty"`
	// QuotaProvider names the workerQuota entry that limits this Profile.
	QuotaProvider string `json:"quotaProvider,omitempty"`
}

func readStatusWorkerSettings(config string) (*statusWorkerSettings, error) {
	data, err := os.ReadFile(config)
	if err != nil {
		return nil, err
	}
	var input *struct {
		PollSeconds             int    `json:"poll_seconds"`
		LeaseSeconds            int    `json:"lease_seconds"`
		MaxAttempts             int    `json:"max_attempts"`
		FinalizationMaxAttempts int    `json:"finalization_max_attempts"`
		StateDir                string `json:"state_dir"`
		Profiles                *map[string]*struct {
			Disabled    bool            `json:"disabled"`
			Harness     string          `json:"harness"`
			Provider    string          `json:"provider"`
			Model       string          `json:"model"`
			Effort      string          `json:"effort"`
			Concurrency *int            `json:"concurrency"`
			Timeout     string          `json:"timeout"`
			Runtime     string          `json:"runtime"`
			Network     string          `json:"network"`
			GPU         json.RawMessage `json:"gpu"`
			Description string          `json:"description"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(data, &input); err != nil || input == nil {
		return nil, errors.New("invalid Worker settings")
	}
	settings := &statusWorkerSettings{
		PollSeconds: input.PollSeconds, LeaseSeconds: input.LeaseSeconds,
		MaxAttempts: input.MaxAttempts, FinalizationMaxAttempts: input.FinalizationMaxAttempts,
		// The Worker runs only the codex Profile when profiles is omitted.
		Profiles: map[string]statusWorkerProfile{"codex": {Harness: "codex", Provider: "openai", Concurrency: 1, Timeout: "30m", Runtime: "host", QuotaProvider: "openai"}},
		stateDir: input.StateDir,
	}
	if input.Profiles == nil {
		return settings, nil
	}
	settings.Profiles = make(map[string]statusWorkerProfile, len(*input.Profiles))
	for name, p := range *input.Profiles {
		if p != nil && p.Disabled {
			continue
		}
		if p == nil || (p.Concurrency != nil && (*p.Concurrency < 1 || *p.Concurrency > 64)) {
			return nil, errors.New("invalid Worker profile")
		}
		profile := statusWorkerProfile{
			Harness: p.Harness, Provider: p.Provider, Model: p.Model, Effort: p.Effort,
			Concurrency: 1, Timeout: p.Timeout, Runtime: p.Runtime, Network: p.Network,
			GPU: len(p.GPU) != 0 && string(p.GPU) != "null", Description: p.Description,
		}
		if p.Concurrency != nil {
			profile.Concurrency = *p.Concurrency
		}
		if profile.Harness == "codex" && profile.Provider == "" {
			profile.Provider = "openai"
		}
		if profile.Harness == "claude" && profile.Provider == "" {
			profile.Provider = "anthropic"
		}
		if profile.Timeout == "" {
			profile.Timeout = "30m"
		}
		if profile.Runtime == "" {
			profile.Runtime = "host"
		}
		// The Worker measures these providers; Codex and Pi's openai share one
		// account, as do Claude and Pi's anthropic.
		if profile.Provider == "openai" || profile.Provider == "openai-codex" || profile.Provider == "anthropic" {
			profile.QuotaProvider = profile.Provider
		}
		if profile.Runtime == "docker" && profile.Network == "" {
			profile.Network = "bridge"
		}
		settings.Profiles[name] = profile
	}
	return settings, nil
}

// statusWorkerQuota reports the Worker's last successful usage reading of
// each provider. Remaining percentages are rounded to 5% so instruction files
// change only when the estimate moves noticeably.
func statusWorkerQuota(settings *statusWorkerSettings, settingsErr error) (any, error) {
	if settingsErr != nil {
		return nil, settingsErr
	}
	if !filepath.IsAbs(settings.stateDir) {
		return nil, errors.New("Worker state directory unavailable")
	}
	data, err := os.ReadFile(filepath.Join(settings.stateDir, "quota.json"))
	if err != nil {
		return nil, err
	}
	var record struct {
		SchemaVersion int `json:"schema_version"`
		Providers     map[string]struct {
			ObservedAt time.Time `json:"observed_at"`
			Windows    []struct {
				WindowMinutes    *int       `json:"window_minutes"`
				RemainingPercent float64    `json:"remaining_percent"`
				ResetsAt         *time.Time `json:"resets_at"`
			} `json:"windows"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(data, &record); err != nil || record.SchemaVersion != 1 {
		return nil, errors.New("invalid Worker quota record")
	}
	type window struct {
		Label            string     `json:"label"`
		RemainingPercent int        `json:"remainingPercent"`
		ResetsAt         *time.Time `json:"resetsAt,omitempty"`
	}
	type provider struct {
		ObservedAt string   `json:"observedAt"`
		Windows    []window `json:"windows"`
	}
	result := make(map[string]provider, len(record.Providers))
	for name, p := range record.Providers {
		entry := provider{ObservedAt: p.ObservedAt.UTC().Format("2006-01-02 15:04 UTC"), Windows: []window{}}
		for _, w := range p.Windows {
			label := "usage"
			if w.WindowMinutes != nil && *w.WindowMinutes > 0 {
				switch minutes := *w.WindowMinutes; {
				case minutes%1440 == 0:
					label = strconv.Itoa(minutes/1440) + "-day"
				case minutes%60 == 0:
					label = strconv.Itoa(minutes/60) + "-hour"
				default:
					label = strconv.Itoa(minutes) + "-minute"
				}
			}
			remaining := int(math.Round(min(max(w.RemainingPercent, 0), 100)/5) * 5)
			entry.Windows = append(entry.Windows, window{Label: label, RemainingPercent: remaining, ResetsAt: w.ResetsAt})
		}
		result[name] = entry
	}
	return result, nil
}

func statusWorkerJobs(ctx context.Context, settings *statusWorkerSettings, settingsErr error) (any, error) {
	if settingsErr != nil {
		return nil, settingsErr
	}
	bounded, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	worker := workerReport(bounded)
	if !worker.Ready {
		return nil, nil
	}
	capacity := 0
	for _, p := range settings.Profiles {
		capacity += p.Concurrency
	}
	return map[string]any{
		"count": worker.Active, "capacity": capacity, "jobs": []any{}, "lastResult": nil,
	}, nil
}

func statusAuth(ctx context.Context, giteaURL string) (any, error) {
	type authProbe struct {
		args      []string
		signedOut func(string) bool
	}
	probes := map[string]authProbe{
		"codex": {[]string{"login", "status"}, func(message string) bool { return message == "not logged in" }},
		"gh": {[]string{"auth", "status", "--hostname", "github.com"}, func(message string) bool {
			return strings.Contains(message, "not logged into any github hosts")
		}},
		"gcloud": {[]string{"auth", "list", "--filter=status:ACTIVE", "--format=value(account)"}, nil},
		"ntn": {[]string{"whoami"}, func(message string) bool {
			return strings.Contains(message, "not logged in") || strings.Contains(message, "not authenticated")
		}},
	}
	if giteaURL != "" {
		probes["gt"] = authProbe{[]string{"api", "user", "--host", giteaURL, "--user", "lumiqo", "--no-input"}, nil}
	}

	type authResult struct{ name, state string }
	results := make(chan authResult, len(probes))
	for name, probe := range probes {
		go func() {
			if _, err := exec.LookPath(name); err != nil {
				results <- authResult{name, "missing"}
				return
			}
			output, err := statusCommand(ctx, 8, name, probe.args...)
			state := "unverified"
			switch {
			case err == nil && name == "gcloud" && len(bytes.TrimSpace(output)) == 0:
				state = "signed_out"
			case err == nil && name == "gt":
				// The authenticated user endpoint must return a login.
				var account struct{ Login string }
				if json.Unmarshal(output, &account) == nil && account.Login == "lumiqo" {
					state = "signed_in"
				}
			case err == nil:
				state = "signed_in"
			default:
				var exit *exec.ExitError
				if errors.As(err, &exit) {
					if name == "gt" && exit.ExitCode() == 4 {
						state = "signed_out"
					} else if probe.signedOut != nil && (name == "ntn" || exit.ExitCode() == 1) &&
						probe.signedOut(strings.ToLower(strings.TrimSpace(string(output)+"\n"+string(exit.Stderr)))) {
						state = "signed_out"
					}
				}
			}
			results <- authResult{name, state}
		}()
	}
	states := make(map[string]string, len(probes))
	for range probes {
		result := <-results
		states[result.name] = result.state
	}
	return states, nil
}

func statusRemote(ctx context.Context, home string) (any, error) {
	_, err := statusCommand(ctx, 8, "codex", "remote-control", "pair", "--help")
	result := map[string]bool{"supported": err == nil, "running": false}
	if err != nil {
		return result, nil
	}
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}
	var daemon struct{ AppServerVersion *string }
	data, err := statusCommand(ctx, 8, "codex", "app-server", "daemon", "version")
	if err != nil {
		socket := filepath.Join(codexHome, "app-server-control", "app-server-control.sock")
		data, err := os.ReadFile("/proc/net/unix")
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(data)) {
			fields := strings.Fields(line)
			if len(fields) >= 8 && fields[3] == "00010000" && strings.Join(fields[7:], " ") == socket {
				return nil, errors.New("Codex daemon status unavailable")
			}
		}
		return result, nil
	}
	if err := json.Unmarshal(data, &daemon); err != nil {
		return nil, err
	}
	if daemon.AppServerVersion == nil {
		return result, nil
	}
	data, err = os.ReadFile(filepath.Join(codexHome, "app-server-daemon", "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	var settings struct{ RemoteControlEnabled bool }
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, err
	}
	result["running"] = settings.RemoteControlEnabled
	return result, nil
}

func statusGitHubApp(home, workerConfig string) (any, error) {
	path := filepath.Join(home, ".config", "lumiqot", "github-app.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]bool{"configured": false}, nil
	}
	if err != nil {
		return nil, err
	}
	var app struct {
		ID             int64  `json:"app_id"`
		Slug           string `json:"app_slug"`
		PEM            string `json:"private_key_pem"`
		WorkflowsWrite bool   `json:"workflows_write"`
	}
	if err := json.Unmarshal(data, &app); err != nil {
		return nil, err
	}

	var installation any
	data, err = os.ReadFile(workerConfig)
	if err == nil {
		var worker struct {
			GitHub struct {
				Auth           string
				AppID          json.RawMessage `json:"app_id"`
				Slug           string          `json:"app_slug"`
				PrivateKeyFile string          `json:"private_key_file"`
				InstallationID json.RawMessage `json:"installation_id"`
			}
		}
		key := fmt.Sprintf("github-app-%d-%x.pem", app.ID, sha256.Sum256([]byte(app.PEM)))
		if json.Unmarshal(data, &worker) == nil && worker.GitHub.Auth == "app" &&
			strings.Trim(string(worker.GitHub.AppID), `"`) == strconv.FormatInt(app.ID, 10) &&
			worker.GitHub.Slug == app.Slug && worker.GitHub.PrivateKeyFile == filepath.Join(filepath.Dir(path), key) {
			if id, err := strconv.ParseInt(strings.Trim(string(worker.GitHub.InstallationID), `"`), 10, 64); err == nil && id > 0 {
				installation = id
			}
		}
	}
	return map[string]any{
		"configured": true, "appId": app.ID, "slug": app.Slug,
		"installationId": installation, "workflowsWrite": app.WorkflowsWrite,
	}, nil
}

func statusUpdater(ctx context.Context) (any, error) {
	data, _ := statusCommand(ctx, 8, "sha256sum", "/opt/lumiqo/updater/lumiqo-updater")
	digest, _, _ := strings.Cut(string(data), " ")
	timer, err := statusCommand(ctx, 8, "systemctl", "show", "lumiqo-updater.timer", "--property=ActiveState,UnitFileState,LastTriggerUSec")
	if err != nil {
		return nil, err
	}
	service, err := statusCommand(ctx, 8, "systemctl", "show", "lumiqo-updater.service", "--property=Result")
	if err != nil {
		return nil, err
	}
	properties := map[string]string{}
	for line := range strings.Lines(string(timer)) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok {
			properties[key] = value
		}
	}
	return map[string]string{
		"digest": digest, "timer": strings.TrimSpace(string(timer)), "service": strings.TrimSpace(string(service)),
		"timerActive": properties["ActiveState"], "timerEnabled": properties["UnitFileState"],
	}, nil
}

func statusTunnelTool(ctx context.Context, tool string) (any, error) {
	bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd, err := newGatewayCommand(bounded, "tool", tool, "status")
	if err != nil {
		return nil, err
	}
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var report struct {
		OK   bool `json:"ok"`
		Tool *struct {
			Installed     bool   `json:"installed"`
			Authenticated bool   `json:"authenticated"`
			Version       string `json:"version,omitempty"`
			Diagnostic    string `json:"diagnostic,omitempty"`
		} `json:"tool"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, err
	}
	if !report.OK || report.Tool == nil {
		return nil, errors.New("tunnel CLI status unavailable")
	}
	return report.Tool, nil
}

func networkOfflineDetail(nonWSL bool) string {
	if nonWSL {
		return "インターネット向けの既定経路がありません。"
	}
	return "WSL にインターネット向けの既定経路がありません。"
}
