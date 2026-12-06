package workflow

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func registeredSource(dir, digest string) ([]byte, error) {
	source, err := os.ReadFile(filepath.Join(dir, "workflow.py"))
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(source)) != digest {
		return nil, errors.New("registered workflow.py is missing or differs from the installed source")
	}
	program, err := os.ReadFile(filepath.Join(dir, "program", "workflow.py"))
	if err != nil || !bytes.Equal(program, runtimeSource(source)) {
		return nil, errors.New("runtime workflow.py is missing or differs from the registered program")
	}
	return source, nil
}

// RunRegistered is the non-root systemd entry point. Reading credentials here
// keeps user-configured files out of systemd's privileged EnvironmentFile parser.
func RunRegistered(home, name string) error {
	if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() || !filepath.IsAbs(home) || !namePattern.MatchString(name) {
		return errors.New("invalid workflow runtime account or name")
	}
	dir := filepath.Join(home, ".local", "share", "lumiqot", "script-workflows", name)
	r, err := load(dir)
	if err != nil {
		return err
	}
	if (r.Status != "installing" && r.Status != "installed") || !r.Repository.Published {
		return errors.New("workflow is unavailable for startup")
	}
	if _, err := registeredSource(dir, r.Digest); err != nil {
		return err
	}
	conn, err := natsEnvironment(r.WorkerConfig)
	if err != nil {
		return err
	}
	assignments := append(conn,
		"LUMIQOT_WORKFLOW_CONFIG="+filepath.Join(dir, recordName),
		"LUMIQOT_WORKFLOW_STATE_DIR="+r.StateDir,
		"PATH="+workflowPath(home), "UV_CACHE_DIR="+uvCache(home))
	for _, pair := range assignments {
		key, value, _ := strings.Cut(pair, "=")
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	if err := os.Chdir(filepath.Join(dir, "program")); err != nil {
		return err
	}
	return syscall.Exec(r.UVPath, []string{r.UVPath, "run", "--locked", "--no-config", "--script", "workflow.py"}, os.Environ())
}
