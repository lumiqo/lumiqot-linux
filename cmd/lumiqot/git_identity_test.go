package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lumiqo/lumiqot-linux/internal/gitidentity"
)

func TestGitIdentityCLIProcess(t *testing.T) {
	if os.Getenv("LUMIQOT_TEST_GIT_CLI") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			if err := run(os.Args[i+1:]); err != nil {
				t.Fatal(err)
			}
			os.Exit(0)
		}
	}
	t.Fatal("missing CLI arguments")
}

func TestGitIdentityCommits(t *testing.T) {
	home := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			env = append(env, entry)
		}
	}
	env = append(env, "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, "config"),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(home, ".gitconfig"), "LUMIQOT_TEST_GIT_CLI=1")
	run := func(allowError bool, binary string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir, cmd.Env = home, env
		out, err := cmd.CombinedOutput()
		if (err != nil) != allowError {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	cli := func(args ...string) string {
		t.Helper()
		return run(false, executable, append([]string{"-test.run=^TestGitIdentityCLIProcess$", "--"}, args...)...)
	}
	real := func(args ...string) string {
		t.Helper()
		return run(false, gitidentity.Git, args...)
	}
	git := func(args ...string) string {
		t.Helper()
		return cli(append([]string{"git", "-C", "repo"}, args...)...)
	}
	check := func(want string) {
		t.Helper()
		if got := real("-C", "repo", "log", "-1", "--format=%an <%ae> / %cn <%ce>"); got != want {
			t.Fatalf("commit identity = %q, want %q", got, want)
		}
	}
	commit := func(message, want string) {
		t.Helper()
		git("commit", "--allow-empty", "-m", message)
		check(want)
	}

	real("init", "-q", "-b", "main", "repo")
	commit("fallback", "lumiqo <noreply@lumiqot.com> / lumiqo <noreply@lumiqot.com>")
	real("config", "--global", "user.name", "Partial")
	commit("partial", "lumiqo <noreply@lumiqot.com> / lumiqo <noreply@lumiqot.com>")
	real("config", "--global", "user.email", "git@example.test")
	commit("with Git settings", "Partial <git@example.test> / Partial <git@example.test>")
	real("config", "--global", "user.name", "Updated")
	commit("after Git settings changed", "Updated <git@example.test> / Updated <git@example.test>")
	regularEnv := env
	env = append(env, "LUMIQOT_GIT_ISOLATED=1", "GIT_CONFIG_GLOBAL=/dev/null")
	commit("isolated Git operation", "Updated <git@example.test> / Updated <git@example.test>")
	env = regularEnv
	real("-C", "repo", "config", "--local", "user.name", "Local")
	real("-C", "repo", "config", "--local", "committer.email", "committer@example.test")
	commit("local defaults", "Local <git@example.test> / Local <committer@example.test>")

	cli("git-identity", "set", "Lumiqot User", "lumiqot@example.test")
	if got := cli("git-identity", "show"); got != `{"name":"Lumiqot User","email":"lumiqot@example.test"}` {
		t.Fatal(got)
	}
	for _, invalid := range [][2]string{{"Partial", ""}, {"::", "ok@example.test"}, {"Name", "not-an-address"}} {
		run(true, executable, "-test.run=^TestGitIdentityCLIProcess$", "--", "git-identity", "set", invalid[0], invalid[1])
	}
	commit("override", "Lumiqot User <lumiqot@example.test> / Lumiqot User <lumiqot@example.test>")
	real("-C", "repo", "worktree", "add", "-b", "feature", "../feature")
	real("-C", "feature", "-c", "user.name=Original", "-c", "author.email=original@example.test", "commit", "--allow-empty", "-m", "original")
	original := real("-C", "feature", "rev-parse", "HEAD")
	commit("advance main", "Lumiqot User <lumiqot@example.test> / Lumiqot User <lumiqot@example.test>")
	cli("git", "-C", "feature", "rebase", "main")
	if got := real("-C", "feature", "log", "-1", "--format=%an <%ae> / %cn <%ce>"); got != "Original <original@example.test> / Lumiqot User <lumiqot@example.test>" {
		t.Fatalf("rebase identity = %q", got)
	}
	git("cherry-pick", "--allow-empty", original)
	check("Original <original@example.test> / Lumiqot User <lumiqot@example.test>")
	git("commit", "--amend", "--no-edit", "--allow-empty")
	check("Original <original@example.test> / Lumiqot User <lumiqot@example.test>")

	cli("git-identity", "clear")
	cli("git-identity", "clear")
	if got := cli("git-identity", "show"); got != "null" {
		t.Fatal(got)
	}
	commit("back to Git settings", "Local <git@example.test> / Local <committer@example.test>")
	if err := os.WriteFile(filepath.Join(home, "config", "lumiqot", "git-identity.json"), []byte(`{"name":"partial"}`), 0600); err != nil {
		t.Fatal(err)
	}
	run(true, executable, "-test.run=^TestGitIdentityCLIProcess$", "--", "git", "-C", "repo", "commit", "--allow-empty", "-m", "invalid settings")
	cli("git-identity", "clear")
}

func TestGitIdentitySetup(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("setup runs as the unprivileged managed user")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), gitidentity.Git, args...)
		cmd.Dir = home
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	config := filepath.Join(home, ".config", "git")
	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "special")
	if err := os.WriteFile(filepath.Join(config, "config"), []byte("[includeIf \"gitdir:"+home+"/special/\"]\npath = special\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "special"), []byte("[user]\nname = Conditional\nemail = conditional@example.test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := gitidentity.SeedGlobal(t.Context()); err != nil {
		t.Fatal(err)
	}
	git("-C", "special", "commit", "--allow-empty", "-m", "existing conditional settings")
	if got := git("-C", "special", "log", "-1", "--format=%an <%ae>"); got != "Conditional <conditional@example.test>" {
		t.Fatal(got)
	}
	git("init", "-q")
	git("commit", "--allow-empty", "-m", "new setup")
	if got := git("log", "-1", "--format=%an <%ae> / %cn <%ce>"); got != "lumiqo <noreply@lumiqot.com> / lumiqo <noreply@lumiqot.com>" {
		t.Fatal(got)
	}
	git("config", "--global", "user.name", "Existing")
	git("config", "--file", filepath.Join(config, "config"), "--unset", "user.email")
	for range 2 {
		if err := gitidentity.SeedGlobal(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := git("config", "--global", "--get", "user.name"); got != "Existing" {
		t.Fatal(got)
	}
	if got := git("config", "--get-all", "user.email"); got != "noreply@lumiqot.com" {
		t.Fatal(got)
	}
}
