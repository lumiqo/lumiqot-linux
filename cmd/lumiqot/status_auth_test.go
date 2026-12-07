package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStatusAuthGT(t *testing.T) {
	const giteaURL = "http://127.0.0.1:4041"
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	for _, tc := range []struct {
		name, response, want string
	}{
		{"missing CLI", "", "missing"},
		{"authenticated user", `printf '%s' '{"login":"lumiqo"}'`, "signed_in"},
		{"other user", `printf '%s' '{"login":"someone-else"}'`, "unverified"},
		{"no user", `printf '%s' '{}'`, "unverified"},
		{"unexpected response", `printf '%s' 'usage: gt'`, "unverified"},
		{"credentials rejected", "exit 4", "signed_out"},
		{"request failed", "exit 1", "unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.response != "" {
				script := "#!/bin/sh\n[ \"$*\" = 'api user --host " + giteaURL + " --user lumiqo --no-input' ] || exit 2\n" + tc.response + "\n"
				if err := os.WriteFile(filepath.Join(bin, "gt"), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			result, err := statusAuth(context.Background(), giteaURL)
			if err != nil {
				t.Fatal(err)
			}
			if got := result.(map[string]string)["gt"]; got != tc.want {
				t.Errorf("gt auth state = %q, want %q", got, tc.want)
			}
		})
	}
}
