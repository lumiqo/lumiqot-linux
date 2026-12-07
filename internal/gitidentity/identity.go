// Package gitidentity resolves the identity of new Lumiqot Git commits.
package gitidentity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const Git = "/usr/bin/git"

const (
	DefaultName  = "lumiqo"
	DefaultEmail = "noreply@lumiqot.com"
)

type Identity struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type Roles struct {
	Author    Identity `json:"author"`
	Committer Identity `json:"committer"`
}

func (i Identity) valid() bool {
	invalid := func(r rune) bool { return unicode.IsControl(r) || r == '<' || r == '>' }
	// Git trims these punctuation characters from the ends of identities.
	const punctuation = "\"',:;<>\\"
	if i.Name == "" || !utf8.ValidString(i.Name) || strings.TrimSpace(i.Name) != i.Name ||
		strings.Trim(i.Name, punctuation) != i.Name || strings.IndexFunc(i.Name, invalid) >= 0 ||
		!utf8.ValidString(i.Email) || strings.Trim(i.Email, punctuation) != i.Email ||
		strings.IndexFunc(i.Email, func(r rune) bool { return unicode.IsSpace(r) || invalid(r) }) >= 0 {
		return false
	}
	addr, err := mail.ParseAddress(i.Email)
	return err == nil && addr.Name == "" && addr.Address == i.Email
}

func configPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "lumiqot", "git-identity.json"), nil
}

func Read() (*Identity, error) {
	path, err := configPath()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var value Identity
	if json.Unmarshal(raw, &value) != nil || !value.valid() {
		return nil, errors.New("invalid Lumiqot Git identity: set a valid name and email together, or clear the setting")
	}
	return &value, nil
}

func Set(value Identity) error {
	if !value.valid() {
		return errors.New("a nonempty Git name and valid email are required")
	}
	path, err := configPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".git-identity-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	writeErr := json.NewEncoder(temp).Encode(value)
	if err := errors.Join(writeErr, temp.Sync(), temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func Clear() error {
	path, err := configPath()
	if err != nil {
		return err
	}
	err = os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Resolve accepts the Git global options preceding the subcommand (including
// -C and -c) so Git performs its usual repository discovery and config lookup.
// Isolated callers use the user's config only for this read-only identity probe.
func Resolve(ctx context.Context, dir string, options, env []string, isolated bool) (Roles, error) {
	override, err := Read()
	if err != nil {
		return Roles{}, err
	}
	if override != nil {
		return Roles{*override, *override}, nil
	}
	if isolated {
		env = without(env, "GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_GLOBAL")
	}
	probe := func(role string) Identity {
		args := append([]string(nil), options...)
		// Disable Git's guesses from the hostname and account database.
		args = append(args, "-c", "user.useConfigOnly=true", "var", role)
		cmd := exec.CommandContext(ctx, Git, args...)
		cmd.Dir, cmd.Env = dir, without(env, "EMAIL", "GIT_AUTHOR_DATE", "GIT_COMMITTER_DATE")
		if out, err := cmd.Output(); err == nil {
			name, rest, ok := strings.Cut(string(out), " <")
			email, _, closed := strings.Cut(rest, "> ")
			value := Identity{name, email}
			if ok && closed && value.valid() {
				return value
			}
		}
		return Identity{DefaultName, DefaultEmail}
	}
	return Roles{probe("GIT_AUTHOR_IDENT"), probe("GIT_COMMITTER_IDENT")}, ctx.Err()
}

func (r Roles) Environment(env []string) []string {
	env = without(env, "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL")
	return append(env, "GIT_AUTHOR_NAME="+r.Author.Name, "GIT_AUTHOR_EMAIL="+r.Author.Email,
		"GIT_COMMITTER_NAME="+r.Committer.Name, "GIT_COMMITTER_EMAIL="+r.Committer.Email)
}

func without(env []string, keys ...string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		keep := true
		for _, excluded := range keys {
			if key == excluded {
				keep = false
				break
			}
		}
		if keep {
			out = append(out, entry)
		}
	}
	return out
}

// SeedGlobal fills missing effective system/global values as the managed user.
func SeedGlobal(ctx context.Context) error {
	if os.Geteuid() == 0 {
		return errors.New("initialize Git identity as the managed user")
	}
	var env []string
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GIT_") {
			env = append(env, value)
		}
	}
	var defaults strings.Builder
	for _, entry := range [][3]string{{"user.name", "name", DefaultName}, {"user.email", "email", DefaultEmail}} {
		cmd := exec.CommandContext(ctx, Git, "config", "--get", entry[0])
		cmd.Dir, cmd.Env, cmd.Stderr = "/", env, os.Stderr
		if err := cmd.Run(); err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				return fmt.Errorf("read Git %s: %w", entry[0], err)
			}
			fmt.Fprintf(&defaults, "\t%s = %s\n", entry[1], entry[2])
		}
	}
	if defaults.Len() == 0 {
		return nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	return prependGitConfig(filepath.Join(dir, "git", "config"), "[user]\n"+defaults.String())
}

// Git reads the XDG global config before ~/.gitconfig. Put defaults first so
// later values, including repository-specific user includes, retain priority.
func prependGitConfig(path, defaults string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	} else if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		lock.Close()
		if !renamed {
			os.Remove(lock.Name())
		}
	}()
	existing, err := os.ReadFile(path)
	if err == nil {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if err := lock.Chmod(info.Mode().Perm()); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// A UTF-8 byte-order mark belongs at the beginning of the config file.
	const bom = "\xef\xbb\xbf"
	if remainder, ok := bytes.CutPrefix(existing, []byte(bom)); ok {
		defaults = bom + defaults
		existing = remainder
	}
	_, writeErr := lock.WriteString(defaults)
	_, copyErr := lock.Write(existing)
	if err := errors.Join(writeErr, copyErr, lock.Sync(), lock.Close()); err != nil {
		return err
	}
	if err := os.Rename(lock.Name(), path); err != nil {
		return err
	}
	renamed = true
	return nil
}
