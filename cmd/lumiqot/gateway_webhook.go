package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const workerWebhookPath = "/hooks/github"

type workerWebhookSettings struct {
	SecretFile    string   `json:"secret_file"`
	Events        []string `json:"events"`
	Installations []int64  `json:"installations"`
}

func registerWorkerWebhook(args []string) error {
	flags := flag.NewFlagSet("gateway worker-webhook register", flag.ContinueOnError)
	secret := flags.String("secret-file", "", "absolute path to the private GitHub webhook secret file")
	installation := flags.Int64("installation", 0, "GitHub App installation ID")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || !filepath.IsAbs(*secret) || *installation <= 0 {
		return fmt.Errorf("%w: supply --secret-file and --installation", errUsage)
	}
	cmd, err := newGatewayCommand(context.Background(), "worker-webhook", "enable", "--path", workerWebhookPath)
	if err != nil {
		return err
	}
	raw, err := readWorkerWebhookFile(*secret, 4096)
	key := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if err != nil || len(key) < 32 || strings.ContainsAny(key, "\r\n\x00") {
		return errors.New("unreadable, insecure or invalid GitHub webhook secret file")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	settings := workerWebhookSettings{
		SecretFile:    *secret,
		Events:        []string{"issues", "issue_comment", "repository", "installation", "installation_repositories", "push", "label"},
		Installations: []int64{*installation},
	}
	if err := ensureWorkerWebhookSettings(filepath.Join(home, ".config", "lumiqot", "github-webhook.json"), settings); err != nil {
		return err
	}

	// Worker verification is available before publishing the forwarding route.
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func readWorkerWebhookFile(name string, max int64) ([]byte, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("GitHub webhook file must be regular and owner-only")
	}
	raw, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(raw)) > max {
		return nil, errors.New("cannot read GitHub webhook file or it exceeds its size limit")
	}
	return raw, nil
}

func ensureWorkerWebhookSettings(name string, settings workerWebhookSettings) error {
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".github-webhook-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	encoder := json.NewEncoder(f)
	encoder.SetIndent("", "  ")
	if err := errors.Join(encoder.Encode(settings), f.Sync(), f.Close()); err != nil {
		return err
	}
	// Link the complete file into place without overwriting another registration.
	if err := os.Link(f.Name(), name); !errors.Is(err, os.ErrExist) {
		return err
	}

	raw, err := readWorkerWebhookFile(name, 64<<10)
	var saved workerWebhookSettings
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err != nil || decoder.Decode(&saved) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return errors.New("Worker already has an unreadable github-webhook.json")
	}

	slices.Sort(saved.Events)
	slices.Sort(saved.Installations)
	expectedEvents := slices.Sorted(slices.Values(settings.Events))
	if saved.SecretFile != settings.SecretFile || !slices.Equal(slices.Compact(saved.Events), expectedEvents) ||
		!slices.Equal(slices.Compact(saved.Installations), settings.Installations) {
		return errors.New("Worker already has a different github-webhook.json")
	}
	return nil
}
