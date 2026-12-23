package workflow

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
)

func natsEnvironmentPath(uid int) string {
	return fmt.Sprintf("/etc/lumiqo/nats/clients/%d.env", uid)
}

// The service and Worker use the same platform-provisioned credentials.
func workflowNATSEnvironment(workerConfig string) (string, error) {
	data, err := os.ReadFile(workerConfig)
	if errors.Is(err, os.ErrNotExist) {
		return natsEnvironmentPath(os.Getuid()), nil
	}
	if err != nil {
		return "", errors.New("cannot read Worker configuration")
	}
	var settings struct {
		NATS *struct {
			CredentialsFile string `json:"credentials_file"`
		} `json:"nats"`
	}
	if json.Unmarshal(data, &settings) != nil {
		return "", errors.New("cannot read Worker NATS configuration")
	}
	if settings.NATS == nil {
		return natsEnvironmentPath(os.Getuid()), nil
	}
	path := settings.NATS.CredentialsFile
	if !filepath.IsAbs(path) || strings.ContainsFunc(path, unicode.IsControl) {
		return "", errors.New("Worker nats.credentials_file must be an absolute path")
	}
	return path, nil
}

// NATSEnvironment returns NATS_URL and NATS_TOKEN assignments for the broker
// that the Worker with this configuration publishes to.
func NATSEnvironment(workerConfig string) ([]string, error) {
	return natsEnvironment(workerConfig)
}

// Read Manager's fixed two-assignment format as data, without sourcing shell
// code, as the non-root service user.
func natsEnvironment(workerConfig string) ([]string, error) {
	path, err := workflowNATSEnvironment(workerConfig)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("NATS connection information is missing; run sudo lumiqo-manager install nats for the Lumiqot runtime account")
	}
	if err != nil {
		return nil, fmt.Errorf("read NATS connection information: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 4096 {
		return nil, errors.New("NATS connection information must be a regular file with mode 0600")
	}
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil {
		return nil, err
	}
	endpoint, rest, ok := strings.Cut(string(data), "\n")
	endpoint, urlOK := strings.CutPrefix(endpoint, "NATS_URL=")
	token, tokenOK := strings.CutPrefix(strings.TrimSuffix(rest, "\n"), "NATS_TOKEN=")
	u, urlErr := url.Parse(endpoint)
	_, tokenErr := hex.DecodeString(token)
	if !ok || !urlOK || !tokenOK || urlErr != nil || u.Scheme != "nats" || u.Hostname() == "" ||
		u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery ||
		strings.ContainsAny(endpoint, "#,") || len(token) != 64 || tokenErr != nil {
		return nil, errors.New("invalid Manager NATS connection information; reapply NATS provisioning")
	}
	return []string{"NATS_URL=" + endpoint, "NATS_TOKEN=" + token}, nil
}
