package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"
)

const urlUsage = `  lumiqot url URL
`

// urlCommand prints a one-time Gateway sign-in URL that opens an internal
// HTTPS URL. A browser that already has a Gateway session for the host goes
// straight to the destination. A loopback managed Gitea URL, as returned to
// internal clients, is mapped to the Gitea web host.
func urlCommand(args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Print("Usage:\n" + urlUsage)
		return nil
	}
	if len(args) != 1 {
		return fmt.Errorf("%w: see lumiqot --help", errUsage)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return newGiteaWeb().signInURL(ctx, args[0], os.Stdout, os.Stderr)
}

// parseSessionTarget splits an internal URL into the Gateway session host and
// a same-host destination. Gateway validates whether the host and path are
// covered by session routes.
func parseSessionTarget(raw string) (host, path, fragment string, err error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return "", "", "", fmt.Errorf("%w: supply an absolute https:// URL", errUsage)
	}
	host = strings.ToLower(u.Hostname())
	if !giteaHostPattern.MatchString(host) || len(host) > 253 {
		return "", "", "", fmt.Errorf("%w: supply a URL with a DNS hostname", errUsage)
	}
	path = u.EscapedPath()
	if u.RawQuery != "" || u.ForceQuery {
		if path == "" {
			path = "/"
		}
		path += "?" + u.RawQuery
	}
	return host, path, u.EscapedFragment(), nil
}

// giteaHost returns the Gitea web host registered through lumiqot gitea web,
// or "" when Gitea web access is not enabled.
func (w *giteaWeb) giteaHost(ctx context.Context) string {
	listed, err := w.gateway(ctx, "oidc", "client", "list")
	if err != nil || listed.OIDC == nil {
		return ""
	}
	for _, c := range listed.OIDC.Clients {
		if c.ID == giteaOIDCClient {
			if u, err := url.Parse(c.RedirectURI); err == nil {
				return strings.ToLower(u.Hostname())
			}
		}
	}
	return ""
}

// giteaDestination starts Gitea's sign-in through the lumiqot OAuth2 source
// with the requested path in redirect_to. The Gateway session created by the
// link completes the OIDC authorization without user interaction, and Gitea
// keeps redirect_to, including a fragment, in a cookie.
func giteaDestination(path, fragment string) string {
	if path == "" {
		path = "/"
	}
	if path == "/user/login" || strings.HasPrefix(path, "/user/login?") ||
		strings.HasPrefix(path, "/user/oauth2/") {
		return path
	}
	if fragment != "" {
		path += "#" + fragment
	}
	return "/user/oauth2/" + giteaAuthSource + "?redirect_to=" + url.QueryEscape(path)
}

// isLoopbackGiteaURL reports whether raw looks like a managed Gitea URL seen
// by internal clients, which use loopback HTTP.
func isLoopbackGiteaURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "http" && u.Hostname() == "127.0.0.1"
}

// publicGiteaURL maps a loopback managed Gitea URL to the Gitea web host and
// returns that host with the mapped URL.
func (w *giteaWeb) publicGiteaURL(ctx context.Context, raw string) (string, string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.Port() == "" {
		return "", "", fmt.Errorf("%w: supply a managed Gitea URL such as http://127.0.0.1:PORT/PATH", errUsage)
	}
	status, err := w.status(ctx)
	if err != nil {
		return "", "", err
	}
	base, err := url.Parse(status.URL)
	if err != nil || base.Scheme != "http" || base.Hostname() != "127.0.0.1" || base.Port() == "" {
		return "", "", errors.New("Managed Gitea must listen on a loopback HTTP URL")
	}
	if u.Port() != base.Port() {
		return "", "", fmt.Errorf("%w: %s is not the managed Gitea URL %s", errUsage, u.Host, base.Host)
	}
	host := w.giteaHost(ctx)
	if host == "" {
		return "", "", errors.New("Gitea web access is not enabled; run lumiqot gitea web enable --host HOST")
	}
	u.Scheme, u.Host = "https", host
	return host, u.String(), nil
}

func (w *giteaWeb) signInURL(ctx context.Context, raw string, out, warn io.Writer) error {
	giteaHost := ""
	if isLoopbackGiteaURL(raw) {
		var err error
		if giteaHost, raw, err = w.publicGiteaURL(ctx, raw); err != nil {
			return err
		}
	}
	host, path, fragment, err := parseSessionTarget(raw)
	if err != nil {
		return err
	}
	if giteaHost == "" {
		giteaHost = w.giteaHost(ctx)
	}
	if host == giteaHost {
		path = giteaDestination(path, fragment)
	} else if fragment != "" {
		fmt.Fprintln(warn, "lumiqot: warning: the URL fragment is dropped; Gateway destinations cannot include one")
	}
	args := []string{"session", "issue", "--host", host}
	if path != "" {
		args = append(args, "--path", path)
	}
	issued, err := w.gateway(ctx, args...)
	if err != nil {
		return err
	}
	if issued.Session == nil || issued.Session.URL == "" {
		return errors.New("Gateway did not return a sign-in URL")
	}
	_, err = fmt.Fprintln(out, issued.Session.URL)
	return err
}
