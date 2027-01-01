package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed lumiqot-claude-remote.service
var claudeRemoteUnitFile []byte

const claudeRemoteService = "claude-remote"

// Tests use another unit name.
var claudeRemoteUnit = "lumiqot-claude-remote.service"

const claudeRemoteUsage = `  lumiqot claude-remote status --json         Report the state of Claude Code Remote
  lumiqot claude-remote setup                 Answer the first confirmations of Claude Code in this terminal
`

// States of Claude Code Remote.
const (
	claudeNotInstalled      = "not_installed"
	claudeNeedsLogin        = "needs_login"
	claudeNeedsConfirmation = "needs_confirmation"
	claudeStopped           = "stopped"
	claudeStarting          = "starting"
	claudeRunning           = "running"
	claudeFailed            = "failed"
)

// Exit codes of `claude-remote run`. The unit does not restart after them, and
// systemd keeps them until the next start, so no other record is needed.
const (
	claudeExitNotInstalled = 10
	claudeExitSignedOut    = 11
	claudeExitConfirmation = 12
	// Claude Code is signed in, but Remote Control refused that sign-in.
	claudeExitLoginRefused = 13
)

// Remote Control refuses to start with these credentials. They belong to other
// uses, such as the Worker's Docker Profiles.
var claudeCredentialVariables = []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"}

// claudeRemoteSettle is how long the server must survive without an error
// before it counts as started when its output is not recognized.
var claudeRemoteSettle = 10 * time.Second

func claudeRemoteEnvironment() []string {
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "NOTIFY_SOCKET" || slices.Contains(claudeCredentialVariables, name)
	})
}

// claudeRemoteDirectory is where sessions work. Trust for the home directory is
// never saved by Claude Code, so a service cannot use it.
func claudeRemoteDirectory(home string) string { return filepath.Join(home, "repos") }

// Sessions get the permissions of the other agents on the host; see
// docs/SECURITY_MODEL.md of lumiqo-worker.
func claudeRemoteArgs() []string {
	return []string{"remote-control", "--spawn=same-dir", "--permission-mode", "bypassPermissions"}
}

func findClaude(home string) (string, error) {
	if path, err := exec.LookPath("claude"); err == nil {
		return path, nil
	}
	return exec.LookPath(filepath.Join(home, ".local", "bin", "claude"))
}

// claudeSignedIn returns nil when the sign-in cannot be determined.
func claudeSignedIn(ctx context.Context, claude string) *bool {
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(bounded, claude, "auth", "status")
	cmd.Env = claudeRemoteEnvironment()
	cmd.WaitDelay = time.Second
	// It exits with 1 and the same JSON when signed out.
	data, _ := cmd.Output()
	var report struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if json.Unmarshal(data, &report) != nil {
		return nil
	}
	return report.LoggedIn
}

type claudeRemoteStatus struct {
	State string `json:"state"`
	// Enabled means that it starts at boot and after failures.
	Enabled    bool   `json:"enabled"`
	Restarting bool   `json:"restarting,omitempty"`
	LoggedIn   *bool  `json:"loggedIn,omitempty"`
	Directory  string `json:"directory"`
	// Detail is the last error of Claude Code.
	Detail string `json:"detail,omitempty"`
}

type claudeRemoteUnitState struct {
	unitState
	sub, text string
	exit      int
}

func readClaudeRemoteUnit(ctx context.Context) (claudeRemoteUnitState, error) {
	out, err := systemctl(ctx, "show", "-p",
		"LoadState,ActiveState,SubState,UnitFileState,MainPID,ControlGroup,ExecMainStatus,StatusText", "--", claudeRemoteUnit)
	state, err := parseUnitState(out, err)
	result := claudeRemoteUnitState{unitState: state}
	for line := range strings.Lines(out) {
		key, value, _ := strings.Cut(strings.TrimRight(line, "\n"), "=")
		switch key {
		case "SubState":
			result.sub = value
		case "StatusText":
			result.text = value
		case "ExecMainStatus":
			result.exit, _ = strconv.Atoi(value)
		}
	}
	return result, err
}

// claudeRemoteState combines the unit with what is known about Claude Code.
// The unit remembers why the last start ended; a cause that is gone since then
// leaves it stopped.
func claudeRemoteState(installed bool, signedIn *bool, unit claudeRemoteUnitState) (state string, restarting bool) {
	signedOut := signedIn != nil && !*signedIn
	switch unit.active {
	case "active", "reloading":
		return claudeRunning, false
	case "activating":
		if strings.HasPrefix(unit.sub, "auto-restart") {
			return claudeFailed, true
		}
		if unit.text != "" {
			return claudeFailed, true
		}
		return claudeStarting, false
	}
	switch {
	case !installed:
		return claudeNotInstalled, false
	case signedOut:
		return claudeNeedsLogin, false
	case unit.active != "failed":
		return claudeStopped, false
	}
	switch unit.exit {
	case claudeExitNotInstalled, claudeExitSignedOut:
		return claudeStopped, false
	case claudeExitConfirmation:
		return claudeNeedsConfirmation, false
	case claudeExitLoginRefused:
		return claudeNeedsLogin, false
	}
	return claudeFailed, false
}

func statusClaudeRemote(ctx context.Context, home string) (claudeRemoteStatus, error) {
	status := claudeRemoteStatus{Directory: claudeRemoteDirectory(home)}
	unit, err := readClaudeRemoteUnit(ctx)
	if err != nil {
		return status, err
	}
	claude, lookErr := findClaude(home)
	if lookErr == nil {
		status.LoggedIn = claudeSignedIn(ctx, claude)
	}
	status.Enabled = unit.enabled == "enabled"
	status.State, status.Restarting = claudeRemoteState(lookErr == nil, status.LoggedIn, unit)
	if status.State == claudeFailed || status.State == claudeNeedsLogin && unit.exit == claudeExitLoginRefused {
		status.Detail = unit.text
	}
	return status, nil
}

func (s claudeRemoteStatus) problem() error {
	var message string
	switch s.State {
	case claudeRunning:
		return nil
	case claudeNotInstalled:
		message = "Claude Code is not installed"
	case claudeNeedsLogin:
		message = "Claude Code needs a claude.ai sign-in; run claude auth login"
	case claudeNeedsConfirmation:
		message = "Claude Code needs its first confirmation; run lumiqot claude-remote setup"
	default:
		message = "Claude Code Remote is " + s.State + "; see journalctl --user -u " + claudeRemoteUnit
	}
	if s.Detail != "" {
		message += ": " + s.Detail
	}
	return errors.New(message)
}

// claudeRemoteEntry is not part of the lifecycle commands: Manager would roll an
// update back because of a signed-out Claude Code, and updates would end sessions.
// systemd's boot setting is the saved preference.
func claudeRemoteEntry() serviceEntry {
	return serviceEntry{name: claudeRemoteService, report: func(ctx context.Context) serviceStatus {
		unit, err := readClaudeRemoteUnit(ctx)
		report := reportUnitState(ctx, unit.unitState, err, func(context.Context, unitState) (bool, error) { return true, nil })
		if err != nil {
			report.Desired = "unknown"
			return report
		}
		if report.Load == "not-found" {
			// The unit is written by the first start.
			report.Load = ""
		}
		setBootIntent(&report, report.BootEnabled)
		return report
	}, apply: applyClaudeRemote}
}

func applyClaudeRemote(ctx context.Context, action string) error {
	switch action {
	case "disable":
		if err := disableUnitBoot(ctx, claudeRemoteUnit); err != nil {
			return err
		}
		return stopUnit(ctx, claudeRemoteUnit)
	case "stop":
		return stopUnit(ctx, claudeRemoteUnit)
	case "enable", "start", "restart":
	default:
		return errUsage
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if err := registerUnit(ctx, claudeRemoteUnit, claudeRemoteUnitFile); err != nil {
		return err
	}
	if action == "enable" {
		if _, err := systemctl(ctx, "enable", "--", claudeRemoteUnit); err != nil {
			return err
		}
	}
	verb := "start"
	if action == "restart" {
		// One systemd job, so that it also completes when a session requests it.
		verb = "restart"
	}
	_, startErr := systemctl(ctx, verb, "--", claudeRemoteUnit)
	if startErr != nil && ctx.Err() != nil {
		return startErr
	}
	status, err := statusClaudeRemote(ctx, home)
	if err != nil {
		return errors.Join(startErr, err)
	}
	return status.problem()
}

// updateClaudeRemoteUnit gives an installed unit the definition of this release.
// The running server and its sessions continue.
func updateClaudeRemoteUnit(ctx context.Context, home string) error {
	if _, err := os.Stat(filepath.Join(userUnitDir(home), claudeRemoteUnit)); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return registerUnit(ctx, claudeRemoteUnit, claudeRemoteUnitFile)
}

func claudeRemoteCommand(args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	// Desktop starts the terminal command without a login session.
	if os.Getenv("XDG_RUNTIME_DIR") == "" {
		os.Setenv("XDG_RUNTIME_DIR", "/run/user/"+strconv.Itoa(os.Getuid()))
	}
	switch {
	case len(args) == 1 && (args[0] == "--help" || args[0] == "-h"):
		fmt.Print("Usage:\n" + claudeRemoteUsage)
		return nil
	case slices.Equal(args, []string{"status", "--json"}):
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		status, err := statusClaudeRemote(ctx, home)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(status)
	case slices.Equal(args, []string{"setup"}):
		return setupClaudeRemote(home)
	case slices.Equal(args, []string{"run"}):
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runClaudeRemote(ctx, home, os.Getenv("NOTIFY_SOCKET"), os.Stdout)
	}
	return fmt.Errorf("%w: see lumiqot claude-remote --help", errUsage)
}

// setupClaudeRemote runs the server in the user's terminal, where Claude Code
// asks whether to trust the directory and to enable Remote Control, and saves
// the answers itself.
func setupClaudeRemote(home string) error {
	ctx := context.Background()
	unit, err := readClaudeRemoteUnit(ctx)
	if err != nil {
		return err
	}
	if unit.active == "active" {
		return errors.New("Claude Code Remote is already running")
	}
	claude, err := findClaude(home)
	if err != nil {
		return errors.New("Claude Code is not installed")
	}
	if signedIn := claudeSignedIn(ctx, claude); signedIn != nil && !*signedIn {
		return errors.New("Claude Code is signed out; run claude auth login first")
	}
	// A unit that waits for its next restart would compete for the directory.
	if unit.load != "not-found" {
		if err := stopUnit(ctx, claudeRemoteUnit); err != nil {
			return err
		}
	}
	dir := claudeRemoteDirectory(home)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	fmt.Println("Answer the questions of Claude Code. When it shows that Remote Control is ready, press Ctrl+C.\n" +
		"Then start Claude Code Remote in the settings, or with: lumiqot service enable " + claudeRemoteService)
	// Ctrl+C is for the server. A handler, unlike ignoring, is not inherited.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	// The service creates the first session.
	cmd := exec.Command(claude, append(claudeRemoteArgs(), "--no-create-session-in-dir")...)
	cmd.Dir, cmd.Env = dir, claudeRemoteEnvironment()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return &exitCodeError{Code: max(exit.ExitCode(), 1)}
	}
	return err
}

// runClaudeRemote is the main process of the unit. It runs the server without a
// terminal and turns the reasons that need the user into exit codes.
func runClaudeRemote(ctx context.Context, home, notify string, out io.Writer) error {
	fail := func(code int, message string) error {
		_ = notifySystemd(notify, "STATUS="+message)
		return &exitCodeError{Code: code, Message: message}
	}
	claude, err := findClaude(home)
	if err != nil {
		return fail(claudeExitNotInstalled, "Claude Code is not installed")
	}
	if signedIn := claudeSignedIn(ctx, claude); signedIn != nil && !*signedIn {
		return fail(claudeExitSignedOut, "Claude Code is signed out")
	}
	if ctx.Err() != nil {
		return nil
	}
	dir := claudeRemoteDirectory(home)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	log := &claudeRemoteLog{out: out, ready: make(chan struct{})}
	log.onError = func(message string) { _ = notifySystemd(notify, "STATUS="+message) }
	cmd := exec.Command(claude, claudeRemoteArgs()...)
	cmd.Dir, cmd.Env = dir, claudeRemoteEnvironment()
	cmd.Stdout, cmd.Stderr = log, log
	// A process that a session left behind can hold the output open.
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return fail(1, err.Error())
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	settle := time.NewTimer(claudeRemoteSettle)
	defer settle.Stop()
	ready, stop := log.ready, ctx.Done()
	started := func() {
		ready = nil
		_ = notifySystemd(notify, "READY=1\nSTATUS=")
	}
	for {
		select {
		case <-ready:
			started()
		case <-settle.C:
			if ready != nil && log.settled() {
				started()
			}
		case <-stop:
			stop, ready = nil, nil
			_ = cmd.Process.Signal(syscall.SIGTERM)
		case err := <-exited:
			if ctx.Err() != nil {
				return nil
			}
			log.flush()
			code, message := log.reason()
			if message == "" {
				message = "claude remote-control ended"
				if err != nil {
					message += ": " + err.Error()
				}
			}
			return fail(code, message)
		}
	}
}

var (
	terminalSequence  = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)
	claudeTimePrefix  = regexp.MustCompile(`^\[[0-9:. APMapm]+\]\s*`)
	claudeReadyLine   = regexp.MustCompile(`^[^\pL\pN]*(Ready|Connected)\b`)
	claudeFailureLine = regexp.MustCompile(`^(Error:|Exiting in about|Remote Control did not start)`)
)

// Questions and refusals of `claude remote-control` without a terminal.
var (
	claudeConfirmationText = []string{"Workspace not trusted", "Enable Remote Control?"}
	claudeLoginText        = []string{"You must be logged in", "requires a claude.ai subscription",
		"requires claude.ai subscription auth", "requires a full-scope login token", "Run `claude auth login`"}
)

// claudeRemoteLog copies the server's output to the journal. The server redraws
// its status display many times a second, so repeated lines are left out.
type claudeRemoteLog struct {
	out     io.Writer
	ready   chan struct{}
	onError func(string)

	mu                 sync.Mutex
	partial            []byte
	recent             []string
	isReady, isFailing bool
	needs              int
	lastError          string
	lastErrorAt        time.Time
	last               string
}

func (l *claudeRemoteLog) Write(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.partial = append(l.partial, data...)
	for {
		end := bytes.IndexAny(l.partial, "\r\n")
		if end < 0 {
			break
		}
		l.line(string(l.partial[:end]))
		l.partial = l.partial[end+1:]
	}
	if len(l.partial) > 64<<10 {
		l.line(string(l.partial))
		l.partial = nil
	}
	return len(data), nil
}

func (l *claudeRemoteLog) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.line(string(l.partial))
	l.partial = nil
}

func (l *claudeRemoteLog) line(text string) {
	text = strings.TrimSpace(strings.ToValidUTF8(terminalSequence.ReplaceAllString(text, ""), ""))
	if text == "" {
		return
	}
	// The animation changes only the leading symbol.
	key := strings.TrimLeft(text, "·✢✳✶✻✽*+•∙ ")
	if slices.Contains(l.recent, key) {
		return
	}
	l.recent = append(l.recent, key)
	if len(l.recent) > 128 {
		l.recent = l.recent[1:]
	}
	fmt.Fprintln(l.out, text)

	message := claudeTimePrefix.ReplaceAllString(text, "")
	if !l.isReady {
		if claudeReadyLine.MatchString(message) {
			l.isReady = true
			close(l.ready)
			return
		}
		contains := func(part string) bool { return strings.Contains(message, part) }
		if slices.ContainsFunc(claudeConfirmationText, contains) {
			l.needs = claudeExitConfirmation
		} else if slices.ContainsFunc(claudeLoginText, contains) {
			l.needs = claudeExitLoginRefused
		}
	}
	if claudeFailureLine.MatchString(message) {
		l.isFailing = true
		if !strings.HasPrefix(message, "Exiting in about") {
			l.lastError, l.lastErrorAt = strings.TrimSpace(strings.TrimPrefix(message, "Error:")), time.Now()
		} else if l.lastError == "" {
			l.lastError, l.lastErrorAt = l.last, time.Now()
		}
		if !l.isReady && l.onError != nil {
			l.onError(l.lastError)
		}
	}
	l.last = message
}

// settled accepts the server as started unless it has reported an error.
func (l *claudeRemoteLog) settled() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.isReady = l.isReady || !l.isFailing
	return l.isReady
}

// reason explains an exit that nobody requested.
func (l *claudeRemoteLog) reason() (int, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	code, message := 1, l.last
	if l.needs != 0 {
		code = l.needs
	}
	// An older error belongs to a session, not to this exit.
	if l.lastError != "" && time.Since(l.lastErrorAt) < time.Minute {
		message = l.lastError
	}
	return code, message
}
