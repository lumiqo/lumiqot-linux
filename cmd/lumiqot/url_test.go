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
