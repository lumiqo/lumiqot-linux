package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	namespace = "workflow"
	orgMarker = "Lumiqot Workflow installer namespace"
)

type gitea struct {
	URL        string `json:"url"`
	InstanceID string `json:"instance_id"`
	DataDir    string `json:"data_dir"`
	Tea        string `json:"tea"`
	token      string
}

type remoteRepo struct {
	ID            int64  `json:"id"`
	Name          string `json:"full_name"`
	Description   string `json:"description"`
	Private       bool   `json:"private"`
	HasIssues     bool   `json:"has_issues"`
	DefaultBranch string `json:"default_branch"`
	Empty         bool   `json:"empty"`
	Archived      bool   `json:"archived"`
	Mirror        bool   `json:"mirror"`
}

var errMissing = errors.New("resource not found")

func managedGitea(ctx context.Context, worker, config string) (*gitea, error) {
	out, err := exec.CommandContext(ctx, worker, "-config", config, "-mode", "gitea-status").Output()
	if err != nil {
		return nil, errors.New("Managed Gitea is unavailable; check Worker gitea-status or run gitea-setup")
	}
	var g gitea
	if err := json.Unmarshal(out, &g); err != nil {
		return nil, errors.New("invalid Worker gitea-status response")
	}
	base, err := url.Parse(g.URL)
	if err != nil || base.Scheme != "http" || base.Hostname() != "127.0.0.1" ||
		base.Port() == "" || base.User != nil || base.Path != "" || base.RawQuery != "" || base.Fragment != "" ||
		!filepath.IsAbs(g.DataDir) || !filepath.IsAbs(g.Tea) || g.InstanceID == "" {
		return nil, errors.New("Managed Gitea connection information is incomplete")
	}
	data, err := os.ReadFile(filepath.Join(g.DataDir, "credentials.json"))
	if err != nil {
		return nil, errors.New("Managed Gitea credentials are unavailable")
	}
	var credentials struct {
		Token      string `json:"token"`
		InstanceID string `json:"instance_id"`
		PortNumber int    `json:"port"`
	}
	if json.Unmarshal(data, &credentials) != nil || credentials.Token == "" ||
		g.InstanceID != credentials.InstanceID || base.Port() != fmt.Sprint(credentials.PortNumber) {
		return nil, errors.New("Managed Gitea credentials do not match Worker status")
	}
	g.token = credentials.Token
	return &g, nil
}

func (g *gitea) request(ctx context.Context, method, endpoint string, input, output any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	return g.withResponse(ctx, method, endpoint, body, func(body io.Reader) error {
		if output != nil {
			return json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(output)
		}
		return nil
	})
}

func (g *gitea) withResponse(ctx context.Context, method, endpoint string, body io.Reader, read func(io.Reader) error) error {
	req, err := http.NewRequestWithContext(ctx, method, g.URL+"/api/v1/"+endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+g.token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return errMissing
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Managed Gitea %s %s returned HTTP %d", method, endpoint, response.StatusCode)
	}
	return read(response.Body)
}

var giteaSourcePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+$`)

func validGiteaSource(source string) bool {
	owner, repo, _ := strings.Cut(source, "/")
	return giteaSourcePattern.MatchString(source) && owner != "." && owner != ".." && repo != "." && repo != ".."
}

func (g *gitea) resolveRevision(ctx context.Context, source, ref string) (string, error) {
	if ref == "" {
		repo, err := g.repository(ctx, source)
		if err != nil {
			return "", fmt.Errorf("read Managed Gitea package repository %s: %w", source, err)
		}
		if repo.DefaultBranch == "" {
			return "", fmt.Errorf("Managed Gitea package repository %s has no default branch", source)
		}
		ref = "refs/heads/" + repo.DefaultBranch
	}
	if strings.TrimSpace(ref) == "" || strings.ContainsFunc(ref, unicode.IsControl) || ref == "." || ref == ".." {
		return "", errors.New("invalid Gitea revision")
	}
	var commit struct {
		SHA string `json:"sha"`
	}
	endpoint := "repos/" + source + "/git/commits/" + url.PathEscape(ref) + "?stat=false&verification=false&files=false"
	if err := g.request(ctx, http.MethodGet, endpoint, nil, &commit); err != nil {
		return "", fmt.Errorf("resolve Managed Gitea revision for %s: %w", source, err)
	}
	if !gitObjectIDPattern.MatchString(commit.SHA) {
		return "", fmt.Errorf("Managed Gitea returned an invalid commit SHA for %s", source)
	}
	return commit.SHA, nil
}

func (g *gitea) downloadPackage(ctx context.Context, source, revision, destination string) error {
	if !gitObjectIDPattern.MatchString(revision) {
		return errors.New("Managed Gitea archive requires a full commit SHA")
	}
	endpoint := "repos/" + source + "/archive/" + revision + ".tar.gz"
	if err := g.withResponse(ctx, http.MethodGet, endpoint, nil, func(body io.Reader) error {
		return extractPackage(body, destination)
	}); err != nil {
		return fmt.Errorf("Managed Gitea archive for %s: %w", source, err)
	}
	return nil
}

// A private organization keeps workflow names under one owner and uses the
// Worker's existing admin search and Issue authorization.
func (g *gitea) organization(ctx context.Context, create bool) error {
	var org struct {
		ID          int64  `json:"id"`
		Description string `json:"description"`
		Visibility  string `json:"visibility"`
	}
	err := g.request(ctx, "GET", "orgs/"+namespace, nil, &org)
	if errors.Is(err, errMissing) {
		err = g.request(ctx, "GET", "users/"+namespace, nil, nil)
		if err == nil {
			return errors.New("Gitea login workflow already exists")
		}
		if !errors.Is(err, errMissing) {
			return err
		}
		if !create {
			return nil
		}
		err = g.request(ctx, "POST", "orgs", map[string]any{
			"username": namespace, "visibility": "private", "description": orgMarker,
		}, &org)
	}
	if err != nil {
		return err
	}
	if org.ID <= 0 || org.Description != orgMarker || org.Visibility != "private" {
		return errors.New("Gitea organization workflow is not the installer's private namespace")
	}
	return nil
}

func (g *gitea) repository(ctx context.Context, name string) (remoteRepo, error) {
	var repo remoteRepo
	err := g.request(ctx, "GET", "repos/"+name, nil, &repo)
	return repo, err
}

func (g *gitea) ensureRepository(ctx context.Context, repo taskRepository, marker string) (int64, error) {
	remote, err := g.repository(ctx, repo.Name)
	if errors.Is(err, errMissing) && repo.ID == 0 {
		_, short, _ := strings.Cut(repo.Name, "/")
		err = g.request(ctx, "POST", "orgs/"+namespace+"/repos", map[string]any{
			"name": short, "private": true, "auto_init": false, "default_branch": "main", "description": marker,
		}, &remote)
	}
	if err != nil {
		return 0, err
	}
	if remote.ID <= 0 || remote.Description != marker || remote.Name != repo.Name ||
		(repo.ID != 0 && remote.ID != repo.ID) ||
		!remote.Private || remote.Archived || remote.Mirror ||
		(remote.DefaultBranch != "" && remote.DefaultBranch != "main") {
		return 0, fmt.Errorf("repository %s does not match the saved creation intent", repo.Name)
	}
	// Empty repositories use the server's default Issue setting. Enabling it
	// on a repo owned by this operation makes it eligible for Worker discovery.
	if !remote.HasIssues {
		if err := g.request(ctx, "PATCH", "repos/"+repo.Name, map[string]bool{"has_issues": true}, nil); err != nil {
			return 0, err
		}
	}
	return remote.ID, nil
}

func (g *gitea) verifyPublished(ctx context.Context, expected taskRepository, marker string) error {
	// Gitea can update its empty-repository metadata shortly after receive-pack.
	deadline := time.Now().Add(5 * time.Second)
	for {
		remote, err := g.repository(ctx, expected.Name)
		if err != nil {
			return err
		}
		if remote.ID != expected.ID || remote.Name != expected.Name || remote.Description != marker ||
			!remote.Private || remote.Archived || remote.Mirror {
			return fmt.Errorf("repository %s changed identity or protection during publication", expected.Name)
		}
		if !remote.Empty && remote.HasIssues && remote.DefaultBranch == "main" {
			return nil
		}
		if !remote.Empty || time.Now().After(deadline) {
			return fmt.Errorf("repository %s is not eligible for Worker discovery; check Gitea and resume", expected.Name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (g *gitea) publish(ctx context.Context, repo taskRepository, directory string) error {
	remote := g.URL + "/" + repo.Name + ".git"
	helper := "!'" + strings.ReplaceAll(g.Tea, "'", "'\\''") + "' login helper"
	run := func(args ...string) (string, error) {
		return git(ctx, directory, nil, append([]string{
			"-c", "credential.helper=" + helper, "-c", "http.followRedirects=false",
		}, args...)...)
	}
	refs, err := run("ls-remote", "--refs", remote)
	if err != nil {
		return err
	}
	if strings.TrimSpace(refs) == repo.Commit+"\trefs/heads/main" {
		return nil
	}
	if refs != "" {
		return fmt.Errorf("repository %s contains refs; refusing to modify it", repo.Name)
	}
	_, err = run("push", "--force-with-lease=refs/heads/main:", remote, repo.Commit+":refs/heads/main")
	return err
}
