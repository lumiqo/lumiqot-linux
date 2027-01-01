package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/lumiqo/lumiqot-linux/internal/hooks"
)

// Artifactdex, Taskdex, Testdex and Diffdex keep SQLite indexes of the Worker heads.
// Short event hooks apply single repository events with `index update --event`.
// Everything slow (the first build, rebuilds after a CLI changes, reconcile)
// runs in lumiqot-index.service, never inside a hook.

//go:embed lumiqot-index.service
var indexMaintainService []byte

//go:embed lumiqot-index.timer
var indexMaintainTimer []byte

//go:embed lumiqot-ops.service
var opsServiceUnit []byte

//go:embed lumiqot-ops.timer
var opsTimerUnit []byte

const (
	indexService    = "lumiqot-index.service"
	indexTimer      = "lumiqot-index.timer"
	indexHookMarker = "# lumiqot-managed-index-hook"
	indexUsage      = `  lumiqot index maintain [--rebuild]          Build or repair the heads indexes (run by lumiqot-index.timer)
`
)

var (
	indexDexes  = []string{"artifactdex", "taskdex", "testdex", "diffdex"}
	indexEvents = []string{"repository.synced", "repository.removed", "repository.renamed"}
)

// diffdex is built from a private repository, so releases made without access
// to it do not contain the CLI. Its hooks and maintenance apply only when the
// executable is present; the others are always expected.
func indexOptional(dex string) bool { return dex == "diffdex" }

func cliInstalled(cliDir, dex string) bool {
	info, err := os.Stat(filepath.Join(cliDir, dex))
	return err == nil && info.Mode().IsRegular()
}

func indexHookName(dex string) string { return "lumiqot-" + dex + "-index" }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// The CLIs use different overrides for the same offline Worker query.
func indexWorkerEnv(cliDir, dex, config string) []string {
	workerKey, configKey := "GHM_WORKER", "GHM_CONFIG"
	if dex != "artifactdex" {
		workerKey = strings.ToUpper(dex) + "_WORKER"
		configKey = workerKey + "_CONFIG"
	}
	return []string{workerKey + "=" + filepath.Join(cliDir, "lumiqo-worker"), configKey + "=" + config}
}

func indexHookScript(cliDir, dex, config string) []byte {
	var exports strings.Builder
	for _, entry := range indexWorkerEnv(cliDir, dex, config) {
		key, value, _ := strings.Cut(entry, "=")
		fmt.Fprintf(&exports, "export %s=%s\n", key, shellQuote(value))
	}
	return []byte("#!/bin/sh\n" + indexHookMarker + ": installed by lumiqot lifecycle start; it is replaced and removed automatically.\n" +
		"# Add your own hook under a different name instead of editing this file.\n" +
		"# The event JSON stays on stdin; a nonzero exit makes the hooks service retry.\n" +
		exports.String() + "exec " + shellQuote(filepath.Join(cliDir, dex)) + " index update --event\n")
}

func isManagedHook(path, marker string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if len(data) > 1024 {
		data = data[:1024]
	}
	return bytes.Contains(data, []byte(marker)), nil
}

// installIndexHooks registers the update hooks, idempotently. Files that this
// function did not write are left untouched.
func installIndexHooks(root, cliDir string, warn io.Writer) error {
	var errs []error
	for _, event := range indexEvents {
		dir := filepath.Join(root, event)
		if err := os.MkdirAll(dir, 0700); err != nil {
			errs = append(errs, err)
			continue
		}
		for _, dex := range indexDexes {
			path := filepath.Join(dir, indexHookName(dex))
			want := indexHookScript(cliDir, dex, filepath.Join(filepath.Dir(root), "worker.json"))
			managed, err := isManagedHook(path, indexHookMarker)
			if indexOptional(dex) && !cliInstalled(cliDir, dex) {
				// An older release without the CLI must not leave a hook that fails forever.
				if managed {
					if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
						errs = append(errs, err)
					}
				}
				continue
			}
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				errs = append(errs, err)
				continue
			case !managed:
				fmt.Fprintf(warn, "keeping user-installed %s\n", path)
				continue
			}
			if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, want) {
				if info, err := os.Stat(path); err == nil && info.Mode().Perm() == 0755 {
					continue
				}
			}
			errs = append(errs, writeExecutable(dir, path, want))
		}
	}
	return errors.Join(errs...)
}

func writeExecutable(dir, path string, contents []byte) error {
	file, err := os.CreateTemp(dir, ".hook-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(contents)
	if err := errors.Join(writeErr, file.Chmod(0755), file.Close()); err != nil {
		return err
	}
	// Hidden names are ignored by the hooks service until the rename.
	return os.Rename(file.Name(), path)
}

// removeIndexHooks deletes only the hooks that installIndexHooks wrote.
func removeIndexHooks(root string) error {
	var errs []error
	for _, event := range indexEvents {
		for _, dex := range indexDexes {
			path := filepath.Join(root, event, indexHookName(dex))
			managed, err := isManagedHook(path, indexHookMarker)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				errs = append(errs, err)
			} else if managed {
				if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, err)
				}
			}
		}
	}
	return errors.Join(errs...)
}

// stateDir holds the per-CLI build stamps.
func indexStateDir(home string) string {
	base := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "lumiqot", "index")
}

type indexStamp struct {
	// Version is the SHA-256 of the CLI executable that built the index.
	Version string `json:"version"`
	// Fingerprint identifies the CLI's content independently of packaging
	// noise (zip timestamps of a .pyz). Empty in stamps written before it existed.
	Fingerprint string    `json:"fingerprint,omitempty"`
	BuiltAt     time.Time `json:"built_at"`
}

// fileFingerprint hashes a CLI's content. For zip archives (a .pyz with a
// shebang prefix) only the shebang line and each entry's name, mode, size and
// CRC are hashed, so repackaging identical sources with new timestamps keeps
// the fingerprint. Anything else falls back to the whole-file SHA-256.
func fileFingerprint(path string) (string, error) {
	digest, err := fileDigest(path)
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return digest, nil
	}
	head := make([]byte, 256)
	n, _ := f.ReadAt(head, 0)
	head = head[:n]
	if !bytes.HasPrefix(head, []byte("#!")) {
		head = nil
	} else if i := bytes.IndexByte(head, '\n'); i >= 0 {
		head = head[:i]
	}
	entries := make([]string, 0, len(zr.File))
	for _, e := range zr.File {
		entries = append(entries, fmt.Sprintf("%s\x00%o\x00%d\x00%08x", e.Name, e.Mode(), e.UncompressedSize64, e.CRC32))
	}
	sort.Strings(entries)
	h := sha256.New()
	h.Write(head)
	for _, e := range entries {
		h.Write([]byte("\n" + e))
	}
	return "zip:" + hex.EncodeToString(h.Sum(nil)), nil
}

func readIndexStamp(stateDir, dex string) (indexStamp, bool) {
	var stamp indexStamp
	data, err := os.ReadFile(filepath.Join(stateDir, dex+".json"))
	if err != nil || json.Unmarshal(data, &stamp) != nil || stamp.Version == "" {
		return indexStamp{}, false
	}
	return stamp, true
}

// indexSwitched reports whether artifactdex's heads index has been built
// successfully, which is the condition for retiring the legacy scan timer.
func indexSwitched(home string) bool {
	_, ok := readIndexStamp(indexStateDir(home), "artifactdex")
	return ok
}

func writeIndexStamp(stateDir, dex string, stamp indexStamp) error {
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return err
	}
	data, err := json.Marshal(stamp)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(stateDir, ".stamp-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(stateDir, dex+".json"))
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func indexWorkerConfig(home string) string {
	config := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		config = filepath.Join(home, ".config")
	}
	return filepath.Join(config, "lumiqot", "worker.json")
}

// indexHeadsPath uses ~/.local/heads unless heads_path or a custom state_dir is set.
func indexHeadsPath(home string) string {
	return configuredHeadsPath(home, indexWorkerConfig(home))
}

func configuredHeadsPath(home, path string) string {
	var settings struct {
		HeadsPath string `json:"heads_path"`
		StateDir  string `json:"state_dir"`
	}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &settings)
	}
	if filepath.IsAbs(settings.HeadsPath) {
		return settings.HeadsPath
	}
	return defaultHeadsPath(home, settings.StateDir)
}

func defaultHeadsPath(home, state string) string {
	state = filepath.Clean(state)
	if filepath.IsAbs(state) && state != filepath.Join(home, ".local/share/lumiqot/worker") {
		return filepath.Join(filepath.Dir(state), "heads")
	}
	return filepath.Join(home, ".local", "heads")
}

// headsHaveCheckouts reports whether the Worker has populated heads with at
// least one <owner>/<repo> checkout. Until then an index would be empty.
func headsHaveCheckouts(heads string) bool {
	owners, err := os.ReadDir(heads)
	if err != nil {
		return false
	}
	for _, owner := range owners {
		if strings.HasPrefix(owner.Name(), ".") {
			continue
		}
		repos, err := os.ReadDir(filepath.Join(heads, owner.Name()))
		if err != nil {
			continue
		}
		for _, repo := range repos {
			if _, err := os.Lstat(filepath.Join(heads, owner.Name(), repo.Name(), ".git")); err == nil {
				return true
			}
		}
	}
	return false
}

type indexMaintainer struct {
	home, cliDir string
	out          io.Writer
	// retire is called once artifactdex's index has been built from heads.
	retire func(context.Context) error
}

// maintain builds each index the first time and whenever its CLI changed, and
// reconciles the others. It never writes an index while heads are empty or
// while the CLI cannot maintain one, so that an older Worker or CLI cannot
// replace a working index with an empty one.
func (m indexMaintainer) maintain(ctx context.Context, forceRebuild bool) error {
	stateDir := indexStateDir(m.home)
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(stateDir, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		fmt.Fprintln(m.out, "another index maintenance is running; skipping")
		return nil
	}
	heads := indexHeadsPath(m.home)
	if !headsHaveCheckouts(heads) {
		fmt.Fprintf(m.out, "heads %s have no checkouts yet; waiting for the Worker's initial sync\n", heads)
		return nil
	}
	var errs []error
	for _, dex := range indexDexes {
		if err := m.maintainOne(ctx, stateDir, dex, forceRebuild); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", dex, err))
		}
	}
	return errors.Join(errs...)
}

func (m indexMaintainer) run(ctx context.Context, timeout time.Duration, cli string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, args...)
	cmd.Stdout, cmd.Stderr = m.out, m.out
	cmd.Dir = m.home
	cmd.Env = append(cmd.Environ(), indexWorkerEnv(m.cliDir, filepath.Base(cli), indexWorkerConfig(m.home))...)
	cmd.WaitDelay = 10 * time.Second
	return cmd.Run()
}

func (m indexMaintainer) maintainOne(ctx context.Context, stateDir, dex string, forceRebuild bool) error {
	cli := filepath.Join(m.cliDir, dex)
	if indexOptional(dex) && !cliInstalled(m.cliDir, dex) {
		fmt.Fprintf(m.out, "%s: not installed in this release; skipping\n", dex)
		return nil
	}
	version, err := fileDigest(cli)
	if err != nil {
		return err
	}
	if err := m.run(ctx, time.Minute, cli, "index", "--help"); err != nil {
		fmt.Fprintf(m.out, "%s: this CLI cannot maintain an index yet; leaving it alone\n", dex)
		return nil
	}
	fingerprint, err := fileFingerprint(cli)
	if err != nil {
		return err
	}
	stamp, ok := readIndexStamp(stateDir, dex)
	action := "reconcile"
	switch {
	case forceRebuild || !ok:
		action = "rebuild"
	case stamp.Fingerprint != "":
		// Rebuilding resets the Updates cursor, so only rebuild on real changes.
		if stamp.Fingerprint != fingerprint {
			action = "rebuild"
		}
	case stamp.Version != version && fingerprint != version:
		// Legacy stamp of a repackaged archive: its content cannot be compared,
		// so keep the index and adopt the fingerprint below.
	case stamp.Version != version:
		action = "rebuild"
	}
	fmt.Fprintf(m.out, "%s: index %s\n", dex, action)
	if err := m.run(ctx, 2*time.Hour, cli, "index", action); err != nil {
		if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == 75 {
			return fmt.Errorf("index %s is waiting for heads content (retry later)", action)
		}
		return fmt.Errorf("index %s: %w", action, err)
	}
	if action == "rebuild" {
		if err := writeIndexStamp(stateDir, dex, indexStamp{Version: version, Fingerprint: fingerprint, BuiltAt: time.Now().UTC()}); err != nil {
			return err
		}
	} else if stamp.Fingerprint != fingerprint || stamp.Version != version {
		// Compatible index kept: record the new binary without resetting it.
		stamp.Version, stamp.Fingerprint = version, fingerprint
		if err := writeIndexStamp(stateDir, dex, stamp); err != nil {
			return err
		}
	}
	if dex == "artifactdex" && m.retire != nil {
		return m.retire(ctx)
	}
	return nil
}

const legacyArtifactScanTimer = "lumiqot-artifactdex.timer"

func userUnitDir(home string) string {
	config := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		config = filepath.Join(home, ".config")
	}
	return filepath.Join(config, "systemd", "user")
}

// retireLegacyArtifactScan stops the old every-minute full scan and removes
// its units. It is a no-op once they are gone.
func retireLegacyArtifactScan(ctx context.Context, home string) error {
	dir := userUnitDir(home)
	var present []string
	for _, unit := range []string{legacyArtifactScanTimer, "lumiqot-artifactdex.service"} {
		if _, err := os.Lstat(filepath.Join(dir, unit)); err == nil {
			present = append(present, unit)
		}
	}
	if len(present) == 0 {
		return nil
	}
	if _, err := systemctl(ctx, "disable", "--now", "--", legacyArtifactScanTimer); err != nil {
		return err
	}
	if _, err := systemctl(ctx, "stop", "--", "lumiqot-artifactdex.service"); err != nil {
		return err
	}
	for _, unit := range present {
		if err := os.Remove(filepath.Join(dir, unit)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	_, err := systemctl(ctx, "daemon-reload")
	return err
}

// enableIndexMaintenance registers the hooks and the maintenance timer. The
// legacy artifact scan keeps running until the new index has been built.
func enableIndexMaintenance(ctx context.Context, home, root string) error {
	hooksRoot, err := hooks.DefaultRoot()
	if err != nil {
		return err
	}
	if err := installIndexHooks(hooksRoot, filepath.Join(root, "current", "libexec", "lumiqot"), os.Stderr); err != nil {
		return err
	}
	opsPresent := cliInstalled(filepath.Join(root, "current", "libexec", "lumiqot"), opsBinary)
	// The hooks are replaced before anything else so that an event delivered
	// from now on reaches lumiqo-ops; a stale script of an earlier release fails
	// and is retried by the hooks service.
	if err := installOpsHooks(hooksRoot, filepath.Join(root, "current", "bin", "lumiqot"), opsPresent, os.Stderr); err != nil {
		return err
	}
	if indexSwitched(home) {
		if err := retireLegacyArtifactScan(ctx, home); err != nil {
			return err
		}
	} else if err := enableArtifactScan(ctx); err != nil {
		return err
	}
	if err := registerUnit(ctx, indexService, indexMaintainService); err != nil {
		return err
	}
	if err := registerUnit(ctx, indexTimer, indexMaintainTimer); err != nil {
		return err
	}
	if _, err := systemctl(ctx, "enable", "--", indexTimer); err != nil {
		return err
	}
	// Restarting re-arms the first run for after activation, so that a new
	// release rebuilds promptly instead of at the next interval.
	if _, err = systemctl(ctx, "restart", "--", indexTimer); err != nil {
		return err
	}
	return enableOpsTimer(ctx, home, opsPresent)
}

// enableOpsTimer runs the lumiqo-ops queue. A release without lumiqo-ops
// removes the timer of an earlier one.
func enableOpsTimer(ctx context.Context, home string, present bool) error {
	if !present {
		return disableOpsTimer(ctx, home)
	}
	if err := registerUnit(ctx, opsService, opsServiceUnit); err != nil {
		return err
	}
	if err := registerUnit(ctx, opsTimer, opsTimerUnit); err != nil {
		return err
	}
	if _, err := systemctl(ctx, "enable", "--", opsTimer); err != nil {
		return err
	}
	_, err := systemctl(ctx, "restart", "--", opsTimer)
	return err
}

// disableOpsTimer stops the timer and keeps the queue and the unit files.
// It does nothing when the timer was never registered.
func disableOpsTimer(ctx context.Context, home string) error {
	if _, err := os.Lstat(filepath.Join(userUnitDir(home), opsTimer)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	_, err := systemctl(ctx, "disable", "--now", "--", opsTimer)
	return err
}

// disableIndexMaintenance is the inverse of enableIndexMaintenance for the
// outgoing release. Indexes stay in place; reconcile repairs them later.
func disableIndexMaintenance(ctx context.Context) error {
	hooksRoot, err := hooks.DefaultRoot()
	if err != nil {
		return err
	}
	home, homeErr := os.UserHomeDir()
	err = errors.Join(homeErr, removeIndexHooks(hooksRoot), removeOpsHooks(hooksRoot))
	_, stopErr := systemctl(ctx, "disable", "--now", "--", indexTimer)
	var opsErr error
	if homeErr == nil {
		opsErr = disableOpsTimer(ctx, home)
	}
	return errors.Join(err, stopErr, opsErr)
}

func indexCommand(args []string) error {
	rebuild := false
	switch {
	case len(args) == 1 && args[0] == "maintain":
	case len(args) == 2 && args[0] == "maintain" && args[1] == "--rebuild":
		rebuild = true
	default:
		return fmt.Errorf("%w: see lumiqot --help", errUsage)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
	defer cancel()
	m := indexMaintainer{
		home:   home,
		cliDir: filepath.Join(packageRoot, "current", "libexec", "lumiqot"),
		out:    os.Stdout,
		retire: func(ctx context.Context) error { return retireLegacyArtifactScan(ctx, home) },
	}
	return m.maintain(ctx, rebuild)
}
