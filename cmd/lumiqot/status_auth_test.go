package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStatusAuthTea(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	for _, tc := range []struct {
		name, response, want string
	}{
		{"missing CLI", "", "missing"},
		{"authenticated user", `printf '%s' '{"login":"fixture-user"}'`, "signed_in"},
		{"no user", `printf '%s' '{}'`, "unverified"},
		{"unexpected response", `printf '%s' 'usage: tea'`, "unverified"},
		{"request failed", "exit 1", "unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.response != "" {
				script := "#!/bin/sh\n[ \"$*\" = 'api user' ] || exit 2\n" + tc.response + "\n"
				if err := os.WriteFile(filepath.Join(bin, "tea"), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			result, err := statusAuth(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got := result.(map[string]string)["tea"]; got != tc.want {
				t.Errorf("tea auth state = %q, want %q", got, tc.want)
			}
		})
	}
}
