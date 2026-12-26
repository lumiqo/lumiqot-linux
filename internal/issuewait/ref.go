// Package issuewait waits for Worker issue turns to finish by watching the
// turn_finished events on JetStream.
package issuewait

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	ProviderGitHub = "github"
	ProviderGitea  = "gitea"
	giteaSuffix    = ".gitea"
)

// Ref identifies one issue. Repository is in Worker's notation:
// OWNER/REPO for GitHub and OWNER.gitea/REPO for managed Gitea.
type Ref struct {
	Provider     string
	Repository   string
	Number       int
	RepositoryID int64 // 0 when unknown
}

func (r Ref) String() string { return fmt.Sprintf("%s#%d", r.Repository, r.Number) }

// WorkerRepository converts a CLI repository name (what gh/gt take after -R)
// into Worker's notation.
func WorkerRepository(provider, cliRepo string) string {
	if provider != ProviderGitea {
		return cliRepo
	}
	owner, name, ok := strings.Cut(cliRepo, "/")
	if !ok {
		return cliRepo
	}
	return owner + giteaSuffix + "/" + name
}

// CLIRepository converts Worker's notation into the provider and the name for
// gh/gt -R.
func CLIRepository(workerRepo string) (provider, cliRepo string) {
	owner, name, ok := strings.Cut(workerRepo, "/")
	if ok {
		if base, found := strings.CutSuffix(owner, giteaSuffix); found && base != "" {
			return ProviderGitea, base + "/" + name
		}
	}
	return ProviderGitHub, workerRepo
}

var (
	shortRef  = regexp.MustCompile(`^([A-Za-z0-9_.-]+(?:\.gitea)?)/([A-Za-z0-9_.-]+)#([0-9]+)$`)
	issuePath = regexp.MustCompile(`^/([^/]+)/([^/]+)/issues/([0-9]+)/?$`)
)

// ParseRef accepts issue URLs and OWNER/REPO#N, OWNER.gitea/REPO#N. Hosts in
// giteaHosts (host or host:port) are treated as managed Gitea.
func ParseRef(s string, giteaHosts []string) (Ref, error) {
	s = strings.TrimSpace(s)
	if m := shortRef.FindStringSubmatch(s); m != nil {
		n, err := strconv.Atoi(m[3])
		if err != nil || n <= 0 {
			return Ref{}, fmt.Errorf("invalid issue number in %q", s)
		}
		provider, repo := CLIRepository(m[1] + "/" + m[2])
		return Ref{Provider: provider, Repository: WorkerRepository(provider, repo), Number: n}, nil
	}
	u, err := url.Parse(s)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		if m := issuePath.FindStringSubmatch(u.Path); m != nil {
			n, err := strconv.Atoi(m[3])
			if err != nil || n <= 0 {
				return Ref{}, fmt.Errorf("invalid issue number in %q", s)
			}
			repo := m[1] + "/" + m[2]
			switch {
			case strings.EqualFold(u.Host, "github.com"):
				return Ref{Provider: ProviderGitHub, Repository: repo, Number: n}, nil
			case hostListed(u.Host, giteaHosts):
				return Ref{Provider: ProviderGitea, Repository: WorkerRepository(ProviderGitea, repo), Number: n}, nil
			}
			return Ref{}, fmt.Errorf("unknown issue host %q (not github.com or the gt host)", u.Host)
		}
	}
	return Ref{}, fmt.Errorf("invalid issue %q: use an issue URL, OWNER/REPO#N or OWNER.gitea/REPO#N", s)
}

func hostListed(host string, hosts []string) bool {
	for _, h := range hosts {
		if strings.EqualFold(h, host) {
			return true
		}
	}
	return false
}

// RepoProvider decides the CLI for a -R/--repo value: OWNER.gitea/REPO and
// URLs on a Gitea host select gt (returning OWNER/REPO); others select gh.
func RepoProvider(value string, giteaHosts []string) (provider, cliRepo string) {
	if u, err := url.Parse(value); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) >= 2 {
			repo := parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")
			if hostListed(u.Host, giteaHosts) {
				return ProviderGitea, repo
			}
			return ProviderGitHub, repo
		}
	}
	// HOST/OWNER/REPO as gh accepts is left to gh.
	return CLIRepository(value)
}
