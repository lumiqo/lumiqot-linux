package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"
)

//go:embed ENVIRONMENT-template.md
var defaultEnvironmentTemplate []byte

type environmentStatus struct {
	ManagedBin  string            `json:"managedBin"`
	Versions    map[string]string `json:"versions"`
	AptPackages string            `json:"aptPackages"`
}

func statusEnvironment(ctx context.Context, bin string) (any, error) {
	status := environmentStatus{ManagedBin: bin, Versions: map[string]string{}}
	for _, name := range []string{"uv", "mise", "node", "go", "duckdb", "python-analysis"} {
		arg := "--version"
		if name == "go" {
			arg = "version"
		}
		if data, err := statusCommand(ctx, 3, filepath.Join(bin, name), arg); err == nil {
			if value := strings.TrimSpace(string(data)); value != "" {
				status.Versions[name] = value
			}
		}
	}
	if data, err := statusCommand(ctx, 8, "dpkg-query", "-W", "-f=${db:Status-Status}\t${binary:Package} ${Version}\n"); err == nil {
		var packages strings.Builder
		for line := range strings.Lines(string(data)) {
			if value, installed := strings.CutPrefix(line, "installed\t"); installed {
				packages.WriteString(strings.TrimRight(value, "\r\n"))
				packages.WriteByte('\n')
			}
		}
		status.AptPackages = packages.String()
	}
	return status, ctx.Err()
}

func environmentTemplatePath(home string) string {
	return filepath.Join(home, ".config", "lumiqot", "ENVIRONMENT-template.md")
}

func installEnvironmentTemplate(home string) error {
	_, err := syncManagedTemplate(environmentTemplatePath(home), defaultEnvironmentTemplate)
	if err != nil {
		return fmt.Errorf("sync ENVIRONMENT template: %w", err)
	}
	return nil
}

func updateEnvironment(home string, status statusHistory) error {
	path := environmentTemplatePath(home)
	data, err := syncManagedTemplate(path, defaultEnvironmentTemplate)
	if err != nil {
		return fmt.Errorf("sync ENVIRONMENT template: %w", err)
	}
	source, err := template.New(filepath.Base(path)).Option("missingkey=error").Parse(string(data))
	if err != nil {
		return err
	}
	// Match the status JSON field names used by AGENTS templates. The home
	// directory is supplied separately so custom templates need not hardcode it.
	raw, err := json.Marshal(status)
	if err != nil {
		return err
	}
	var templateData map[string]any
	if err := json.Unmarshal(raw, &templateData); err != nil {
		return err
	}
	templateData["home"] = home
	var output bytes.Buffer
	if err := source.Execute(&output, templateData); err != nil {
		return err
	}
	path = filepath.Join(home, ".local", "share", "lumiqot", "docs", "ENVIRONMENT.md")
	// Replace the old Manager-owned symlink itself, never its target. This also
	// migrates a dangling link when the old environment payload was removed.
	info, err := os.Lstat(path)
	if err == nil && info.Mode().IsRegular() {
		existing, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Equal(existing, output.Bytes()) {
			return nil
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	return writeAgentsFile(path, output.Bytes(), true)
}
