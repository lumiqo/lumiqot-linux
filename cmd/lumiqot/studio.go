package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed lumiqot-studio.service
var studioUnitFile []byte

const (
	studioUnit = "lumiqot-studio.service"
	// studioUnitMarker is the first line of the packaged unit. A unit file of
	// the same name without it was installed by hand (WEB.md of lumiqot-desktop).
	studioUnitMarker = "# Managed by the Lumiqot Linux package."
	studioServer     = "../libexec/lumiqot/studio/server.cjs"
)

const studioUsage = `  lumiqot studio [--host NAME] [--port PORT] [--user NAME]
                                              Show the SSH port forward and URL for Web Studio
`

// studioReady accepts a Studio that runs the server of the active package and
// has bound both sockets.
func studioReady(ctx context.Context, state unitState) (bool, error) {
	if state.pid <= 0 {
		return false, errors.New("systemd returned no Studio PID")
	}
	cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", state.pid))
	if err != nil {
		return false, err
	}
	args := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
	cli, err := os.Readlink("/proc/self/exe")
	if err != nil {
		return false, err
	}
	expected, err := filepath.EvalSymlinks(filepath.Join(filepath.Dir(cli), studioServer))
	if err != nil {
		return false, err
	}
	if len(args) < 2 {
		return false, errors.New("unexpected Studio command line")
	}
	running, err := filepath.EvalSymlinks(args[1])
	if err != nil || running != expected {
		return false, fmt.Errorf("running Studio %q differs from %q", args[1], expected)
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(dir) {
		return false, errors.New("XDG_RUNTIME_DIR must be absolute")
	}
	for _, name := range []string{"http.sock", "local.sock"} {
		dialer := net.Dialer{Timeout: 500 * time.Millisecond}
		conn, err := dialer.DialContext(ctx, "unix", filepath.Join(dir, "lumiqot-studio", name))
		if err != nil {
			return false, err
		}
		conn.Close()
	}
	return true, nil
}

func startStudio(ctx context.Context, armBoot bool) error {
	if err := migrateManualStudio(ctx, os.Stderr); err != nil {
		return fmt.Errorf("migrate the manually installed Studio: %w", err)
	}
	return startSocketUnit(ctx, studioUnit, studioUnitFile, studioReady, armBoot)
}

// migrateManualStudio hands the unit name and the sockets of a hand-installed
// Web Studio (~/.config/systemd/user/lumiqot-studio.service running
// ~/.local/share/lumiqot-studio) over to the package. The manual service is
// stopped and disabled first so that it cannot keep the sockets, its unit file
// and any drop-ins are kept under ~/.local/state/lumiqot/studio-migration, and
// the bundled files in ~/.local/share/lumiqot-studio are left untouched.
func migrateManualStudio(ctx context.Context, log io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(userUnitDir(home), studioUnit)
	dropIns := path + ".d"
	existing, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		existing, err = nil, nil
	}
	if err != nil {
		return err
	}
	_, dropErr := os.Stat(dropIns)
	if dropErr != nil && !errors.Is(dropErr, os.ErrNotExist) {
		return dropErr
	}
	manual := existing != nil && !strings.HasPrefix(string(existing), studioUnitMarker)
	hasDropIns := dropErr == nil
	if !manual && !hasDropIns {
		return nil
	}
	backup := filepath.Join(home, ".local/state/lumiqot/studio-migration", time.Now().UTC().Format("20060102T150405Z"))
	if err := os.MkdirAll(backup, 0700); err != nil {
		return err
	}
	if manual {
		if err := os.WriteFile(filepath.Join(backup, studioUnit), existing, 0600); err != nil {
			return err
		}
	}
	if err := stopUnit(ctx, studioUnit); err != nil {
		return err
	}
	if err := disableUnitBoot(ctx, studioUnit); err != nil {
		return err
	}
	if hasDropIns {
		if err := os.Rename(dropIns, filepath.Join(backup, studioUnit+".d")); err != nil {
			return err
		}
	}
	if manual {
		// Remove the manual unit only after its copy is safe. registerUnit
		// writes the packaged unit next.
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	fmt.Fprintf(log, "lumiqot: Web Studio is now managed by the Lumiqot package (service \"studio\").\n"+
		"  The manually installed %s was stopped and replaced; a copy is in %s.\n"+
		"  ~/.local/share/lumiqot-studio is no longer used and can be removed.\n", studioUnit, backup)
	return nil
}

var studioHostPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._:-]*[A-Za-z0-9])?$`)

// studioConnection prints the SSH port forward that opens Web Studio on the
// computer of the person running ssh, and the URL to open there.
func studioConnection(out io.Writer, args []string) error {
	flags := flag.NewFlagSet("studio", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	host := flags.String("host", "", "host name or address to use in the ssh command (default: this machine's name)")
	port := flags.Int("port", 8080, "port on your computer")
	sshUser := flags.String("user", "", "SSH user (default: the current user)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if flags.NArg() != 0 || *port < 1 || *port > 65535 {
		return fmt.Errorf("%w: lumiqot studio [--host NAME] [--port PORT] [--user NAME]", errUsage)
	}
	if *host == "" {
		name, err := os.Hostname()
		if err != nil {
			return err
		}
		*host = name
	}
	if !studioHostPattern.MatchString(*host) {
		return fmt.Errorf("%w: invalid host %q", errUsage, *host)
	}
	if *sshUser == "" {
		// $USER can be stale after runuser or sudo; the account owns the sockets.
		if current, err := user.Current(); err == nil {
			*sshUser = current.Username
		} else {
			*sshUser = "lumiqo"
		}
	}
	if !studioHostPattern.MatchString(*sshUser) {
		return fmt.Errorf("%w: invalid user %q", errUsage, *sshUser)
	}
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(runtime) {
		runtime = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	socket := filepath.Join(runtime, "lumiqot-studio", "local.sock")
	sshHost := *host
	if strings.Contains(sshHost, ":") {
		sshHost = "[" + sshHost + "]"
	}
	_, err := fmt.Fprintf(out, "Web Studio opens over an SSH port forward. On your computer, run:\n\n"+
		"  ssh -N -L %d:%s %s@%s\n\n"+
		"and keep it running. Then open:\n\n"+
		"  http://localhost:%d/pwa/studio/\n\n"+
		"Use `lumiqot studio --host NAME` if this machine is reached by another name or address.\n",
		*port, socket, *sshUser, sshHost, *port)
	return err
}

func studioCommand(args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Print("Usage:\n" + studioUsage)
		return nil
	}
	if err := studioConnection(os.Stdout, args); err != nil {
		return err
	}
	for _, s := range services {
		if s.name != "studio" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if status := s.report(ctx); status.Actual != "running" {
			fmt.Fprintf(os.Stderr, "\nNote: the studio service is %s (desired %s). Check it with `lumiqot service status studio`.\n",
				status.Actual, status.Desired)
		}
	}
	return nil
}
