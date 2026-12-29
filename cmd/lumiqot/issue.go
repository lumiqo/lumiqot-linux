package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lumiqo/lumiqot-linux/internal/issuewait"
)

const issueStatusUsage = `  lumiqot issue status --all --json           Get one Worker issue snapshot
  lumiqot issue status --watch --jsonl        Stream a snapshot and subsequent changes
`

const issueUsage = issueStatusUsage + `  lumiqot issue wait ISSUE... [--any] [--timeout DURATION] [--since TIME] [--json]
                                              Wait for Worker to finish a turn of each issue
  lumiqot issue create --wait [--timeout DURATION] GH_OR_GT_ISSUE_CREATE_ARGS...
                                              Create an issue with gh or gt, then wait for it
`

const issueHelp = `Usage:
` + issueUsage + `
Status requires a Worker with issue-status and issue-status-watch support.
Watch emits one JSON object per line until disconnected or interrupted.

For wait and create, ISSUE is an issue URL (GitHub or the gt host), OWNER/REPO#N or OWNER.gitea/REPO#N.
Each turn_finished event is printed to stdout as one JSON line; a summary goes to stderr.
--since takes an RFC 3339 time or a duration ago (default: now). --timeout defaults to 6h.
Exit status: 0 implemented/answered; 2 pending/implemented_pending/stopped (reply needed);
3 failed/abandoned/invalid; 4 timeout; 5 unknown result; 1 other errors. With several
issues the worst status wins; --any ends at the first finished issue.
`

const defaultIssueWaitTimeout = 6 * time.Hour

// Replaced in tests.
var (
	issueGiteaHosts = detectGiteaHosts
	issueRunOutput  = func(ctx context.Context, name string, args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, name, args...).Output()
		return strings.TrimSpace(string(out)), err
	}
	issueWaitConnection = func() (string, string, error) { return hooksConnection() }
)

func issueCommand(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(issueHelp)
		if len(args) == 0 {
			return errUsage
		}
		return nil
	}
	switch args[0] {
	case "status":
		return issueStatus(args[1:])
	case "wait":
		return issueWait(args[1:])
	case "create":
		return issueCreate(args[1:])
	}
	return fmt.Errorf("%w: see lumiqot issue --help", errUsage)
}

// detectGiteaHosts returns the hosts that gt is signed in to.
func detectGiteaHosts() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, _ := issueRunOutput(ctx, "gt", "auth", "status")
	var hosts []string
	for _, line := range strings.Split(out, "\n") {
		field, _, _ := strings.Cut(line, "\t")
		if u, err := url.Parse(strings.TrimSpace(field)); err == nil && u.Host != "" && strings.HasPrefix(u.Scheme, "http") {
			hosts = append(hosts, u.Host)
		}
	}
	return hosts
}

func parseSince(s string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return now.Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("invalid --since %q: use RFC 3339 or a duration such as 30m", s)
}

func issueWait(args []string) error {
	var specs []string
	anyOf := false
	timeout := defaultIssueWaitTimeout
	since := time.Now()
	for i := 0; i < len(args); i++ {
		a := args[i]
		value := func() (string, error) {
			if _, v, ok := strings.Cut(a, "="); ok {
				return v, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("%w: %s needs a value", errUsage, a)
			}
			i++
			return args[i], nil
		}
		switch {
		case a == "--any":
			anyOf = true
		case a == "--json":
		case a == "--timeout" || strings.HasPrefix(a, "--timeout="):
			v, err := value()
			if err != nil {
				return err
			}
			if timeout, err = time.ParseDuration(v); err != nil || timeout <= 0 {
				return fmt.Errorf("%w: invalid --timeout %q", errUsage, v)
			}
		case a == "--since" || strings.HasPrefix(a, "--since="):
			v, err := value()
			if err != nil {
				return err
			}
			if since, err = parseSince(v, time.Now()); err != nil {
				return fmt.Errorf("%w: %v", errUsage, err)
			}
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("%w: unknown flag %s", errUsage, a)
		default:
			specs = append(specs, a)
		}
	}
	if len(specs) == 0 {
		return fmt.Errorf("%w: no issue given", errUsage)
	}
	hosts := issueGiteaHosts()
	var refs []issuewait.Ref
	for _, s := range specs {
		ref, err := issuewait.ParseRef(s, hosts)
		if err != nil {
			return fmt.Errorf("%w: %v", errUsage, err)
		}
		refs = append(refs, ref)
	}
	return waitForIssues(refs, anyOf, timeout, since)
}

func waitForIssues(refs []issuewait.Ref, anyOf bool, timeout time.Duration, since time.Time) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	for i := range refs {
		refs[i].RepositoryID = lookupRepositoryID(ctx, refs[i])
	}
	url, token, err := issueWaitConnection()
	if err != nil {
		return err
	}
	tracker, code, err := issuewait.Wait(ctx, url, token, refs, issuewait.Options{
		Any: anyOf, Timeout: timeout, Since: since,
		Finished: func(o *issuewait.Outcome) {
			fmt.Printf("%s\n", o.Raw)
			summary := fmt.Sprintf("%s: %s", o.Ref, o.Final.Result)
			if o.Final.AwaitingInput {
				summary += " (reply needed)"
			}
			if o.Final.Message != "" {
				summary += ": " + strings.SplitN(o.Final.Message, "\n", 2)[0]
			}
			fmt.Fprintln(os.Stderr, summary)
		},
	})
	if err != nil {
		return err
	}
	if code == issuewait.ExitTimeout || (!anyOf && !tracker.Finished()) {
		for _, o := range tracker.Outcomes {
			if o.Done {
				continue
			}
			state := "no event seen (queued, waiting for prerequisites, or Worker stopped)"
			if o.Progress != "" {
				state = "last event " + o.Progress + "; no turn_finished yet"
			}
			fmt.Fprintf(os.Stderr, "%s: timed out after %s: %s\n", o.Ref, timeout, state)
		}
	}
	if code != 0 {
		return &exitCodeError{Code: code}
	}
	return nil
}

// lookupRepositoryID returns 0 when the ID cannot be determined.
func lookupRepositoryID(ctx context.Context, ref issuewait.Ref) int64 {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	provider, repo := issuewait.CLIRepository(ref.Repository)
	var out string
	var err error
	if provider == issuewait.ProviderGitea {
		out, err = issueRunOutput(ctx, "gt", "repo", "view", "-R", repo, "--json", "id", "--jq", ".id")
	} else {
		out, err = issueRunOutput(ctx, "gh", "api", "repos/"+repo, "--jq", ".id")
	}
	if err != nil {
		return 0
	}
	id, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// splitCreateArgs removes --wait and --timeout, and finds -R/--repo.
// repoAt is the index in rest of the repository value, or -1.
func splitCreateArgs(args []string) (rest []string, wait bool, timeout time.Duration, repoAt int, err error) {
	timeout = defaultIssueWaitTimeout
	repoAt = -1
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--wait":
			wait = true
		case a == "--timeout" || strings.HasPrefix(a, "--timeout="):
			v, ok := strings.CutPrefix(a, "--timeout=")
			if !ok {
				if i+1 >= len(args) {
					return nil, false, 0, -1, fmt.Errorf("%w: --timeout needs a value", errUsage)
				}
				i++
				v = args[i]
			}
			if timeout, err = time.ParseDuration(v); err != nil || timeout <= 0 {
				return nil, false, 0, -1, fmt.Errorf("%w: invalid --timeout %q", errUsage, v)
			}
		case a == "-R" || a == "--repo":
			rest = append(rest, a)
			if i+1 < len(args) {
				i++
				rest = append(rest, args[i])
				repoAt = len(rest) - 1
			}
		case strings.HasPrefix(a, "--repo="):
			rest = append(rest, a)
			repoAt = len(rest) - 1
		case strings.HasPrefix(a, "-R") && len(a) > 2 && a[2] != '-':
			rest = append(rest, a)
			repoAt = len(rest) - 1
		default:
			rest = append(rest, a)
		}
	}
	return
}

func repoValue(arg string) string {
	if v, ok := strings.CutPrefix(arg, "--repo="); ok {
		return v
	}
	if strings.HasPrefix(arg, "-R") && len(arg) > 2 {
		return arg[2:]
	}
	return arg
}

func setRepoValue(arg, value string) string {
	if strings.HasPrefix(arg, "--repo=") {
		return "--repo=" + value
	}
	if strings.HasPrefix(arg, "-R") && len(arg) > 2 {
		return "-R" + value
	}
	return value
}

// remoteProvider decides the CLI from a Git remote URL.
func remoteProvider(remote string, giteaHosts []string) (string, bool) {
	host := ""
	if u, err := url.Parse(remote); err == nil && u.Host != "" {
		host = u.Hostname()
	} else if m := regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):`).FindStringSubmatch(remote); m != nil {
		host = m[1]
	}
	if host == "" {
		return "", false
	}
	if strings.EqualFold(host, "github.com") {
		return issuewait.ProviderGitHub, true
	}
	for _, h := range giteaHosts {
		if hh, _, _ := strings.Cut(h, ":"); strings.EqualFold(hh, host) {
			return issuewait.ProviderGitea, true
		}
	}
	return "", false
}

// chooseCreateCLI returns the CLI name and arguments for issue create.
func chooseCreateCLI(rest []string, repoAt int, giteaHosts []string, remote func() (string, error)) (string, []string, error) {
	if repoAt >= 0 {
		value := repoValue(rest[repoAt])
		provider, repo := issuewait.RepoProvider(value, giteaHosts)
		if provider == issuewait.ProviderGitea {
			out := append([]string(nil), rest...)
			out[repoAt] = setRepoValue(rest[repoAt], repo)
			return "gt", out, nil
		}
		return "gh", rest, nil
	}
	url, err := remote()
	if err != nil {
		return "", nil, errors.New("cannot tell whether to use gh or gt: no -R/--repo and no Git remote; pass -R")
	}
	switch provider, _ := remoteProvider(url, giteaHosts); provider {
	case issuewait.ProviderGitHub:
		return "gh", rest, nil
	case issuewait.ProviderGitea:
		return "gt", rest, nil
	}
	return "", nil, fmt.Errorf("cannot tell whether to use gh or gt from remote %q; pass -R", url)
}

var createdIssueURL = regexp.MustCompile(`https?://[^\s]+/issues/[0-9]+`)

func issueCreate(args []string) error {
	rest, wait, timeout, repoAt, err := splitCreateArgs(args)
	if err != nil {
		return err
	}
	if !wait {
		return fmt.Errorf("%w: issue create requires --wait; use gh or gt directly otherwise", errUsage)
	}
	hosts := issueGiteaHosts()
	cli, cliArgs, err := chooseCreateCLI(rest, repoAt, hosts, func() (string, error) {
		return issueRunOutput(context.Background(), "git", "remote", "get-url", "origin")
	})
	if err != nil {
		return err
	}
	// Start a little early so that a fast Worker cannot be missed.
	since := time.Now().Add(-30 * time.Second)
	var stdout bytes.Buffer
	cmd := exec.Command(cli, append([]string{"issue", "create"}, cliArgs...)...)
	cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr
	cmd.Stdout = io.MultiWriter(os.Stdout, &stdout)
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return &exitCodeError{Code: exit.ExitCode()}
		}
		return err
	}
	matches := createdIssueURL.FindAllString(stdout.String(), -1)
	if len(matches) == 0 {
		return fmt.Errorf("%s created no issue URL on stdout to wait for", cli)
	}
	ref, err := issuewait.ParseRef(matches[len(matches)-1], hosts)
	if err != nil {
		return err
	}
	return waitForIssues([]issuewait.Ref{ref}, false, timeout, since)
}
