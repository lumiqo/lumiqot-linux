package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

var repositoryName = regexp.MustCompile(`^[\w.+-]+/[\w.+-]+$`)

type report struct {
	IssueURL      string   `json:"issue_url"`
	Commit        string   `json:"commit"`
	LatestCommits []string `json:"latest_commits"`
	Origins       []struct {
		Commit string `json:"commit"`
		Remote string `json:"remote"`
		Repo   string `json:"repo"`
	} `json:"origins"`
}

// discover asks sessiondex for the issues and commits of a session. A timer
// tick skips a failed query; a strict caller gets the error.
func (s *Syncer) discover(ctx context.Context, ref string, strict bool) ([]*object, error) {
	var items []*object
	for _, command := range []string{"issues", "commits"} {
		found, err := s.query(ctx, command, ref)
		if err != nil {
			if strict || ctx.Err() != nil {
				return nil, err
			}
			log.Print(err)
			continue
		}
		items = append(items, found...)
	}
	return items, nil
}

func (s *Syncer) query(ctx context.Context, command, ref string) ([]*object, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	output, err := s.output(ctx, s.Sessiondex, command, ref, "--json")
	if err != nil {
		return nil, fmt.Errorf("sessiondex %s: %w", command, err)
	}
	var reports []report
	if err := json.Unmarshal(output, &reports); err != nil {
		return nil, fmt.Errorf("sessiondex %s: %w", command, err)
	}
	items := make([]*object, 0, len(reports))
	for _, r := range reports {
		item := newObject()
		if command == "issues" {
			if r.IssueURL == "" {
				return nil, errors.New("sessiondex issues: missing issue_url")
			}
			item.set("type", "issue")
			item.set("ref", r.IssueURL)
		} else {
			if r.Commit == "" {
				return nil, errors.New("sessiondex commits: missing commit")
			}
			// A rewrite changes the display SHA, not the identity of the change.
			latest, first, repo := r.Commit, r.Commit, ""
			if len(r.LatestCommits) > 0 {
				latest = r.LatestCommits[0]
			}
			if len(r.Origins) > 0 {
				if r.Origins[0].Commit != "" {
					first = r.Origins[0].Commit
				}
				repo = repository(r.Origins[0].Remote, r.Origins[0].Repo)
			}
			item.set("type", "commit")
			item.set("ref", latest)
			item.set("origin", first)
			item.set("repo", repo)
		}
		items = append(items, item)
	}
	return items, nil
}

// repository names a commit's repository like the Worker heads (OWNER/REPO, or
// OWNER.gitea/REPO on the managed Gitea), falling back to the checkout path.
func repository(remote, checkout string) string {
	remote = strings.Replace(remote, "git@github.com:", "https://github.com/", 1)
	if u, err := url.Parse(remote); err == nil {
		repo := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
		local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
		if local && !strings.HasSuffix(repo, "+local") {
			repo = strings.Replace(repo, "/", ".gitea/", 1)
		}
		if repositoryName.MatchString(repo) {
			return repo
		}
	}
	parts := slices.DeleteFunc(strings.Split(checkout, "/"), func(part string) bool { return part == "" })
	return strings.Join(parts[max(0, len(parts)-2):], "/")
}

func output(ctx context.Context, name string, args ...string) ([]byte, error) {
	data, err := exec.CommandContext(ctx, name, args...).Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, fmt.Errorf("%w: %.300s", err, strings.TrimSpace(string(exit.Stderr)))
	}
	return data, err
}
