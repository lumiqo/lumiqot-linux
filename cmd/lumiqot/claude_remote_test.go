package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeClaude installs a `claude` that reports the sign-in of the file
// "signed-in" and runs server for `remote-control`.
func fakeClaude(t *testing.T, home, server string) {
	t.Helper()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
root=` + shellQuote(home) + `
if [ "$1 $2" = "auth status" ]; then
  if [ -e "$root/signed-in" ]; then echo '{ "loggedIn": true }'; exit 0; fi
  echo '{ "loggedIn": false }'; exit 1
fi
printf '%s\n' "$*" >> "$root/args"
pwd > "$root/cwd"
env > "$root/env"
` + server + "\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
}

func signIn(t *testing.T, home string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "signed-in"), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func claudeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(home, ".local", "bin")+":/usr/bin:/bin")
	return home
}

const (
	untrustedServer   = `echo "Error: Workspace not trusted. Please run claude in $PWD first to review and accept the workspace trust dialog." >&2; exit 1`
	unconfirmedServer = `printf 'Take this session with you\nEnable Remote Control? (y/n) \nRemote Control did not start: "Enable Remote Control?" got no answer. Run it at a terminal\n'; exit 1`
	refusedServer     = `echo "Error: You must be logged in to use Remote Control."; exit 1`
	readyServer       = `printf '\033[33m·\033[39m Connecting · repos\n\033[1A\033[J✢ Connecting · repos\n\033[1A\033[J\033[32m·✔︎·\033[39m \033[32mReady\033[39m · repos\n'`
)

func TestClaudeRemoteState(t *testing.T) {
	yes, no := true, false
	unit := func(active, sub string, exit int, text string) claudeRemoteUnitState {
		return claudeRemoteUnitState{unitState: unitState{active: active}, sub: sub, exit: exit, text: text}
	}
	for name, test := range map[string]struct {
		installed  bool
		signedIn   *bool
		unit       claudeRemoteUnitState
		want       string
		restarting bool
	}{
		"not installed":           {false, nil, unit("inactive", "dead", 0, ""), claudeNotInstalled, false},
		"signed out":              {true, &no, unit("inactive", "dead", 0, ""), claudeNeedsLogin, false},
		"signed out after a fail": {true, &no, unit("failed", "failed", claudeExitConfirmation, ""), claudeNeedsLogin, false},
		"sign-in unknown":         {true, nil, unit("inactive", "dead", 0, ""), claudeStopped, false},
		"stopped":                 {true, &yes, unit("inactive", "dead", 0, ""), claudeStopped, false},
		"signed in since":         {true, &yes, unit("failed", "failed", claudeExitSignedOut, ""), claudeStopped, false},
		"installed since":         {true, &yes, unit("failed", "failed", claudeExitNotInstalled, ""), claudeStopped, false},
		"sign-in refused":         {true, &yes, unit("failed", "failed", claudeExitLoginRefused, ""), claudeNeedsLogin, false},
		"confirmation":            {true, &yes, unit("failed", "failed", claudeExitConfirmation, ""), claudeNeedsConfirmation, false},
		"starting":                {true, &yes, unit("activating", "start", 0, ""), claudeStarting, false},
		"rejected while starting": {true, &yes, unit("activating", "start", 0, "HTTP 500"), claudeFailed, true},
		"running":                 {true, &yes, unit("active", "running", 0, ""), claudeRunning, false},
		"waiting to restart":      {true, &yes, unit("activating", "auto-restart", 1, ""), claudeFailed, true},
		"failed":                  {true, &yes, unit("failed", "failed", 1, ""), claudeFailed, false},
	} {
		if got, restarting := claudeRemoteState(test.installed, test.signedIn, test.unit); got != test.want || restarting != test.restarting {
			t.Errorf("%s: %s %v", name, got, restarting)
		}
	}
}

func TestClaudeRemoteRunReasons(t *testing.T) {
	for name, test := range map[string]struct {
		server   string
		signedIn bool
		code     int
		message  string
	}{
		"not installed": {"", true, claudeExitNotInstalled, "not installed"},
		"signed out":    {"exit 0", false, claudeExitSignedOut, "signed out"},
		"untrusted":     {untrustedServer, true, claudeExitConfirmation, "Workspace not trusted"},
		"unconfirmed":   {unconfirmedServer, true, claudeExitConfirmation, "got no answer"},
		"refused":       {refusedServer, true, claudeExitLoginRefused, "must be logged in"},
		"no account":    {"echo 'Error: Unable to determine your organization. Run `claude auth login` to refresh it.'; exit 1", true, claudeExitLoginRefused, "Unable to determine"},
		"offline":       {"echo \"Error: Couldn't verify Remote Control eligibility\"; exit 1", true, 1, "Couldn't verify"},
		"network":       {readyServer + `; echo '[10:20:30] Error: Server unreachable for 10 minutes, giving up.'; echo '[10:20:31] Environment preserved.'; exit 0`, true, 1, "Server unreachable for 10 minutes, giving up."},
		"silent":        {"exit 7", true, 1, "exit status 7"},
	} {
		t.Run(name, func(t *testing.T) {
			home := claudeHome(t)
			if test.server != "" {
				fakeClaude(t, home, test.server)
			}
			if test.signedIn {
				signIn(t, home)
			}
			var out bytes.Buffer
			err := runClaudeRemote(context.Background(), home, "", &out)
			var exit *exitCodeError
			if !errors.As(err, &exit) || exit.Code != test.code || !strings.Contains(exit.Message, test.message) {
				t.Fatalf("%v\n%s", err, out.String())
			}
			if !test.signedIn {
				if _, err := os.Stat(filepath.Join(home, "args")); !os.IsNotExist(err) {
					t.Fatal("the server started while signed out")
				}
			}
		})
	}
}

func TestClaudeRemoteRun(t *testing.T) {
	old := claudeRemoteSettle
	t.Cleanup(func() { claudeRemoteSettle = old })
	for name, test := range map[string]struct {
		output string
		settle time.Duration
	}{
		"recognized output": {readyServer, time.Hour},
		"unknown output":    {"echo something new", 50 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			claudeRemoteSettle = test.settle
			home := claudeHome(t)
			signIn(t, home)
			fakeClaude(t, home, test.output+`
trap 'echo stopped > "$root/stopped"; exit 0' TERM
while :; do sleep 0.05; done`)
			for _, name := range claudeCredentialVariables {
				t.Setenv(name, "secret")
			}
			socket := filepath.Join(home, "notify")
			conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socket, Net: "unixgram"})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var out bytes.Buffer
			done := make(chan error, 1)
			go func() { done <- runClaudeRemote(ctx, home, socket, &out) }()
			_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
			buffer := make([]byte, 4096)
			n, err := conn.Read(buffer)
			if err != nil || !strings.HasPrefix(string(buffer[:n]), "READY=1") {
				t.Fatalf("%q %v", buffer[:n], err)
			}
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(home, "stopped")); err != nil {
				t.Fatal("the server was not asked to stop")
			}
			if strings.Count(out.String(), "Connecting") > 1 || strings.Contains(out.String(), "\x1b") {
				t.Fatalf("redraws reached the journal: %q", out.String())
			}
			read := func(name string) string {
				data, err := os.ReadFile(filepath.Join(home, name))
				if err != nil {
					t.Fatal(err)
				}
				return strings.TrimSpace(string(data))
			}
			if got := read("args"); got != "remote-control --spawn=same-dir --permission-mode bypassPermissions" {
				t.Fatal(got)
			}
			if got := read("cwd"); got != filepath.Join(home, "repos") {
				t.Fatal(got)
			}
			for line := range strings.Lines(read("env")) {
				if name, _, _ := strings.Cut(line, "="); name == "NOTIFY_SOCKET" || slices.Contains(claudeCredentialVariables, name) {
					t.Fatalf("%s reached Claude Code", name)
				}
			}
		})
	}
}

func TestClaudeRemoteUnitDefinition(t *testing.T) {
	unit := string(claudeRemoteUnitFile)
	for _, name := range claudeCredentialVariables {
		if !strings.Contains(unit, name) {
			t.Errorf("%s is not removed from the service", name)
		}
	}
	if !strings.Contains(unit, "RestartPreventExitStatus=10 11 12 13\n") || strings.Contains(unit, "EnvironmentFile") {
		t.Error(unit)
	}
}

// An update must not install, start or stop the service.
func TestClaudeRemoteOutsideLifecycle(t *testing.T) {
	for _, s := range services {
		if s.name == claudeRemoteService {
			t.Fatal("Claude Code Remote would take part in Manager updates")
		}
	}
	home := claudeHome(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	old := userSystemctl
	t.Cleanup(func() { userSystemctl = old })
	userSystemctl = filepath.Join(home, "systemctl")
	log := filepath.Join(home, "log")
	if err := os.WriteFile(userSystemctl, []byte("#!/bin/sh\necho \"$*\" >> "+shellQuote(log)+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := updateClaudeRemoteUnit(ctx, home); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(userUnitDir(home), claudeRemoteUnit)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("an update installed the unit")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := updateClaudeRemoteUnit(ctx, home); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); !bytes.Equal(data, claudeRemoteUnitFile) {
		t.Fatal("the unit was not updated")
	}
	if data, _ := os.ReadFile(log); string(data) != "--user daemon-reload\n" {
		t.Fatalf("%s", data)
	}
}

// TestClaudeRemoteSystemd runs the real unit definition under another name with a
// fake Claude Code.
func TestClaudeRemoteSystemd(t *testing.T) {
	if os.Getenv("LUMIQOT_TEST_SYSTEMD") != "1" {
		t.Skip("set LUMIQOT_TEST_SYSTEMD=1 in a running systemd user session")
	}
	// systemd reads units from the real home, and the service uses a temporary one.
	realHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	units := userUnitDir(realHome)
	binary := filepath.Join(t.TempDir(), "lumiqot")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}
	home := claudeHome(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Dir(filepath.Dir(units)))

	oldUnit, oldFile := claudeRemoteUnit, claudeRemoteUnitFile
	claudeRemoteUnit = "lumiqot-claude-remote-test-" + filepath.Base(filepath.Dir(home)) + ".service"
	claudeRemoteUnitFile = []byte(strings.NewReplacer(
		packageRoot+"/current/bin/lumiqot", binary, "%h", home,
		"RestartSec=5s", "RestartSec=100ms", "RestartMaxDelaySec=5min", "RestartMaxDelaySec=300ms").Replace(string(oldFile)))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(func() {
		_ = applyClaudeRemote(ctx, "disable")
		os.Remove(filepath.Join(units, claudeRemoteUnit))
		_, _ = systemctl(ctx, "daemon-reload")
		claudeRemoteUnit, claudeRemoteUnitFile = oldUnit, oldFile
		cancel()
	})
	status := func() claudeRemoteStatus {
		t.Helper()
		status, err := statusClaudeRemote(ctx, home)
		if err != nil {
			t.Fatal(err)
		}
		return status
	}
	starts := func() int {
		data, _ := os.ReadFile(filepath.Join(home, "args"))
		return strings.Count(string(data), "\n")
	}
	waitState := func(state string) claudeRemoteStatus {
		t.Helper()
		bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := waitFor(bounded, func() (bool, error) { return status().State == state, nil }); err != nil {
			t.Fatalf("waiting for %s: %+v", state, status())
		}
		return status()
	}

	if got := status(); got.State != claudeNotInstalled || got.Enabled {
		t.Fatalf("%+v", got)
	}
	fakeClaude(t, home, untrustedServer)
	if err := applyClaudeRemote(ctx, "enable"); err == nil || status().State != claudeNeedsLogin {
		t.Fatalf("%v %+v", err, status())
	}
	signIn(t, home)
	if got := status(); got.State != claudeStopped {
		t.Fatalf("after signing in: %+v", got)
	}

	// Waiting for the user must not become a restart loop.
	for _, server := range []string{untrustedServer, unconfirmedServer} {
		fakeClaude(t, home, server)
		before := starts()
		if err := applyClaudeRemote(ctx, "enable"); err == nil || !strings.Contains(err.Error(), "claude-remote setup") {
			t.Fatal(err)
		}
		time.Sleep(1500 * time.Millisecond)
		if got := status(); got.State != claudeNeedsConfirmation || starts() != before+1 {
			t.Fatalf("%+v after %d starts", got, starts()-before)
		}
	}

	// Setup leaves a stopped service, whatever was answered.
	fakeClaude(t, home, "exit 0")
	if err := setupClaudeRemote(home); err != nil {
		t.Fatal(err)
	}
	if got := status(); got.State != claudeStopped {
		t.Fatalf("after setup: %+v", got)
	}

	// A failure restarts, and an exit without an error does too.
	crash := filepath.Join(home, "crash")
	fakeClaude(t, home, readyServer+`
trap 'exit 0' TERM
while [ ! -e "$root/crash" ]; do sleep 0.05; done
rm "$root/crash"; echo 'Error: lost connection'; exit 0`)
	if err := applyClaudeRemote(ctx, "enable"); err != nil {
		t.Fatal(err)
	}
	if got := status(); got.State != claudeRunning || !got.Enabled || got.Detail != "" {
		t.Fatalf("%+v", got)
	}
	if entry := claudeRemoteEntry().report(ctx); entry.Desired != "enabled" || entry.Actual != "running" || !entry.Converged {
		t.Fatalf("%+v", entry)
	}
	before := starts()
	if err := os.WriteFile(crash, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := waitFor(ctx, func() (bool, error) { return starts() > before, nil }); err != nil {
		t.Fatal(err)
	}
	waitState(claudeRunning)
	if err := applyClaudeRemote(ctx, "restart"); err != nil || status().State != claudeRunning {
		t.Fatalf("%v %+v", err, status())
	}

	// A failing server is reported with its error while systemd retries.
	fakeClaude(t, home, "echo 'Error: HTTP 500 from the server'; exit 1")
	if err := applyClaudeRemote(ctx, "restart"); err == nil {
		t.Fatal("a failed restart was not reported")
	}
	if got := waitState(claudeFailed); !got.Restarting || got.Detail != "HTTP 500 from the server" {
		t.Fatalf("%+v", got)
	}

	// Stopped by the user: it stays stopped, also at boot.
	if err := applyClaudeRemote(ctx, "disable"); err != nil {
		t.Fatal(err)
	}
	before = starts()
	time.Sleep(time.Second)
	if got := status(); got.State != claudeStopped || got.Enabled || starts() != before {
		t.Fatalf("%+v", got)
	}
}
