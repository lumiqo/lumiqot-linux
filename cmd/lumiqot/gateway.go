package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed lumiqot-gateway.service
var gatewayUnitFile []byte

const gatewayUnit = "lumiqot-gateway.service"
const gatewayBinary = "../libexec/lumiqot/lumiqo-gateway"

func gatewayCommand(ctx context.Context, action string) (bool, error) {
	cmd, err := newGatewayCommand(ctx, action)
	if err != nil {
		return false, err
	}
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	var result struct {
		OK    bool   `json:"ok"`
		Ready bool   `json:"ready"`
		Error string `json:"error"`
	}
	decodeErr := json.Unmarshal(data, &result)
	if result.Error != "" {
		return false, fmt.Errorf("gateway %s: %s", action, result.Error)
	}
	if err != nil {
		return false, fmt.Errorf("gateway %s: %w", action, err)
	}
	if decodeErr != nil {
		return false, fmt.Errorf("decode gateway %s: %w", action, decodeErr)
	}
	if !result.OK {
		return false, fmt.Errorf("gateway %s did not succeed", action)
	}
	return result.Ready, nil
}

func drainGateway(ctx context.Context) error {
	state, err := readUnitState(ctx, gatewayUnit)
	if err != nil || state.active != "active" {
		return err
	}
	_, err = gatewayCommand(ctx, "drain")
	return err
}

func gatewayReport(ctx context.Context) serviceStatus {
	return unitReport(ctx, gatewayUnit, gatewayReady)
}

func unitReport(ctx context.Context, unit string, ready func(context.Context, unitState) (bool, error)) serviceStatus {
	state, err := readUnitState(ctx, unit)
	return reportUnitState(ctx, state, err, ready)
}

func reportUnitState(ctx context.Context, state unitState, err error, ready func(context.Context, unitState) (bool, error)) serviceStatus {
	report := serviceStatus{Actual: "failed", Health: "unknown", Load: state.load, Systemd: state.active,
		BootEnabled: state.enabled == "enabled"}
	if err == nil {
		switch state.active {
		case "inactive":
			report.Actual, report.Health = "stopped", "not_applicable"
		case "failed":
			report.Health = "unhealthy"
		case "active":
			report.Actual, report.Health = "running", "unhealthy"
			report.Ready, err = ready(ctx, state)
			if report.Ready {
				report.Health = "healthy"
			}
		default:
			report.Actual = "partial"
		}
	}
	if err != nil {
		report.Error = err.Error()
	}
	return report
}

func gatewayReady(ctx context.Context, state unitState) (bool, error) {
	if err := verifyServiceExecutable(state.pid, "Gateway", gatewayBinary); err != nil {
		return false, err
	}
	return gatewayCommand(ctx, "status")
}

func startGateway(ctx context.Context, armBoot bool) error {
	if err := startUnit(ctx, gatewayUnit, gatewayUnitFile); err != nil {
		return err
	}
	if err := waitForUnitReady(ctx, gatewayUnit, gatewayReady); err != nil {
		return err
	}
	if !armBoot {
		return nil
	}
	_, err := systemctl(ctx, "enable", "--", gatewayUnit)
	return err
}

func gatewayCLISettings() (string, []string, error) {
	path, err := installedCLIPath(gatewayBinary)
	if err != nil {
		return "", nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", nil, err
	}
	// Use the same default configuration directory as the systemd user unit.
	return path, cliEnvironment("XDG_CONFIG_HOME", filepath.Join(home, ".config")), nil
}

func newGatewayCommand(ctx context.Context, args ...string) (*exec.Cmd, error) {
	path, env, err := gatewayCLISettings()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = env
	return cmd, nil
}

func gatewayCLI(args []string) error {
	if len(args) >= 2 && args[0] == "worker-webhook" && args[1] == "register" {
		return registerWorkerWebhook(args[2:])
	}
	if len(args) > 0 && (args[0] == "start" || args[0] == "stop") {
		return fmt.Errorf("%w: use lumiqot service %s gateway", errUsage, args[0])
	}
	if len(args) == 3 && args[0] == "route" && args[1] == "remove" && strings.HasPrefix(args[2], "/") {
		return fmt.Errorf("%w: use lumiqot gateway route remove --path PATH", errUsage)
	}
	path, env, err := gatewayCLISettings()
	if err != nil {
		return err
	}
	return execCLI(path, path, args, env)
}
