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
}

type systemUnits struct {
	directory string
	call      func(context.Context, bool, string, string, ...string) (string, error)
}

func unitName(id, service string) string {
	return "lumiqot-workflow-" + id + "-" + service + ".service"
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

func renderUnit(cfg *Installation, dir, name, executable string, argv []literal) string {
	// systemd restricts characters in the first word. nice -n 0 execs the
	// program unchanged and accepts the package path as an ordinary argument.
	command := []string{"/usr/bin/nice", "-n", "0", "--", unitQuote(executable)}
	for _, arg := range argv[1:] {
		if arg == ";" {
			command = append(command, `\;`)
		} else {
			command = append(command, unitQuote(string(arg)))
		}
	}
	return fmt.Sprintf(`# %s
[Unit]
Description=Lumiqot Workflow %s
Wants=docker.service
After=docker.service lumiqo-nats.service

[Service]
Type=exec
User=%d
WorkingDirectory=%s
Environment=%s
Environment=%s
Environment=%s
EnvironmentFile=%s
ExecStart=:%s
Restart=on-failure
RestartSec=5s
UMask=0077
NoNewPrivileges=yes

[Install]
WantedBy=multi-user.target
`, cfg.marker(), name, cfg.UID, strings.ReplaceAll(filepath.Join(dir, "program"), "%", "%%"),
		unitQuote("LUMIQOT_WORKFLOW_CONFIG="+filepath.Join(dir, recordName)),
		unitQuote("LUMIQOT_WORKFLOW_STATE_DIR="+cfg.StateDirectory),
		unitQuote("PATH="+workflowPath(cfg.Home)), natsEnvironmentPath(cfg.UID), strings.Join(command, " "))
}

func workflowPath(home string) string {
	return "/opt/lumiqo/environment/current/bin:" + filepath.Join(home, ".local/bin") + ":/usr/local/bin:/usr/bin:/bin"
}

func unitExecutable(program, executable, home string) (string, error) {
	if filepath.IsAbs(executable) {
		return executable, nil
	}
	if strings.Contains(executable, "/") {
		return filepath.Join(program, executable), nil
	}
	for _, dir := range filepath.SplitList(workflowPath(home)) {
		candidate := filepath.Join(dir, executable)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("service executable %q not found in Workflow PATH; provide an absolute or package-relative path", executable)
}

func systemCall(ctx context.Context, privileged bool, input string, binary string, args ...string) (string, error) {
	if privileged && os.Geteuid() != 0 {
		args = append([]string{"--", binary}, args...)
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
