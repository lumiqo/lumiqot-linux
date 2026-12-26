package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func desktopConnection(out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	addr, err := desktopAddress(ctx)
	if err != nil {
		return fmt.Errorf("discover host IPv4 address: %w", err)
	}
	token, err := desktopToken(ctx)
	if err != nil {
		return fmt.Errorf("desktop API key: %w", err)
	}
	return json.NewEncoder(out).Encode(map[string]string{
		"url":    "http://" + addr + ":48080/lumiqot/host",
		"host":   "lumiqot.invalid",
		"apiKey": token,
	})
}

// runIP runs ip(8); tests replace it.
var runIP = func(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "ip", args...).Output()
}

// desktopAddress picks the IPv4 address Desktop connects to, avoiding
// container bridges and VPN default routes. WSL uses eth0; elsewhere the
// interface of the best default route is used.
func desktopAddress(ctx context.Context) (string, error) {
	dev := "eth0"
	if !isWSL() {
		routes, err := runIP(ctx, "-j", "-4", "route", "show", "default")
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			return "", fmt.Errorf("ip route show default: %w", err)
		}
		if dev, err = defaultRouteDevice(routes); err != nil {
			return "", err
		}
	}
	data, err := runIP(ctx, "-j", "-4", "addr", "show", "dev", dev, "scope", "global")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("ip addr show dev %s: %w", dev, err)
	}
	return firstGlobalIPv4(data, dev)
}

// virtualDevicePrefixes name container bridges, veth pairs and VPN tunnels.
var virtualDevicePrefixes = []string{"docker", "br-", "veth", "virbr", "cni", "flannel", "podman", "lxc", "lxd", "tun", "tap", "wg", "tailscale", "zt", "ppp", "vpn", "utun", "nordlynx"}

func virtualDevice(name string) bool {
	for _, prefix := range virtualDevicePrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// defaultRouteDevice returns the device of the lowest-metric default route
// that does not go through a container bridge or VPN.
func defaultRouteDevice(data []byte) (string, error) {
	var routes []struct {
		Dev    string `json:"dev"`
		Metric int    `json:"metric"`
	}
	if err := json.Unmarshal(data, &routes); err != nil {
		return "", fmt.Errorf("decode ip route output: %w", err)
	}
	best, found := "", false
	bestMetric := 0
	for _, r := range routes {
		if r.Dev == "" || virtualDevice(r.Dev) {
			continue
		}
		if !found || r.Metric < bestMetric {
			best, bestMetric, found = r.Dev, r.Metric, true
		}
	}
	if !found {
		return "", errors.New("no default route through a physical interface")
	}
	return best, nil
}

func firstGlobalIPv4(data []byte, dev string) (string, error) {
	var interfaces []struct {
		Addresses []struct{ Local string } `json:"addr_info"`
	}
	if err := json.Unmarshal(data, &interfaces); err != nil {
		return "", fmt.Errorf("decode ip output: %w", err)
	}
	for _, iface := range interfaces {
		for _, a := range iface.Addresses {
			if ip, err := netip.ParseAddr(a.Local); err == nil && ip.Is4() && ip.IsGlobalUnicast() {
				return ip.String(), nil
			}
		}
	}
	return "", fmt.Errorf("no global IPv4 address on %s", dev)
}

// isWSL reports whether Lumiqot runs under Windows Subsystem for Linux.
// Tests replace it.
var isWSL = func() bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != "" {
		return true
	}
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && strings.Contains(strings.ToLower(string(data)), "microsoft")
}

const desktopKeyName = "desktop-local"

func desktopToken(ctx context.Context) (string, error) {
	base := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(base, "lumiqot", "desktop")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "api-key")
	lock, err := lockFile(ctx, path+".lock")
	if err != nil {
		return "", fmt.Errorf("lock token cache: %w", err)
	}
	defer lock.Close()
	data, err := os.ReadFile(path)
	if err == nil {
		token := strings.TrimSpace(string(data))
		if !validDesktopToken(token) {
			return "", fmt.Errorf("invalid token in %s", path)
		}
		return token, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	list, err := desktopGatewayKeys(ctx, "list")
	if err != nil {
		return "", err
	}
	for _, key := range list.Keys {
		if key.Name == desktopKeyName {
			return "", fmt.Errorf("gateway key %s already exists but %s is missing; restore the token or revoke it with 'lumiqot gateway api-key delete --name desktop-local' and retry", desktopKeyName, path)
		}
	}
	file, err := os.CreateTemp(dir, ".api-key-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	issued, err := desktopGatewayKeys(ctx, "issue", "--name", desktopKeyName)
	if err != nil {
		file.Close()
		return "", err
	}
	token := issued.Key.Token
	if !validDesktopToken(token) {
		file.Close()
		return "", errors.New("gateway api-key issue returned missing or invalid api_key.token")
	}
	_, writeErr := file.WriteString(token + "\n")
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return "", err
	}
	return token, nil
}

func validDesktopToken(token string) bool {
	return token != "" && !strings.ContainsAny(token, " \t\r\n")
}

type desktopKeyResponse struct {
	OK   bool                    `json:"ok"`
	Keys []struct{ Name string } `json:"api_keys"`
	Key  struct{ Token string }  `json:"api_key"`
}

func desktopGatewayKeys(ctx context.Context, action string, args ...string) (desktopKeyResponse, error) {
	var result desktopKeyResponse
	cmd, err := newGatewayCommand(ctx, append([]string{"api-key", action}, args...)...)
	if err != nil {
		return result, err
	}
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err != nil {
		return result, fmt.Errorf("gateway api-key %s: %w", action, err)
	}
	// Never forward gateway output, which can include the bearer credential.
	if json.Unmarshal(data, &result) != nil || !result.OK || (action == "list" && result.Keys == nil) {
		return result, fmt.Errorf("invalid or unsuccessful gateway api-key %s response", action)
	}
	return result, nil
}
