package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopConnection(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	cli := filepath.Join(bin, "lumiqot")
	if out, err := exec.Command("go", "build", "-o", cli, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	fixture := func(path, script string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	fixture(filepath.Join(bin, "ip"), `printf '[{"addr_info":[{"local":"%s"}]}]' "$ADDRESS"`)
	fixture(filepath.Join(bin, gatewayBinary), `
[ "$XDG_CONFIG_HOME" = "$HOME/.config" ] || exit 2
echo "$*" >> "$HOME/calls"
case "$*" in
 "api-key list") echo "$LIST";;
 "api-key issue --name desktop-local") sleep 0.1; echo "$ISSUE";;
 *) exit 3;;
esac`)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("HOME", root)
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
	t.Setenv("XDG_DATA_HOME", root+"/data")
	t.Setenv("ADDRESS", "172.20.1.2")
	t.Setenv("LIST", `{"ok":true,"api_keys":[]}`)
	t.Setenv("ISSUE", `{"ok":true,"api_key":{"token":"fixture-secret"}}`)
	command := func() *exec.Cmd { return exec.Command(cli, "desktop", "connection", "--json") }
	check := func(out []byte, address string) {
		t.Helper()
		var got map[string]string
		if json.Unmarshal(out, &got) != nil || len(got) != 3 || got["host"] != "lumiqot.invalid" || got["apiKey"] != "fixture-secret" || got["url"] != "http://"+address+":48080/lumiqot/host" {
			t.Fatalf("unexpected output %q", out)
		}
	}
	first := command()
	var stdout bytes.Buffer
	first.Stdout = &stdout
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	second, err := command().CombinedOutput()
	if firstErr := first.Wait(); firstErr != nil || err != nil {
		t.Fatalf("%v, %v: %s", firstErr, err, second)
	}
	check(stdout.Bytes(), "172.20.1.2")
	check(second, "172.20.1.2")
	path := root + "/data/lumiqot/desktop/api-key"
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("token permissions: %v %v", info, err)
	}
	t.Setenv("ADDRESS", "172.20.1.3")
	out, err := command().CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	check(out, "172.20.1.3")
	calls, err := os.ReadFile(root + "/calls")
	if err != nil || string(calls) != "api-key list\napi-key issue --name desktop-local\n" {
		t.Fatalf("gateway calls %q: %v", calls, err)
	}

	t.Setenv("XDG_DATA_HOME", "")
	for _, tc := range []struct{ name, env, value, want string }{
		{"loopback", "ADDRESS", "127.0.0.1", "IPv4"},
		{"existing", "LIST", `{"ok":true,"api_keys":[{"name":"desktop-local"}]}`, "restore"},
		{"bad list", "LIST", `{"ok":true}`, "api-key list"},
		{"missing token", "ISSUE", `{"ok":true}`, "api_key.token"},
		{"bad JSON", "ISSUE", "fixture-secret", "api-key issue"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.env, tc.value)
			var stderr bytes.Buffer
			cmd := command()
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err == nil || len(out) != 0 || !strings.Contains(stderr.String(), tc.want) || strings.Contains(stderr.String(), "fixture-secret") {
				t.Fatalf("%v stdout=%q stderr=%q", err, out, stderr.String())
			}
			if _, err := os.Stat(root + "/.local/share/lumiqot/desktop/api-key"); !os.IsNotExist(err) {
				t.Fatalf("unexpected cache state: %v", err)
			}
		})
	}
}

func fakeIP(t *testing.T, wsl bool, routes, addrs map[string]string) {
	t.Helper()
	oldIP, oldWSL := runIP, isWSL
	t.Cleanup(func() { runIP, isWSL = oldIP, oldWSL })
	isWSL = func() bool { return wsl }
	runIP = func(_ context.Context, args ...string) ([]byte, error) {
		if args[2] == "route" {
			if routes == nil {
				return nil, errors.New("unexpected route query")
			}
			return []byte(routes["default"]), nil
		}
		dev := args[5]
		out, ok := addrs[dev]
		if !ok {
			return nil, errors.New("Device does not exist")
		}
		return []byte(out), nil
	}
}

func addrJSON(ip string) string { return `[{"addr_info":[{"local":"` + ip + `"}]}]` }

func TestDesktopAddressSelection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		wsl    bool
		routes string
		addrs  map[string]string
		want   string
		fail   bool
	}{
		{"wsl eth0", true, "", map[string]string{"eth0": addrJSON("172.20.1.2")}, "172.20.1.2", false},
		{"wsl ignores default route", true, `[{"dev":"tun0","metric":1}]`, map[string]string{"eth0": addrJSON("172.20.1.2"), "tun0": addrJSON("10.8.0.2")}, "172.20.1.2", false},
		{"non-wsl enp3s0", false, `[{"dev":"enp3s0","metric":100}]`, map[string]string{"enp3s0": addrJSON("192.168.1.10")}, "192.168.1.10", false},
		{"multiple NICs lowest metric", false, `[{"dev":"wlp2s0","metric":600},{"dev":"enp3s0","metric":100}]`, map[string]string{"enp3s0": addrJSON("192.168.1.10"), "wlp2s0": addrJSON("192.168.1.11")}, "192.168.1.10", false},
		{"docker bridge skipped", false, `[{"dev":"docker0","metric":0},{"dev":"enp3s0","metric":100}]`, map[string]string{"docker0": addrJSON("172.17.0.1"), "enp3s0": addrJSON("192.168.1.10")}, "192.168.1.10", false},
		{"vpn skipped", false, `[{"dev":"wg0","metric":0},{"dev":"tailscale0","metric":1},{"dev":"ens3","metric":100}]`, map[string]string{"ens3": addrJSON("10.0.0.5")}, "10.0.0.5", false},
		{"only vpn", false, `[{"dev":"tun0","metric":0}]`, map[string]string{"tun0": addrJSON("10.8.0.2")}, "", true},
		{"no default route", false, `[]`, nil, "", true},
		{"no global address", false, `[{"dev":"ens3"}]`, map[string]string{"ens3": addrJSON("169.254.1.1")}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var routes map[string]string
			if !tc.wsl {
				routes = map[string]string{"default": tc.routes}
			}
			fakeIP(t, tc.wsl, routes, tc.addrs)
			got, err := desktopAddress(context.Background())
			if tc.fail != (err != nil) || got != tc.want {
				t.Fatalf("got %q, %v; want %q (fail=%v)", got, err, tc.want, tc.fail)
			}
		})
	}
}
