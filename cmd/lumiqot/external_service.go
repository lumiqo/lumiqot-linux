package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strings"
	"time"
)

type readinessProbe func(context.Context) bool

func ollamaReady(ctx context.Context) bool {
	client := localOllamaClient()
	defer client.CloseIdleConnections()
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var version any
	return ollamaRequest(probe, client, ollamaURL, "GET", "/api/version", nil, &version) == nil
}

func natsReady(ctx context.Context) bool {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", "127.0.0.1:4222")
	if err != nil {
		return false
	}
	defer conn.Close()
	deadline := time.Now().Add(time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if conn.SetReadDeadline(deadline) != nil {
		return false
	}
	var greeting [5]byte
	_, err = io.ReadFull(conn, greeting[:])
	return err == nil && string(greeting[:]) == "INFO "
}

func setBootIntent(r *serviceStatus, enabled bool) {
	r.BootEnabled = enabled
	r.Desired = "disabled"
	if enabled {
		r.Desired = "enabled"
	}
	r.Converged = enabled && r.Actual == "running" || !enabled && r.Actual == "stopped"
}

func systemService(name, unit string, ready readinessProbe) serviceEntry {
	return serviceEntry{name: name, report: func(ctx context.Context) serviceStatus {
		out, err := exec.CommandContext(ctx, "systemctl", "show", "-p", "LoadState,ActiveState,UnitFileState,MainPID,ControlGroup", "--", unit).CombinedOutput()
		state, err := parseUnitState(string(out), err)
		r := reportUnitState(ctx, state, err, func(ctx context.Context, _ unitState) (bool, error) { return ready(ctx), nil })
		if err != nil || state.load == "not-found" {
			r.Desired = "unknown"
			if state.load == "not-found" {
				r.Error = unit + " is not installed"
			}
			return r
		}
		setBootIntent(&r, r.BootEnabled)
		return r
	}, apply: func(ctx context.Context, action string) error {
		if name == "ollama" {
			dir, err := ollamaStateDir()
			if err != nil {
				return err
			}
			lock, err := lockOllama(dir)
			if err != nil {
				return err
			}
			defer lock.Close()
			job, err := currentOllamaJob(ctx, dir)
			if err != nil {
				return err
			}
			if job != nil && job.State == "running" {
				return errors.New("Wait for the current Ollama operation or cancel it first.")
			}
		}
		return applySystemService(ctx, unit, action, ready)
	}}
}

func applySystemService(ctx context.Context, unit, action string, ready readinessProbe) error {
	args := []string{"-n", "systemctl", action}
	if action == "enable" || action == "disable" {
		args = append(args, "--now")
	}
	out, err := exec.CommandContext(ctx, "sudo", append(args, unit)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", action, unit, err, strings.TrimSpace(string(out)))
	}
	if action == "stop" || action == "disable" {
		return nil
	}
	return waitFor(ctx, func() (bool, error) { return ready(ctx), nil })
}

type giteaContainer struct {
	id, state, policy, url string
}

func inspectGitea(ctx context.Context, w *giteaWeb) (giteaContainer, error) {
	s, err := w.status(ctx)
	if err != nil {
		return giteaContainer{}, err
	}
	if _, _, err := checkManagedGitea(s); err != nil {
		return giteaContainer{}, err
	}
	const format = `{{.Id}} {{index .Config.Labels "org.lumiqo.managed-gitea"}} {{.State.Status}} {{.HostConfig.RestartPolicy.Name}}`
	out, err := w.docker(ctx, "", "container", "inspect", "--format", format, s.Container)
	if err != nil {
		return giteaContainer{}, err
	}
	fields := strings.Fields(out)
	if len(fields) != 4 || len(s.InstanceID) != 32 || fields[1] != s.InstanceID || len(fields[0]) != 64 || strings.Trim(fields[0], "0123456789abcdef") != "" {
		return giteaContainer{}, errors.New("Gitea container does not match the Worker instance")
	}
	return giteaContainer{fields[0], fields[2], fields[3], s.URL}, nil
}

func giteaService(w *giteaWeb) serviceEntry {
	return serviceEntry{name: "gitea", report: func(ctx context.Context) serviceStatus {
		c, err := inspectGitea(ctx, w)
		if err != nil {
			return serviceStatus{Desired: "unknown", Actual: "unknown", Health: "unknown", Error: err.Error()}
		}
		r := serviceStatus{Actual: "partial", Health: "unknown"}
		switch c.state {
		case "running":
			r.Actual, r.Health = "running", "unhealthy"
			probe, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			if err := w.healthy(probe, c.url); err == nil {
				r.Ready = true
				r.Health = "healthy"
			} else {
				r.Error = err.Error()
			}
		case "created", "exited":
			r.Actual, r.Health = "stopped", "not_applicable"
		case "dead":
			r.Actual, r.Health = "failed", "unhealthy"
		}
		setBootIntent(&r, c.policy == "unless-stopped" || c.policy == "always")
		return r
	}, apply: func(ctx context.Context, action string) error {
		c, err := inspectGitea(ctx, w)
		if err != nil {
			return err
		}
		if action == "enable" || action == "disable" {
			policy := "unless-stopped"
			if action == "disable" {
				policy, action = "no", "stop"
			} else {
				action = "start"
			}
			if _, err := w.docker(ctx, "", "update", "--restart="+policy, c.id); err != nil {
				return err
			}
		}
		if _, err := w.docker(ctx, "", action, c.id); err != nil {
			return err
		}
		if action == "stop" {
			return nil
		}
		return w.healthy(ctx, c.url)
	}}
}
