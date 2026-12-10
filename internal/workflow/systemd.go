package workflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type units interface {
	check(context.Context, string, string, bool) error
	register(context.Context, string, string) error
	remove(context.Context, string, string) error
	reload(context.Context) error
	start(context.Context, string) error
	restart(context.Context, string) error
	enable(context.Context, string) error
}

type systemUnits struct {
	directory string
	call      func(context.Context, bool, string, string, ...string) (string, error)
}

func unitQuote(value string) string {
	var quoted strings.Builder
	quoted.WriteByte('"')
	for i := 0; i < len(value); i++ {
		switch b := value[i]; b {
		case '%':
			quoted.WriteString("%%")
		case '"', '\\':
			quoted.WriteByte('\\')
			quoted.WriteByte(b)
		default:
			if b < 32 || b == 127 {
				fmt.Fprintf(&quoted, "\\x%02x", b)
			} else {
				quoted.WriteByte(b)
			}
		}
	}
	quoted.WriteByte('"')
	return quoted.String()
}

func renderUnit(r registration, launcher, home string) string {
	return fmt.Sprintf(`# %s
[Unit]
Description=Lumiqot Workflow %s
Wants=docker.service
After=docker.service lumiqo-nats.service network-online.target
StartLimitIntervalSec=0

[Service]
Type=notify
NotifyAccess=all
User=%d
Environment=%s
ExecStart=:/usr/bin/nice -n 0 -- %s workflow run-registered %s
TimeoutStartSec=120s
TimeoutStopSec=15s
Restart=always
RestartSec=5s
UMask=0077
NoNewPrivileges=yes

[Install]
WantedBy=multi-user.target
`, r.marker(), r.Name, r.UID, unitQuote("HOME="+home), unitQuote(launcher), unitQuote(r.Name))
}

func workflowPath(home string) string {
	return "/opt/lumiqo/environment/current/bin:" + filepath.Join(home, ".local/bin") + ":/usr/local/bin:/usr/bin:/bin"
}

func uvCache(home string) string {
	return filepath.Join(home, ".cache", "uv")
}

func unitExecutable(executable, home string) (string, error) {
	for _, dir := range filepath.SplitList(workflowPath(home)) {
		candidate := filepath.Join(dir, executable)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s not found in Workflow PATH", executable)
}

func systemCall(ctx context.Context, privileged bool, input string, binary string, args ...string) (string, error) {
	if privileged && os.Geteuid() != 0 {
		args = append([]string{"-n", "--", binary}, args...)
		binary = "/usr/bin/sudo"
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return strings.TrimSpace(string(out)), fmt.Errorf("%s: %w: %s", strings.Join(cmd.Args, " "), err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (s systemUnits) check(ctx context.Context, name, marker string, allowOwned bool) error {
	file := filepath.Join(s.directory, name)
	info, err := os.Lstat(file)
	if err == nil {
		if !allowOwned || !info.Mode().IsRegular() {
			return fmt.Errorf("systemd unit %s already exists", name)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(string(data), "# "+marker+"\n") {
			return fmt.Errorf("systemd unit %s is not owned by this instance", name)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	// Include units registered from locations other than our installation path.
	out, err := s.call(ctx, false, "", "/usr/bin/systemctl", "show", "--property=LoadState,ActiveState,FragmentPath,DropInPaths", name)
	properties := make(map[string]string)
	for line := range strings.SplitSeq(out, "\n") {
		key, value, _ := strings.Cut(line, "=")
		properties[key] = value
	}
	if properties["DropInPaths"] != "" {
		return fmt.Errorf("systemd unit %s has external drop-ins", name)
	}
	load := properties["LoadState"]
	if load == "not-found" && properties["ActiveState"] == "inactive" {
		return nil
	}
	if err != nil {
		return err
	}
	if allowOwned && load == "loaded" && properties["FragmentPath"] == file {
		return nil
	}
	return fmt.Errorf("systemd unit %s already registered or unavailable", name)
}

func (s systemUnits) register(ctx context.Context, name, contents string) error {
	file := filepath.Join(s.directory, name)
	existing, err := os.ReadFile(file)
	if err == nil {
		if string(existing) == contents {
			return nil
		}
		return fmt.Errorf("systemd unit %s already has different contents", name)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Publish a complete root-owned unit without replacing a concurrent file.
	tmp, err := s.call(ctx, true, "", "/usr/bin/mktemp", filepath.Join(s.directory, ".lumiqot-workflow-XXXXXXXX"))
	if err != nil {
		return err
	}
	defer s.call(context.WithoutCancel(ctx), true, "", "/usr/bin/rm", "-f", "--", tmp)
	if _, err := s.call(ctx, true, contents, "/usr/bin/tee", "--", tmp); err != nil {
		return err
	}
	if _, err := s.call(ctx, true, "", "/usr/bin/chmod", "0644", "--", tmp); err != nil {
		return err
	}
	_, err = s.call(ctx, true, "", "/usr/bin/ln", "-T", "--", tmp, file)
	return err
}

func (s systemUnits) remove(ctx context.Context, name, marker string) error {
	file := filepath.Join(s.directory, name)
	if err := s.check(ctx, name, marker, true); err != nil {
		return err
	}
	if _, err := os.Lstat(file); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := s.call(ctx, true, "", "/usr/bin/systemctl", "stop", name); err != nil {
		return err
	}
	if _, err := s.call(ctx, true, "", "/usr/bin/systemctl", "disable", name); err != nil {
		return err
	}
	_, err := s.call(ctx, true, "", "/usr/bin/rm", "--", file)
	return err
}

func (s systemUnits) reload(ctx context.Context) error {
	_, err := s.call(ctx, true, "", "/usr/bin/systemctl", "daemon-reload")
	return err
}

func (s systemUnits) start(ctx context.Context, name string) error {
	_, err := s.call(ctx, true, "", "/usr/bin/systemctl", "start", name)
	return err
}

func (s systemUnits) enable(ctx context.Context, name string) error {
	if state, err := s.call(ctx, false, "", "/usr/bin/systemctl", "is-enabled", name); err == nil && state == "enabled" {
		return nil
	}
	_, err := s.call(ctx, true, "", "/usr/bin/systemctl", "enable", name)
	return err
}

func (s systemUnits) restart(ctx context.Context, name string) error {
	_, err := s.call(ctx, true, "", "/usr/bin/systemctl", "restart", name)
	return err
}
