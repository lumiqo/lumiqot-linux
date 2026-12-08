package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// installedCLIPath resolves a component relative to the installed lumiqot binary.
func installedCLIPath(parts ...string) (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{filepath.Dir(executable)}, parts...)...), nil
}

func cliEnvironment(key, value string) []string {
	prefix := key + "="
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, prefix)
	})
	return append(env, prefix+value)
}

func execCLI(binary, argv0 string, args, env []string) error {
	path, err := exec.LookPath(binary)
	if err != nil {
		return err
	}
	return syscall.Exec(path, append([]string{argv0}, args...), env)
}
