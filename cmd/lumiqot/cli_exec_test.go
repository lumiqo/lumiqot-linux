package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIForwarding(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	workerDir := filepath.Join(root, "libexec", "lumiqot")
	for _, dir := range []string{bin, workerDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	binary := filepath.Join(bin, "lumiqot")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build lumiqot: %v\n%s", err, out)
	}
	shim := filepath.Join(root, "lumiqot")
	if err := os.Symlink(binary, shim); err != nil {
		t.Fatal(err)
	}
	const fixture = `#!/bin/sh
if [ "$#" -eq 1 ] && [ "$1" = "--help" ]; then
    printf 'Gateway fixture help\n'
    exit 0
fi
printf '%s\n' "${0##*/}" "$LUMIQOT_TEST_FORWARD_VALUE"
for arg do
    printf '<%s>\n' "$arg"
done
case "$0" in
    */lumiqo-gateway) printf '%s\n' "$XDG_CONFIG_HOME" ;;
    */lumiqo-worker) printf '%s\n' "$PATH" ;;
esac
/bin/cat
printf 'fixture stderr\n' >&2
exit 37
`
	for _, path := range []string{filepath.Join(bin, gatewayBinary), filepath.Join(workerDir, "lumiqo-worker"), filepath.Join(workerDir, "lumiqot-closed"), filepath.Join(workerDir, "lumiqo-isolator"), filepath.Join(workerDir, "lumiqo-runner"), filepath.Join(workerDir, "linkdex"), filepath.Join(workerDir, "artifactdex"), filepath.Join(workerDir, "taskdex"), filepath.Join(workerDir, "testdex"), filepath.Join(workerDir, "sessiondex"), filepath.Join(workerDir, "issuedex"), filepath.Join(workerDir, "ghm"), filepath.Join(workerDir, "adopt")} {
		if err := os.WriteFile(path, []byte(fixture), 0755); err != nil {
			t.Fatal(err)
		}
	}

	secret := filepath.Join(root, "secret")
	if err := os.WriteFile(secret, []byte(strings.Repeat("a", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "other-config"))
	t.Setenv("LUMIQOT_TEST_FORWARD_VALUE", "inherited value")
	const stdin = "stdin with spaces\nsecond line\n"
	gatewayOutput := filepath.Base(gatewayBinary) + "\ninherited value\n"
	gatewayConfig := filepath.Join(home, ".config") + "\n"
	workerOutput := "lumiqo-worker\ninherited value\n"
	workerPath := os.Getenv("PATH") + "\n"
	for _, tc := range []struct {
		name   string
		args   []string
		stdout string
		stderr string
		code   int
	}{
		{"Gateway help", []string{"gateway", "--help"}, "Gateway fixture help\n", "", 0},
		{"Gateway without arguments", []string{"gateway"}, gatewayOutput + gatewayConfig + stdin, "fixture stderr\n", 37},
		{"Gateway unknown command", []string{"gateway", "future-command", "--config=custom.yaml", "two words", "", "--", "-x"},
			gatewayOutput + "<future-command>\n<--config=custom.yaml>\n<two words>\n<>\n<-->\n<-x>\n" + gatewayConfig + stdin, "fixture stderr\n", 37},
		{"Gateway legacy route path", []string{"gateway", "route", "remove", "/mcp"}, "", "lumiqot: invalid usage: use lumiqot gateway route remove --path PATH\n", 2},
		{"Gateway start", []string{"gateway", "start"}, "", "lumiqot: invalid usage: use lumiqot service start gateway\n", 2},
		{"Gateway stop", []string{"gateway", "stop"}, "", "lumiqot: invalid usage: use lumiqot service stop gateway\n", 2},
		{"Ollama start", []string{"ollama", "start"}, "", "lumiqot: invalid usage: use lumiqot service enable ollama\n", 2},
		{"Ollama stop", []string{"ollama", "stop"}, "", "lumiqot: invalid usage: use lumiqot service disable ollama\n", 2},
		{"Gateway native route flag", []string{"gateway", "route", "remove", "--path=/mcp"},
			gatewayOutput + "<route>\n<remove>\n<--path=/mcp>\n" + gatewayConfig + stdin, "fixture stderr\n", 37},
		{"Gateway webhook registration", []string{"gateway", "worker-webhook", "register", "--secret-file", secret, "--installation", "42"},
			"{\"ok\":true,\"state\":\"saved\"}\n", "", 0},
		{"Closed forwarding", []string{"closed", "setup", "--network", "example-closed", "--proxy"},
			"lumiqot-closed\ninherited value\n<setup>\n<--network>\n<example-closed>\n<--proxy>\n" + stdin, "fixture stderr\n", 37},
		{"Isolator forwarding", []string{"isolator", "run", "--flag", "two words"},
			"lumiqo-isolator\ninherited value\n<run>\n<--flag>\n<two words>\n" + stdin, "fixture stderr\n", 37},
		{"Runner forwarding", []string{"runner", "exec", "--dir", "two words", "--", "true"},
			"lumiqo-runner\ninherited value\n<exec>\n<--dir>\n<two words>\n<-->\n<true>\n" + stdin, "fixture stderr\n", 37},
		{"Linkdex forwarding", []string{"linkdex", "sync", "--target", "two words", "--porcelain"},
			"linkdex\ninherited value\n<sync>\n<--target>\n<two words>\n<--porcelain>\n" + stdin, "fixture stderr\n", 37},
		{"adopt forwarding", []string{"adopt", "https://github.com/example/project/issues/1", "--dry-run"},
			"adopt\ninherited value\n<https://github.com/example/project/issues/1>\n<--dry-run>\n" + stdin, "fixture stderr\n", 37},
		{"ghm forwarding", []string{"ghm", "issue", "list"},
			"ghm\ninherited value\n<issue>\n<list>\n" + stdin, "fixture stderr\n", 37},
		{"Artifactdex forwarding", []string{"artifactdex", "--root", "two words"},
			"artifactdex\ninherited value\n<--root>\n<two words>\n" + stdin, "fixture stderr\n", 37},
		{"Testdex forwarding", []string{"testdex", "--root", "two words"},
			"testdex\ninherited value\n<--root>\n<two words>\n" + stdin, "fixture stderr\n", 37},
		{"Taskdex forwarding", []string{"taskdex", "--root", "two words"},
			"taskdex\ninherited value\n<--root>\n<two words>\n" + stdin, "fixture stderr\n", 37},
		{"Sessiondex forwarding", []string{"sessiondex", "list", "--json"},
			"sessiondex\ninherited value\n<list>\n<--json>\n" + stdin, "fixture stderr\n", 37},
		{"Issuedex forwarding", []string{"issuedex", "--peek", "--json"},
			"issuedex\ninherited value\n<--peek>\n<--json>\n" + stdin, "fixture stderr\n", 37},
		{"Worker raw arguments", []string{"run-worker", "-test", "two words"},
			workerOutput + "<-test>\n<two words>\n" + workerPath + stdin, "fixture stderr\n", 37},
		{"Worker push translation", []string{"worker", "push-all", "--dry-run"},
			workerOutput + "<-mode>\n<push-all>\n<-config>\n<" + filepath.Join(home, ".config", "lumiqot", "worker.json") + ">\n<-dry-run>\n" + workerPath + stdin,
			"fixture stderr\n", 37},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(shim, tc.args...)
			cmd.Stdin = strings.NewReader(stdin)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.code {
				t.Fatalf("exit status: %v, want %d; stderr: %q", err, tc.code, stderr.String())
			}
			if stdout.String() != tc.stdout || stderr.String() != tc.stderr {
				t.Fatalf("stdout = %q, want %q\nstderr = %q, want %q", stdout.String(), tc.stdout, stderr.String(), tc.stderr)
			}
		})
	}
	settingsPath := filepath.Join(home, ".config", "lumiqot", "github-webhook.json")
	raw, err := readWorkerWebhookFile(settingsPath, 4096)
	var settings workerWebhookSettings
	if err != nil || json.Unmarshal(raw, &settings) != nil || settings.SecretFile != secret ||
		len(settings.Installations) != 1 || settings.Installations[0] != 42 || len(settings.Events) != 7 {
		t.Fatalf("invalid Worker webhook settings: %v", err)
	}
	if err := ensureWorkerWebhookSettings(settingsPath, settings); err != nil {
		t.Fatal(err)
	}
	settings.Installations[0] = 99
	if err := ensureWorkerWebhookSettings(settingsPath, settings); err == nil {
		t.Fatal("registration overwrote an existing Worker configuration")
	}
}
