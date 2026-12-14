package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSignInURL(t *testing.T) {
	const gitea = "https://gitea.example.test/user/oauth2/lumiqot/callback"
	cases := []struct {
		name, raw, want, warn string
	}{
		{"gitea issue", "https://gitea.example.test/lumiqo/example/issues/123",
			"--host gitea.example.test --path /user/oauth2/lumiqot?redirect_to=%2Flumiqo%2Fexample%2Fissues%2F123", ""},
		{"gitea query and fragment", "https://Gitea.Example.Test/lumiqo/example/issues?state=closed#issuecomment-5",
			"--host gitea.example.test --path /user/oauth2/lumiqot?redirect_to=%2Flumiqo%2Fexample%2Fissues%3Fstate%3Dclosed%23issuecomment-5", ""},
		{"gitea root", "https://gitea.example.test",
			"--host gitea.example.test --path /user/oauth2/lumiqot?redirect_to=%2F", ""},
		{"gitea login page kept", "https://gitea.example.test/user/login?redirect_to=%2Fx",
			"--host gitea.example.test --path /user/login?redirect_to=%2Fx", ""},
		{"other host", "https://gateway.example.test/viewer/a%20b?tab=recent",
			"--host gateway.example.test --path /viewer/a%20b?tab=recent", ""},
		{"other host default path", "https://gateway.example.test",
			"--host gateway.example.test", ""},
		{"other host fragment dropped", "https://gateway.example.test/viewer/#top",
			"--host gateway.example.test --path /viewer/", "fragment is dropped"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeGiteaWeb{t: t, clients: []gatewayOIDCClient{{ID: "gitea", RedirectURI: gitea}}}
			var out, warn bytes.Buffer
			if err := f.web().signInURL(context.Background(), c.raw, &out, &warn); err != nil {
				t.Fatal(err)
			}
			if got := f.calls[len(f.calls)-1]; got != "gateway session issue "+c.want {
				t.Fatalf("issued %q", got)
			}
			if !strings.Contains(out.String(), "#token=") {
				t.Fatalf("output %q", out.String())
			}
			if c.warn == "" && warn.Len() != 0 || !strings.Contains(warn.String(), c.warn) {
				t.Fatalf("warning %q", warn.String())
			}
		})
	}
}

func TestSignInURLWithoutGiteaWeb(t *testing.T) {
	f := &fakeGiteaWeb{t: t, failOn: "oidc client list"}
	var out, warn bytes.Buffer
	if err := f.web().signInURL(context.Background(), "https://gitea.example.test/lumiqo/x", &out, &warn); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[len(f.calls)-1]; got != "gateway session issue --host gitea.example.test --path /lumiqo/x" {
		t.Fatalf("issued %q", got)
	}
}

func TestSignInURLRejectsInvalidURLs(t *testing.T) {
	for _, raw := range []string{
		"", "gitea.example.test/x", "http://gitea.example.test/x", "https://user@gitea.example.test/x",
		"https:///x", "https://localhost/x", "mailto:a@b",
	} {
		f := &fakeGiteaWeb{t: t}
		var out, warn bytes.Buffer
		if err := f.web().signInURL(context.Background(), raw, &out, &warn); !errors.Is(err, errUsage) {
			t.Fatalf("%q: %v", raw, err)
		}
		if len(f.calls) != 0 {
			t.Fatalf("%q reached Gateway: %v", raw, f.calls)
		}
	}
}

func TestSignInURLMapsLoopbackGiteaURL(t *testing.T) {
	const gitea = "https://gitea.example.test/user/oauth2/lumiqot/callback"
	cases := []struct{ name, raw, want string }{
		{"issue", "http://127.0.0.1:3031/lumiqo/example/issues/123",
			"--host gitea.example.test --path /user/oauth2/lumiqot?redirect_to=%2Flumiqo%2Fexample%2Fissues%2F123"},
		{"query and fragment", "http://127.0.0.1:3031/lumiqo/example/pulls?state=all#issuecomment-5",
			"--host gitea.example.test --path /user/oauth2/lumiqot?redirect_to=%2Flumiqo%2Fexample%2Fpulls%3Fstate%3Dall%23issuecomment-5"},
		{"root", "http://127.0.0.1:3031/",
			"--host gitea.example.test --path /user/oauth2/lumiqot?redirect_to=%2F"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeGiteaWeb{t: t, clients: []gatewayOIDCClient{{ID: "gitea", RedirectURI: gitea}}}
			var out, warn bytes.Buffer
			if err := f.web().signInURL(context.Background(), c.raw, &out, &warn); err != nil {
				t.Fatal(err)
			}
			if got := f.calls[len(f.calls)-1]; got != "gateway session issue "+c.want {
				t.Fatalf("issued %q", got)
			}
			if n := strings.Count(strings.Join(f.calls, "\n"), "oidc client list"); n != 1 {
				t.Fatalf("listed OIDC clients %d times: %v", n, f.calls)
			}
			if warn.Len() != 0 {
				t.Fatalf("warning %q", warn.String())
			}
		})
	}
}

func TestSignInURLRejectsUnmappedLoopbackURLs(t *testing.T) {
	const gitea = "https://gitea.example.test/user/oauth2/lumiqot/callback"
	cases := []struct {
		name, raw string
		clients   []gatewayOIDCClient
		usage     bool
	}{
		{"other port", "http://127.0.0.1:8080/x", []gatewayOIDCClient{{ID: "gitea", RedirectURI: gitea}}, true},
		{"no port", "http://127.0.0.1/x", []gatewayOIDCClient{{ID: "gitea", RedirectURI: gitea}}, true},
		{"userinfo", "http://user@127.0.0.1:3031/x", []gatewayOIDCClient{{ID: "gitea", RedirectURI: gitea}}, true},
		{"gitea web disabled", "http://127.0.0.1:3031/x", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeGiteaWeb{t: t, clients: c.clients}
			var out, warn bytes.Buffer
			err := f.web().signInURL(context.Background(), c.raw, &out, &warn)
			if err == nil || errors.Is(err, errUsage) != c.usage {
				t.Fatalf("error %v", err)
			}
			for _, call := range f.calls {
				if strings.HasPrefix(call, "gateway session issue") {
					t.Fatalf("issued a session: %v", f.calls)
				}
			}
		})
	}
}
