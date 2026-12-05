package workflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func git(ctx context.Context, dir string, input io.Reader, args ...string) (string, error) {
	options := []string{"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false", "-c", "push.gpgsign=false"}
	cmd := exec.CommandContext(ctx, "git", append(options, args...)...)
	cmd.Dir, cmd.Stdin = dir, input
	cmd.Env = gitEnvironment()
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s failed: %w", gitAction(args), err)
	}
	return string(output), nil
}

func gitAction(args []string) string {
	for len(args) >= 2 && args[0] == "-c" {
		args = args[2:]
	}
	return args[0]
}

func gitEnvironment() []string {
	var env []string
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GIT_") {
			env = append(env, value)
		}
	}
	return append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0")
}

// Write regular files directly as Git blobs. This preserves ignored files,
// executable bits and bytes even when the template defines attributes.
func initialCommit(ctx context.Context, directory, template, repository string, createdAt time.Time) (string, error) {
	if _, err := git(ctx, directory, nil, "init", "--quiet", "--bare", "--initial-branch=main", "--object-format=sha1", "--template="); err != nil {
		return "", err
	}
	type entry struct {
		Path string
		Mode string
	}
	var entries []entry
	var paths strings.Builder
	err := filepath.WalkDir(template, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		relative, err := filepath.Rel(template, file)
		if err != nil || !validPath(relative) {
			return fmt.Errorf("invalid template path %q", file)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("template file %q is not regular", relative)
		}
		mode := "100644"
		if info.Mode()&0100 != 0 {
			mode = "100755"
		}
		entries = append(entries, entry{relative, mode})
		fmt.Fprintln(&paths, file)
		return nil
	})
	if err != nil {
		return "", err
	}
	objects, err := git(ctx, directory, strings.NewReader(paths.String()), "hash-object", "-w", "--stdin-paths", "--no-filters")
	if err != nil {
		return "", err
	}
	hashes := strings.Fields(objects)
	if len(entries) != len(hashes) {
		return "", errors.New("unexpected number of Git template objects")
	}
	var index strings.Builder
	for i, entry := range entries {
		if !shaPattern.MatchString(hashes[i]) {
			return "", errors.New("invalid Git template object")
		}
		fmt.Fprintf(&index, "%s %s\t%s\x00", entry.Mode, hashes[i], entry.Path)
	}
	if len(entries) != 0 {
		if _, err := git(ctx, directory, strings.NewReader(index.String()), "update-index", "-z", "--index-info"); err != nil {
			return "", err
		}
	}
	tree, err := git(ctx, directory, nil, "write-tree")
	if err != nil {
		return "", err
	}
	// Use stable metadata so a retry recreates exactly the same root commit.
	cmd := exec.CommandContext(ctx, "git", "commit-tree", strings.TrimSpace(tree), "-m", "Initialize Workflow task repository "+repository)
	cmd.Dir = directory
	date := createdAt.UTC().Format(time.RFC3339)
	cmd.Env = append(gitEnvironment(),
		"GIT_AUTHOR_NAME=Lumiqot Workflow", "GIT_AUTHOR_EMAIL=workflow@lumiqot.local",
		"GIT_COMMITTER_NAME=Lumiqot Workflow", "GIT_COMMITTER_EMAIL=workflow@lumiqot.local",
		"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("create initial Git commit: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}
