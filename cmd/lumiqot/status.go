package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"
)

type statusComponent struct {
	State string `json:"state"`
	Value any    `json:"value,omitempty"`
}

type statusSnapshot struct {
	CollectedAt time.Time                  `json:"collectedAt"`
	Components  map[string]json.RawMessage `json:"components"`
}

type statusHistory struct {
	SchemaVersion int `json:"schemaVersion"`
	statusSnapshot
	Previous          *statusSnapshot `json:"previous,omitempty"`
	AgentsError       string          `json:"agentsError,omitempty"`
	DocsError         string          `json:"docsError,omitempty"`
	EnvironmentError  string          `json:"environmentError,omitempty"`
	ChangedComponents []string        `json:"changedComponents"`
	// NonWSL selects non-WSL wording in templates; WSL keeps the original text.
	NonWSL bool `json:"nonWsl"`
}

func collectStatus(out io.Writer, change *githubCLIAccount) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".cache", "lumiqot")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	lock, err := lockStatus(ctx, dir)
	if err != nil {
		return err
	}
	defer lock.Close()

	var changedAccount *githubCLIAccount
	if change != nil {
		changedAccount, err = githubCLIStatus(ctx, home, change)
		if err != nil {
			return err
		}
	}

	config := filepath.Join(home, ".config", "lumiqot", "worker.json")
	manager := "/opt/lumiqo/manager/current/lumiqo-manager"
	workerSettings, settingsErr := readStatusWorkerSettings(config)
	probes := map[string]func() (any, error){
		"githubCli": func() (any, error) {
			if changedAccount != nil {
				return changedAccount, nil
			}
			return githubCLIStatus(ctx, home, nil)
		},
		"githubApp": func() (any, error) { return statusGitHubApp(home, config) },
		"updater":   func() (any, error) { return statusUpdater(ctx) },
		"manager":   func() (any, error) { return statusManager(ctx, manager, config) },
		"auth": func() (any, error) {
			var giteaURL string
			if docs, err := readDocsData(home); err == nil && docs.Worker.GiteaEnabled {
				giteaURL = docs.Worker.GiteaURL
			}
			return statusAuth(ctx, giteaURL)
		},
		"workerVersion":    func() (any, error) { return version, nil },
		"workerJobs":       func() (any, error) { return statusWorkerJobs(ctx, workerSettings, settingsErr) },
		"network":          func() (any, error) { return statusNetwork(ctx), nil },
		"remote":           func() (any, error) { return statusRemote(ctx, home) },
		"claudeRemote":     func() (any, error) { return statusClaudeRemote(ctx, home) },
		"wslIpv4Addresses": func() (any, error) { return statusAddresses(ctx) },
		"cloudflare":       func() (any, error) { return statusTunnelTool(ctx, "cloudflare") },
		"devtunnel":        func() (any, error) { return statusTunnelTool(ctx, "devtunnel") },
		"gateway":          func() (any, error) { return statusGateway(ctx, home) },
		"ollama":           func() (any, error) { return ollamaStatus(ctx) },
		"sshClient":        func() (any, error) { return statusSSHClient(ctx, home) },
		"workerSettings":   func() (any, error) { return workerSettings, settingsErr },
		"workerQuota":      func() (any, error) { return statusWorkerQuota(workerSettings, settingsErr) },
		"environment":      func() (any, error) { return statusEnvironment(ctx, "/opt/lumiqo/environment/current/bin") },
	}
	components := make(map[string]json.RawMessage, len(probes))
	var mu sync.Mutex
	var pending sync.WaitGroup
	for name, probe := range probes {
		pending.Go(func() {
			component := statusComponent{State: "unavailable"}
			if value, err := probe(); err == nil && value != nil {
				component = statusComponent{State: "available", Value: value}
			}
			data, err := json.Marshal(component)
			if err != nil {
				data = []byte(`{"state":"unavailable"}`)
			}
			mu.Lock()
			components[name] = data
			mu.Unlock()
		})
	}
	pending.Wait()

	name := filepath.Join(dir, "status.json")
	history := statusHistory{
		SchemaVersion:     1,
		statusSnapshot:    statusSnapshot{CollectedAt: time.Now().UTC(), Components: components},
		ChangedComponents: []string{},
		NonWSL:            !isWSL(),
	}
	data, err := os.ReadFile(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var old statusHistory
	if err == nil && json.Unmarshal(data, &old) == nil && old.SchemaVersion == history.SchemaVersion {
		history.Previous = old.Previous
		history.ChangedComponents = old.ChangedComponents
		if changes := statusChanges(old.Components, components); len(changes) != 0 {
			history.Previous = &old.statusSnapshot
			history.ChangedComponents = changes
		}
	}
	if err := updateAgents(home, history); err != nil {
		history.AgentsError = err.Error()
	}
	if err := updateEnvironment(home, history); err != nil {
		history.EnvironmentError = err.Error()
	}
	if err := refreshDocs(home, packageRoot); err != nil {
		history.DocsError = err.Error()
	}
	if err := writeStatusJSON(dir, name, history); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(history)
}

// lockStatus serializes writers of status.json and the files rendered from it.
func lockStatus(ctx context.Context, dir string) (*os.File, error) {
	return lockFile(ctx, filepath.Join(dir, "status.lock"))
}

func lockFile(ctx context.Context, path string) (*os.File, error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := waitFor(ctx, func() (bool, error) {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return false, nil
		}
		return err == nil, err
	}); err != nil {
		lock.Close()
		return nil, err
	}
	return lock, nil
}

func printQuotaStatus(out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	value, err := statusWorkerQuota(readStatusWorkerSettings(filepath.Join(home, ".config", "lumiqot", "worker.json")))
	if errors.Is(err, os.ErrNotExist) {
		value = struct{}{}
	} else if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(value)
}

// refreshQuotaStatus re-reads only the Worker quota record into the cached
// status and re-renders the agent instructions. The timer
// lumiqot-quota-refresh.timer runs it so remaining usage stays close to the
// Worker's own readings without repeating the full status probes. Without a
// cached status it falls back to a full collection.
func refreshQuotaStatus() error {
	return refreshWorkerCache(false)
}

// Profile changes reuse the cached status so the CLI does not wait for
// unrelated network probes after the Worker has committed its settings.
func refreshWorkerCache(profiles bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".cache", "lumiqot")
	name := filepath.Join(dir, "status.json")
	if _, err := os.Stat(name); errors.Is(err, os.ErrNotExist) {
		if profiles {
			return nil
		}
		return collectStatus(io.Discard, nil)
	}
	timeout := 55 * time.Second
	if profiles {
		timeout = 2 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	lock, err := lockStatus(ctx, dir)
	if err != nil {
		return err
	}
	defer lock.Close()

	data, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	var history statusHistory
	if err := json.Unmarshal(data, &history); err != nil || history.SchemaVersion != 1 || history.Components == nil {
		lock.Close()
		if profiles {
			return nil
		}
		return collectStatus(io.Discard, nil)
	}
	settings, settingsErr := readStatusWorkerSettings(filepath.Join(home, ".config", "lumiqot", "worker.json"))
	component := statusComponent{State: "unavailable"}
	if value, err := statusWorkerQuota(settings, settingsErr); err == nil && value != nil {
		component = statusComponent{State: "available", Value: value}
	}
	quota, err := json.Marshal(component)
	if err != nil {
		return err
	}
	var cached bytes.Buffer
	if profiles {
		if settingsErr != nil {
			return settingsErr
		}
		updated, err := json.Marshal(statusComponent{State: "available", Value: settings})
		if err != nil {
			return err
		}
		history.Components["workerSettings"] = updated
	} else if json.Compact(&cached, history.Components["workerQuota"]) == nil && bytes.Equal(cached.Bytes(), quota) {
		return nil
	}
	history.Components["workerQuota"] = quota
	history.AgentsError = ""
	if err := updateAgents(home, history); err != nil {
		history.AgentsError = err.Error()
	}
	return writeStatusJSON(dir, name, history)
}

// volatileStatusComponents change with routine use, not configuration, so
// they are not reported in changedComponents.
var volatileStatusComponents = map[string]bool{"workerQuota": true}

func statusChanges(previous, current map[string]json.RawMessage) []string {
	var changes []string
	for name, value := range current {
		if volatileStatusComponents[name] {
			continue
		}
		// Compact the cached JSON before comparing it with freshly marshalled JSON.
		var compact bytes.Buffer
		if json.Compact(&compact, previous[name]) != nil || !bytes.Equal(compact.Bytes(), value) {
			changes = append(changes, name)
		}
	}
	for name := range previous {
		if _, exists := current[name]; !exists && !volatileStatusComponents[name] {
			changes = append(changes, name)
		}
	}
	slices.Sort(changes)
	return changes
}

func writeStatusJSON(dir, name string, value any) error {
	file, err := os.CreateTemp(dir, ".status-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	writeErr := encoder.Encode(value)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), name)
}
