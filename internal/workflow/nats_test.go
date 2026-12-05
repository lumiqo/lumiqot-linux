package workflow

import (
	"archive/tar"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWorkflowNATSMissing(t *testing.T) {
	i, units := makeInstaller(t, archive(t,
		archiveFile{"demo/.lumiqo/workflow.yaml", "version: 1\nname: demo\nsetup: [[/usr/bin/true]]\n", tar.TypeReg, 0644},
	))
	t.Setenv("NATS_URL", "nats://127.0.0.1:4222")
	t.Setenv("NATS_TOKEN", workflowTestToken)
	if err := os.Remove(i.natsEnvironment); err != nil {
		t.Fatal(err)
	}
	cfg, err := i.Install(t.Context(), "owner/workflow", "", "demo", nil)
	if cfg != nil || err == nil || !strings.Contains(err.Error(), "NATS connection information is missing") {
		t.Fatalf("expected missing Manager connection information: %v", err)
	}
	if len(units.files) != 0 {
		t.Fatal("registered services without NATS connection information")
	}
	if entries, err := i.registry.List(); err != nil || len(entries) != 0 {
		t.Fatalf("reserved a shortcut without NATS connection information: %v", err)
	}
}

func TestWorkflowNATSJetStream(t *testing.T) {
	server, cli := os.Getenv("LUMIQO_NATS_SERVER_TEST"), os.Getenv("LUMIQO_NATS_CLI_TEST")
	if !filepath.IsAbs(server) || !filepath.IsAbs(cli) {
		t.Skip("set LUMIQO_NATS_SERVER_TEST and LUMIQO_NATS_CLI_TEST to absolute binary paths")
	}
	dir := t.TempDir()
	config := filepath.Join(dir, "nats.conf")
	writeFile(t, config, fmt.Sprintf(`
		host: 127.0.0.1
		port: -1
		ports_file_dir: %q
		jetstream { store_dir: %q }
		authorization { token: $NATS_TOKEN }
	`, dir, filepath.Join(dir, "store")), 0600)
	cmd := exec.CommandContext(t.Context(), server, "-c", config)
	cmd.Env = []string{"NATS_TOKEN=" + workflowTestToken}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	portFile := filepath.Join(dir, fmt.Sprintf("%s_%d.ports", filepath.Base(server), cmd.Process.Pid))
	var endpoint string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		var ports struct {
			NATS []string `json:"nats"`
		}
		data, err := os.ReadFile(portFile)
		if err == nil && json.Unmarshal(data, &ports) == nil && len(ports.NATS) == 1 &&
			strings.HasPrefix(ports.NATS[0], "nats://127.0.0.1:") {
			endpoint = ports.NATS[0]
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if endpoint == "" {
		t.Fatal("isolated NATS server did not advertise a loopback endpoint")
	}

	manifest := `version: 1
name: demo
setup:
  - [./prepare]
services:
  - name: discovery
    command: [/usr/bin/true]
`
	// The pinned CLI's JSON Schema dependency parses the working directory
	// as a file URL. Use a simple directory for CLI commands in this fixture.
	script := `#!/bin/sh
set -eu
test "${NATS_URL:?}" = "$TEST_ENDPOINT"
test -n "${NATS_TOKEN:?}"
cd /
"$TEST_NATS_CLI" --no-context request --raw '$JS.API.STREAM.CREATE.WORKFLOW' '{"name":"WORKFLOW","subjects":["workflow.test"]}' | /usr/bin/grep -q '"config"'
"$TEST_NATS_CLI" --no-context request --raw workflow.test hello | /usr/bin/grep -q '"stream":"WORKFLOW"'
"$TEST_NATS_CLI" --no-context consumer add WORKFLOW SETUP --pull --deliver=all --ack=explicit --defaults >/dev/null
"$TEST_NATS_CLI" --no-context consumer next WORKFLOW SETUP | /usr/bin/grep -q hello
"$TEST_NATS_CLI" --no-context consumer rm WORKFLOW SETUP --force >/dev/null
`
	t.Setenv("TEST_ENDPOINT", endpoint)
	t.Setenv("TEST_NATS_CLI", cli)
	i, units := makeInstaller(t, archive(t,
		archiveFile{"demo/.lumiqo/workflow.yaml", manifest, tar.TypeReg, 0644},
		archiveFile{"demo/prepare", script, tar.TypeReg, 0755},
	))
	writeFile(t, i.natsEnvironment, "NATS_URL="+endpoint+"\nNATS_TOKEN="+workflowTestToken+"\n", 0600)
	cfg, err := i.Install(t.Context(), "owner/workflow", "", "demo", nil)
	if err != nil {
		t.Fatal(err)
	}
	record, err := os.ReadFile(filepath.Join(i.path(cfg.ID), recordName))
	if err != nil {
		t.Fatal(err)
	}
	unit := units.files[unitName(cfg.ID, "discovery")]
	if !strings.Contains(unit, "EnvironmentFile="+natsEnvironmentPath(os.Getuid())+"\n") {
		t.Fatal("service does not read the Manager connection file")
	}
	shortcut, err := os.ReadFile(i.registry.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, contents := range []string{string(record), unit, string(shortcut)} {
		if strings.Contains(contents, workflowTestToken) || strings.Contains(contents, "NATS_TOKEN=") {
			t.Fatal("NATS token leaked into installation metadata")
		}
	}
}
