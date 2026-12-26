package main

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestSplitCreateArgs(t *testing.T) {
	rest, wait, timeout, at, err := splitCreateArgs([]string{"--wait", "--timeout", "2h", "-t", "x", "-R", "o.gitea/r", "-b", "y"})
	if err != nil || !wait || timeout != 2*time.Hour || at != 3 || !slices.Equal(rest, []string{"-t", "x", "-R", "o.gitea/r", "-b", "y"}) {
		t.Fatal(rest, wait, timeout, at, err)
	}
	if _, _, _, _, err := splitCreateArgs([]string{"--timeout", "bad"}); err == nil {
		t.Fatal("bad timeout")
	}
	_, wait, timeout, at, _ = splitCreateArgs([]string{"-t", "x"})
	if wait || timeout != defaultIssueWaitTimeout || at != -1 {
		t.Fatal(wait, timeout, at)
	}
}

func TestChooseCreateCLI(t *testing.T) {
	hosts := []string{"127.0.0.1:3031"}
	noRemote := func() (string, error) { return "", errors.New("none") }
	remote := func(u string) func() (string, error) { return func() (string, error) { return u, nil } }
	cases := []struct {
		args    []string
		at      int
		remote  func() (string, error)
		cli     string
		want    []string
		wantErr bool
	}{
		{[]string{"-R", "o.gitea/r", "-t", "x"}, 1, noRemote, "gt", []string{"-R", "o/r", "-t", "x"}, false},
		{[]string{"--repo=o.gitea/r"}, 0, noRemote, "gt", []string{"--repo=o/r"}, false},
		{[]string{"-Ro.gitea/r"}, 0, noRemote, "gt", []string{"-Ro/r"}, false},
		{[]string{"-R", "http://127.0.0.1:3031/o/r"}, 1, noRemote, "gt", []string{"-R", "o/r"}, false},
		{[]string{"-R", "o/r"}, 1, noRemote, "gh", []string{"-R", "o/r"}, false},
		{[]string{"-t", "x"}, -1, remote("git@github.com:o/r.git"), "gh", []string{"-t", "x"}, false},
		{[]string{"-t", "x"}, -1, remote("http://127.0.0.1:3031/o/r.git"), "gt", []string{"-t", "x"}, false},
		{[]string{"-t", "x"}, -1, remote("https://example.com/o/r.git"), "", nil, true},
		{[]string{"-t", "x"}, -1, noRemote, "", nil, true},
	}
	for i, c := range cases {
		cli, args, err := chooseCreateCLI(c.args, c.at, hosts, c.remote)
		if (err != nil) != c.wantErr || cli != c.cli || !slices.Equal(args, c.want) {
			t.Errorf("case %d: %s %v %v", i, cli, args, err)
		}
	}
}
