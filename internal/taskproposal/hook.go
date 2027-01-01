// Package taskproposal prepares a single issue for human review after a failed Tasks run.
package taskproposal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

type event struct {
	Result, Runner, Repository, Catalog, Cwd, Task string
	EventID                                        string `json:"event_id"`
	RunID                                          string `json:"run_id"`
	ExitCode                                       *int   `json:"exit_code"`
}

type hook struct {
	Repo, Profile                    string
	dir, heads, worker, workerConfig string
	out                              io.Writer
}

const slug = `[a-zA-Z0-9_-][a-zA-Z0-9_.-]*/[.]*[a-zA-Z0-9_-][a-zA-Z0-9_.-]*`

var (
	repoName = regexp.MustCompile("^" + slug + "$")
	// Tasks may also live in the persistent local sibling of a repository.
	taskRepo = regexp.MustCompile("^" + slug + `(?:\+local)?$`)
	runID    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
)

func (e event) markers() (string, string) {
	key, _ := json.Marshal([]string{e.Runner, e.Repository, e.Catalog, e.Cwd, e.Task})
	return fmt.Sprintf("<!-- task:%x -->", sha256.Sum256(key)), fmt.Sprintf("<!-- event:%x -->", sha256.Sum256([]byte(e.EventID)))
}

func (e event) link() string { return fmt.Sprintf("[Run %s](lumiqot://runs/%s)", e.RunID, e.RunID) }
func (e event) exit() string {
	if e.ExitCode == nil {
		return "不明"
	}
	return fmt.Sprint(*e.ExitCode)
}

// Worker suffixes Gitea owners in heads and repository discovery. Issues about
// a persistent local repository are filed against its parent.
func target(name string) string {
	name = strings.TrimSuffix(name, "+local")
	owner, repo, _ := strings.Cut(name, "/")
	if user, ok := strings.CutSuffix(owner, ".gitea"); ok {
		return "gitea/" + user + "/" + repo
	}
	return "github/" + name
}

func Run(ctx context.Context, in io.Reader, out io.Writer, dir, heads, worker, workerConfig string) error {
	data, err := os.ReadFile(filepath.Join(dir, "task-proposal.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	h := hook{dir: dir, heads: heads, worker: worker, workerConfig: workerConfig, out: out}
	if err = json.Unmarshal(data, &h); err != nil {
		return errors.New("invalid task-proposal.json")
	}
	if h.Repo == "" {
		return nil
	}
	var e event
	if json.NewDecoder(in).Decode(&e) != nil {
		return errors.New("invalid task event")
	}
	if e.Result != "failed" {
		return nil
	}
	if !repoName.MatchString(h.Repo) || strings.TrimSpace(h.Profile) == "" {
		return errors.New("check task-proposal.json repo and profile")
	}
	if !runID.MatchString(e.RunID) || e.EventID == "" || e.Task == "" || e.Runner == "" || (e.Repository == "") == (e.Catalog == "") || e.Repository != "" && !taskRepo.MatchString(e.Repository) {
		return errors.New("invalid failed task identity")
	}
	// Serialize lookup and publication even when a manual replay overlaps delivery.
	lock, err := os.OpenFile(filepath.Join(dir, ".task-proposal.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	done, err := h.existing(ctx, e)
	if err != nil || done {
		return err
	}
	a, err := h.analyze(ctx, e)
	if err != nil {
		return err
	}
	if a.Class != "fix" {
		fmt.Fprintf(out, "%s %s: %s\n", e.RunID, a.Class, a.Reason)
		return nil
	}
	return h.propose(ctx, e, a)
}

// Never include command output (potentially raw logs or model text) in errors.
func command(ctx context.Context, input []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = 2 * time.Second
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", filepath.Base(name), args[0], err)
	}
	return data, nil
}
