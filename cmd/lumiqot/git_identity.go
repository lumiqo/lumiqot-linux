package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/lumiqo/lumiqot-linux/internal/gitidentity"
)

func gitIdentityCommand(args []string) error {
	switch {
	case slices.Equal(args, []string{"show"}):
		value, err := gitidentity.Read()
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(value)
	case len(args) == 3 && args[0] == "set":
		return gitidentity.Set(gitidentity.Identity{Name: args[1], Email: args[2]})
	case slices.Equal(args, []string{"clear"}):
		return gitidentity.Clear()
	}
	return errUsage
}

func gitCommand(args []string) error {
	env := os.Environ()
	optionCount := gitOptionCount(args)
	if gitNeedsIdentity(args[optionCount:]) {
		isolated := os.Getenv("LUMIQOT_GIT_ISOLATED") == "1"
		identity, err := gitidentity.Resolve(context.Background(), "", args[:optionCount], env, isolated)
		if err != nil {
			return err
		}
		env = identity.Environment(env)
	}
	return syscall.Exec(gitidentity.Git, append([]string{"git"}, args...), env)
}

func gitNeedsIdentity(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "am", "cherry-pick", "commit", "commit-tree", "merge", "notes", "pull", "rebase", "revert", "stash":
		return true
	case "var":
		return len(args) == 2 && (args[1] == "GIT_AUTHOR_IDENT" || args[1] == "GIT_COMMITTER_IDENT")
	default:
		return false
	}
}

// Keep Git's global options for identity lookup, including relative paths and
// repeated -C options. Git itself validates all arguments on execution.
func gitOptionCount(args []string) int {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "-C", arg == "-c", arg == "--config-env":
			index++
			if index >= len(args) {
				return len(args)
			}
		case strings.HasPrefix(arg, "-"):
		default:
			return index
		}
	}
	return len(args)
}

const managedGitBin = packageRoot + "/current/libexec/lumiqot/git-bin"

func installUserGitShim(home string) error {
	dir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	err := os.Symlink(filepath.Join(managedGitBin, "git"), filepath.Join(dir, "git"))
	if errors.Is(err, os.ErrExist) {
		// Preserve an existing user-supplied Git entry.
		return nil
	}
	return err
}
