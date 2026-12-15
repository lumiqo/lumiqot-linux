package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

//go:embed lumiqot-sessiondex.service
var sessiondexUnitFile []byte

const sessiondexUnit = "lumiqot-sessiondex.service"

func startSessiondex(ctx context.Context, armBoot bool) error {
	return startSocketUnit(ctx, sessiondexUnit, sessiondexUnitFile, sessiondexReady, armBoot)
}

func sessiondexReady(ctx context.Context, state unitState) (bool, error) {
	if err := verifyServiceExecutable(state.pid, "Sessiondex", "../libexec/lumiqot/sessiondex"); err != nil {
		return false, err
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(dir) {
		return false, errors.New("XDG_RUNTIME_DIR must be absolute")
	}
	return sessiondexHealth(ctx, filepath.Join(dir, "lumiqot-sessiondex.sock"))
}

func sessiondexHealth(ctx context.Context, socket string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/health", nil)
	if err != nil {
		return false, err
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	// Local indexing and watching are independent of broker connectivity.
	var health struct{ OK, Ready bool }
	const maxHealthSize = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHealthSize+1))
	if resp.StatusCode != http.StatusOK || err != nil || len(body) > maxHealthSize || json.Unmarshal(body, &health) != nil {
		return false, errors.New("invalid Sessiondex health response")
	}
	return health.OK && health.Ready, nil
}
