package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestIssueStatusCLI(t *testing.T) {
	home := t.TempDir()
	cli := filepath.Join(home, "bin", "lumiqot")
	worker := filepath.Join(home, "libexec", "lumiqot", "lumiqo-worker")
	if out, err := exec.Command("go", "build", "-o", cli, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Setenv("HOME", home)
	command := func(ctx context.Context, args string) *exec.Cmd {
		return exec.CommandContext(ctx, cli, append([]string{"issue", "status"}, strings.Fields(args)...)...)
	}
	for _, args := range []string{"", "--all", "--watch --json", "--all --jsonl", "--watch --watch", "--all --json extra", "--unknown --json"} {
		cmd := command(t.Context(), args)
		if out, err := cmd.Output(); err == nil || cmd.ProcessState.ExitCode() != 2 || len(out) != 0 {
			t.Errorf("%q: %q %v", args, out, err)
		}
	}
	if out, err := command(t.Context(), "--help").Output(); err != nil || !bytes.Contains(out, []byte("--watch --jsonl")) {
		t.Fatalf("%s %v", out, err)
	}
	writeFile(t, worker, "#!/bin/sh\necho 'invalid mode' >&2\nexit 1\n", 0755)
	for _, args := range []string{"--all --json", "--watch --jsonl"} {
		var stderr bytes.Buffer
		cmd := command(t.Context(), args)
		cmd.Stderr = &stderr
		if out, err := cmd.Output(); err == nil || len(out) != 0 || !strings.Contains(stderr.String(), "invalid mode") || !strings.Contains(stderr.String(), "updated") {
			t.Fatalf("%q %v %s", out, err, &stderr)
		}
	}
	const snapshot = `{"type":"snapshot","epoch":"abc","revision":1,"items":[]}`
	writeFile(t, worker, `#!/bin/sh
[ "$#" = 4 ] && [ "$1" = -mode ] && [ "$3" = -config ] && [ "$4" = "$HOME/.config/lumiqot/worker.json" ] || exit 9
echo '`+snapshot+`'
case "$2" in
 issue-status) exit 0 ;;
 issue-status-watch) echo $$ > "$HOME/pid"; exec cat "$HOME/feed" ;;
 *) exit 8 ;;
esac
`, 0755)
	if out, err := command(t.Context(), "--json --all").Output(); err != nil || string(out) != snapshot+"\n" {
		t.Fatalf("%q %v", out, err)
	}
	for _, action := range []string{"disconnect", "terminate"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			path := filepath.Join(dir, "feed")
			if err := syscall.Mkfifo(path, 0600); err != nil {
				t.Fatal(err)
			}
			feed, err := os.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer feed.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := command(ctx, "--watch --jsonl")
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(stdout)
			check := func(want string) {
				t.Helper()
				if got, err := reader.ReadString('\n'); err != nil || got != want+"\n" {
					t.Fatalf("%q %v", got, err)
				}
			}
			check(snapshot)
			for _, line := range []string{`{"type":"upsert","epoch":"abc","revision":3,"item":{"extra":true}}`, `{"type":"remove","epoch":"abc","revision":3,"key":{}}`} {
				if _, err := fmt.Fprintln(feed, line); err != nil {
					t.Fatal(err)
				}
				check(line)
			}
			data, err := os.ReadFile(filepath.Join(dir, "pid"))
			if err != nil {
				t.Fatal(err)
			}
			var pid int
			if _, err := fmt.Sscan(string(data), &pid); err != nil {
				t.Fatal(err)
			}
			if action == "disconnect" {
				stdout.Close()
			} else if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			if ctx.Err() != nil || syscall.Kill(pid, 0) != syscall.ESRCH {
				t.Fatal("watch did not stop and reap Worker promptly")
			}
		})
	}
}
