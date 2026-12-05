package workflow

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"syscall"
)

func natsEnvironmentPath(uid int) string {
	return fmt.Sprintf("/etc/lumiqo/nats/clients/%d.env", uid)
}

// Read Manager's fixed two-assignment format as data, without sourcing shell
// code. These same assignments are safe for systemd EnvironmentFile.
func readNATSEnvironment(path string) ([]string, error) {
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
	if !ok || !urlOK || !tokenOK || urlErr != nil || u.Scheme != "nats" || u.Hostname() != "127.0.0.1" ||
		u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery ||
		strings.ContainsAny(endpoint, "#,") || len(token) != 64 || tokenErr != nil {
		return nil, errors.New("invalid Manager NATS connection information; reapply NATS provisioning")
	}
	return []string{"NATS_URL=" + endpoint, "NATS_TOKEN=" + token}, nil
}
