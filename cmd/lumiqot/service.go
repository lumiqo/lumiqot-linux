package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type managedService struct {
	name, unit     string
	formerName     string // its saved preference applies until a new one is saved
	defaultEnabled bool
	status         func(context.Context) serviceStatus
	drain, stop    func(context.Context) error
	start          func(context.Context, bool) error
	disarmBoot     func(context.Context) error
}

//go:embed services.json
var serviceManifest []byte

var services = manifestServices(map[string]managedService{
	"worker": {
		name: "worker", unit: workerUnit, defaultEnabled: true,
		status: workerReport, drain: drainWorker, stop: stopWorker, start: startWorker,
		disarmBoot: disableWorkerBoot,
	},
	"remote": {
		name: "remote", unit: remoteUnit, defaultEnabled: true,
		status:     func(ctx context.Context) serviceStatus { return unitReport(ctx, remoteUnit, remoteReady) },
		drain:      func(context.Context) error { return nil },
		stop:       func(ctx context.Context) error { return stopUnit(ctx, remoteUnit) },
		start:      startRemote,
		disarmBoot: func(ctx context.Context) error { return disableUnitBoot(ctx, remoteUnit) },
	},
	"host": {
		name: "host", unit: hostUnit, defaultEnabled: true,
		status:     func(ctx context.Context) serviceStatus { return unitReport(ctx, hostUnit, hostReady) },
		drain:      func(context.Context) error { return nil },
		stop:       func(ctx context.Context) error { return stopUnit(ctx, hostUnit) },
		start:      startHost,
		disarmBoot: func(ctx context.Context) error { return disableUnitBoot(ctx, hostUnit) },
	},
	"sessiondex": {
		name: "sessiondex", unit: sessiondexUnit, defaultEnabled: true,
		status:     func(ctx context.Context) serviceStatus { return unitReport(ctx, sessiondexUnit, sessiondexReady) },
		drain:      func(context.Context) error { return nil },
		stop:       func(ctx context.Context) error { return stopUnit(ctx, sessiondexUnit) },
		start:      startSessiondex,
		disarmBoot: func(ctx context.Context) error { return disableUnitBoot(ctx, sessiondexUnit) },
	},
	"gateway": {
		name: "gateway", unit: gatewayUnit, defaultEnabled: true,
		status: gatewayReport, drain: drainGateway, stop: func(ctx context.Context) error { return stopUnit(ctx, gatewayUnit) },
		start: startGateway, disarmBoot: func(ctx context.Context) error { return disableUnitBoot(ctx, gatewayUnit) },
	},
	"hooks": {
		name: "hooks", unit: hooksUnit, defaultEnabled: true,
		status:     func(ctx context.Context) serviceStatus { return unitReport(ctx, hooksUnit, hooksReady) },
		drain:      func(context.Context) error { return nil },
		stop:       func(ctx context.Context) error { return stopUnit(ctx, hooksUnit) },
		start:      startHooks,
		disarmBoot: func(ctx context.Context) error { return disableUnitBoot(ctx, hooksUnit) },
	},
	"studio": {
		name: "studio", unit: studioUnit, defaultEnabled: true,
		status:     func(ctx context.Context) serviceStatus { return unitReport(ctx, studioUnit, studioReady) },
		drain:      func(context.Context) error { return nil },
		stop:       func(ctx context.Context) error { return stopUnit(ctx, studioUnit) },
		start:      startStudio,
		disarmBoot: func(ctx context.Context) error { return disableUnitBoot(ctx, studioUnit) },
	},
	"notify": {
		name: "notify", formerName: "pwa", unit: notifyUnit, defaultEnabled: true,
		status:     func(ctx context.Context) serviceStatus { return unitReport(ctx, notifyUnit, notifyReady) },
		drain:      func(context.Context) error { return nil },
		stop:       func(ctx context.Context) error { return stopUnit(ctx, notifyUnit) },
		start:      startNotify,
		disarmBoot: func(ctx context.Context) error { return disableUnitBoot(ctx, notifyUnit) },
	},
})

func manifestServices(handlers map[string]managedService) []managedService {
	var manifest struct {
		Version  int `json:"version"`
		Services []struct {
			ID string `json:"id"`
		} `json:"services"`
	}
	if err := json.Unmarshal(serviceManifest, &manifest); err != nil || manifest.Version != 1 || len(manifest.Services) != len(handlers) {
		panic("invalid embedded services manifest")
	}
	result := make([]managedService, 0, len(manifest.Services))
	for _, service := range manifest.Services {
		handler, ok := handlers[service.ID]
		if !ok {
			panic("unknown or duplicate managed service " + service.ID)
		}
		result = append(result, handler)
		delete(handlers, service.ID)
	}
	return result
}

type serviceStatus struct {
	Desired     string `json:"desired"`
	Actual      string `json:"actual"`
	Health      string `json:"health"`
	Converged   bool   `json:"converged"`
	Load        string `json:"load"`
	Systemd     string `json:"systemd"`
	BootEnabled bool   `json:"boot_enabled"`
	workerControl
	Error string `json:"error,omitempty"`
}

func preferencePath(s managedService) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(home) {
		return "", errors.New("service user HOME must be absolute")
	}
	return filepath.Join(home, ".local/state/lumiqot/services", s.name), nil
}

func (s managedService) enabled() (bool, error) {
	path, err := preferencePath(s)
	if err != nil {
		return false, err
	}
	value, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && s.formerName != "" {
		path = filepath.Join(filepath.Dir(path), s.formerName)
		value, err = os.ReadFile(path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return s.defaultEnabled, nil
	}
	if err != nil {
		return false, err
	}
	switch string(value) {
	case "enabled\n":
		return true, nil
	case "disabled\n":
		return false, nil
	default:
		return false, fmt.Errorf("invalid desired state in %s", path)
	}
}

func (s managedService) setEnabled(enabled bool) error {
	path, err := preferencePath(s)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".preference-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	value := "disabled\n"
	if enabled {
		value = "enabled\n"
	}
	_, writeErr := file.WriteString(value)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func (s managedService) report(ctx context.Context) serviceStatus {
	report := s.status(ctx)
	enabled, err := s.enabled()
	switch {
	case err != nil:
		report.Desired = "unknown"
		report.Error = errors.Join(err, errorText(report.Error)).Error()
	case enabled:
		report.Desired = "enabled"
		report.Converged = report.Actual == "running"
	default:
		report.Desired = "disabled"
		report.Converged = report.Actual == "stopped"
	}
	return report
}

func errorText(value string) error {
	if value == "" {
		return nil
	}
	return errors.New(value)
}

func (s managedService) converge(ctx context.Context) error {
	enabled, err := s.enabled()
	if err != nil {
		return err
	}
	if enabled {
		return s.start(ctx, true)
	}
	return s.stop(ctx)
}

type serviceEntry struct {
	name   string
	report func(context.Context) serviceStatus
	apply  func(context.Context, string) error
}

func serviceEntries(managed []managedService) []serviceEntry {
	entries := make([]serviceEntry, 0, len(managed)+4)
	for _, s := range managed {
		entries = append(entries, serviceEntry{s.name, s.report, s.apply})
	}
	return entries
}

func allServices() []serviceEntry {
	return append(serviceEntries(services), claudeRemoteEntry(), systemService("ollama", "ollama.service", ollamaReady),
		giteaService(newGiteaWeb()), systemService("nats", "lumiqo-nats.service", natsReady))
}

func serviceCommand(args []string) error {
	if len(args) > 0 && args[0] == "list" {
		if len(args) > 2 || len(args) == 2 && args[1] != "--json" {
			return errUsage
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		return listServices(ctx, os.Stdout, allServices(), len(args) == 2)
	}
	if len(args) == 1 && args[0] == "manifest" {
		_, err := os.Stdout.Write(serviceManifest)
		return err
	}
	if len(args) < 2 {
		return errUsage
	}
	action := args[0]
	if action == "check-enabled" && len(args) == 2 {
		for _, s := range services {
			if s.name != args[1] {
				continue
			}
			// systemd uses exit 1 to skip ExecStart whenever intent is disabled
			// or unreadable. This path must not take the package lock.
			enabled, err := s.enabled()
			if err != nil {
				return err
			}
			if !enabled {
				return s.checkManualStart()
			}
			return nil
		}
		return errUsage
	}
	if args[1] == "pwa" { // former name
		args[1] = "notify"
	}
	for _, s := range allServices() {
		if s.name != args[1] {
			continue
		}
		defaults := map[string]int{"start": 60, "stop": 120, "restart": 960, "enable": 60, "disable": 120, "status": 8}
		if s.name == "worker" {
			defaults["drain"] = 900
			defaults["resume"] = 60
		}
		seconds, ok := defaults[action]
		if !ok {
			return errUsage
		}
		flags := flag.NewFlagSet(action, flag.ContinueOnError)
		timeout := flags.Int("timeout", seconds, "operation deadline in seconds (after acquiring the update lock)")
		asJSON := flags.Bool("json", false, "emit JSON status")
		var ifEnabled bool
		if s.name == "worker" && action == "restart" {
			flags.BoolVar(&ifEnabled, "if-enabled", false, "skip restart when Worker is disabled")
		}
		if err := flags.Parse(args[2:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return err
			}
			return fmt.Errorf("%w: %v", errUsage, err)
		}
		if flags.NArg() != 0 || *timeout < 1 || *timeout > 86400 || (*asJSON && action != "status") {
			return errUsage
		}
		if action == "status" {
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*timeout)*time.Second)
			defer cancel()
			status := s.report(ctx)
			if *asJSON {
				return json.NewEncoder(os.Stdout).Encode(status)
			}
			fmt.Printf("%s: desired=%s actual=%s health=%s converged=%t\n",
				s.name, status.Desired, status.Actual, status.Health, status.Converged)
			printProviders(os.Stdout, status.Providers)
			return nil
		}
		return mutate(append([]string{"service"}, args...), *timeout, func(ctx context.Context) error {
			if ifEnabled {
				return s.apply(ctx, "restart-if-enabled")
			}
			return s.apply(ctx, action)
		})
	}
	return fmt.Errorf("%w: unknown service %q", errUsage, args[1])
}

func listServices(ctx context.Context, out io.Writer, managed []serviceEntry, asJSON bool) error {
	reports := make(map[string]serviceStatus, len(managed))
	for _, s := range managed {
		r := s.report(ctx)
		if asJSON {
			reports[s.name] = r
			continue
		}
		if _, err := fmt.Fprintf(out, "%s: desired=%s actual=%s health=%s converged=%t\n", s.name, r.Desired, r.Actual, r.Health, r.Converged); err != nil {
			return err
		}
	}
	if asJSON {
		return json.NewEncoder(out).Encode(reports)
	}
	return nil
}

func (s managedService) apply(ctx context.Context, action string) error {
	switch action {
	case "enable", "disable":
		if err := s.setEnabled(action == "enable"); err != nil {
			return err
		}
		return s.converge(ctx)
	case "stop":
		return s.stop(ctx)
	case "drain":
		return s.drain(ctx)
	case "resume":
		return resumeWorker(ctx, false)
	case "start", "restart", "restart-if-enabled":
		enabled, err := s.enabled()
		if err != nil {
			return err
		}
		if action == "restart-if-enabled" && !enabled {
			return nil
		}
		if action != "start" {
			if err := s.stop(ctx); err != nil {
				return err
			}
		}
		if !enabled {
			lock, err := s.allowManualStart()
			if err != nil {
				return err
			}
			defer lock.Close()
		}
		return s.start(ctx, false)
	default:
		return errUsage
	}
}

// ExecCondition runs in a separate process. Only a live lock holder permits
// a disabled unit to start, even if the CLI is killed during startup.
func (s managedService) allowManualStart() (*os.File, error) {
	path, err := preferencePath(s)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+".start.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (s managedService) checkManualStart() error {
	path, err := preferencePath(s)
	if err != nil {
		return err
	}
	f, err := os.Open(path + ".start.lock")
	if err == nil {
		defer f.Close()
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return errors.New("service is disabled")
}
