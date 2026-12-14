package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"text/template"
	"time"
)

//go:embed ENVIRONMENT-template.md
var defaultEnvironmentTemplate []byte

type runtimeInstallation struct {
	Version string `json:"version"`
	Path    string `json:"path"`
}

type languageStatus struct {
	ID            string                `json:"id"`
	Name          string                `json:"name"`
	State         string                `json:"state"`
	Version       string                `json:"version"`
	Path          string                `json:"path"`
	Source        string                `json:"source"`
	Installations []runtimeInstallation `json:"installations"`
}

type runtimePolicy struct {
	NodeMajor             int `json:"nodeMajor"`
	GoMajor               int `json:"goMajor"`
	MinimumReleaseAgeDays int `json:"minimumReleaseAgeDays"`
}

type commandStatus struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// commonCommands lists general-purpose commands whose availability agents
// often need to know. Alternatives cover Ubuntu's renamed binaries.
var commonCommands = []struct {
	name         string
	alternatives []string
}{
	{"git", nil}, {"gh", nil}, {"docker", nil}, {"curl", nil}, {"jq", nil},
	{"rg", nil}, {"fd", []string{"fdfind"}}, {"sqlite3", nil}, {"make", nil},
	{"gcc", nil}, {"cmake", nil}, {"ffmpeg", nil}, {"blender", nil},
	{"zstd", nil}, {"7z", nil},
}

type environmentStatus struct {
	ManagedBin     string            `json:"managedBin"`
	Versions       map[string]string `json:"versions"`
	Languages      []languageStatus  `json:"languages"`
	Policy         *runtimePolicy    `json:"policy"`
	InventoryError string            `json:"inventoryError"`
	Commands       []commandStatus   `json:"commands"`
	// Deprecated: the default template no longer renders the package list.
	// Kept so customized templates that reference it continue to render.
	AptPackages string `json:"aptPackages"`
}

// Probe outside the caller's project so version checks cannot select/download
// a toolchain from that project's go.mod or run project-specific mise hooks.
func environmentCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	bounded, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(bounded, name, args...)
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

func environmentVersion(ctx context.Context, name, arg string) ([]byte, error) {
	bounded, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(bounded, name, arg)
	cmd.Dir = "/"
	cmd.Env = append(os.Environ(), "MISE_AUTO_INSTALL=0", "GOTOOLCHAIN=local")
	cmd.WaitDelay = time.Second
	// Java reports its version on stderr, including otherwise valid JDK 8.
	return cmd.CombinedOutput()
}

func environmentMiseInventory(ctx context.Context, bin string) (map[string][]runtimeInstallation, string) {
	inventory := map[string][]runtimeInstallation{}
	mise, err := exec.LookPath("mise")
	if err != nil {
		mise = filepath.Join(bin, "mise")
		if _, err := os.Stat(mise); os.IsNotExist(err) {
			return inventory, ""
		}
	}
	data, err := environmentCommand(ctx, mise, "ls", "--installed", "--json")
	if err != nil {
		return inventory, "mise inventory could not be read"
	}
	var report map[string][]struct {
		Version   string `json:"version"`
		Path      string `json:"install_path"`
		Installed bool   `json:"installed"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		return inventory, "mise inventory was not valid JSON"
	}
	for name, versions := range report {
		for _, version := range versions {
			if version.Installed {
				inventory[name] = append(inventory[name], runtimeInstallation{Version: version.Version, Path: version.Path})
			}
		}
	}
	return inventory, ""
}

func sameExecutable(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

func runtimeSource(path, managed string, installed []runtimeInstallation) string {
	if sameExecutable(path, managed) {
		return "manager"
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		real = path
	}
	for _, version := range installed {
		if version.Path != "" && strings.HasPrefix(real, filepath.Clean(version.Path)+string(os.PathSeparator)) {
			return "mise"
		}
	}
	if strings.Contains(path, "/mise/") || strings.Contains(real, "/mise/") {
		return "mise"
	}
	if strings.Contains(path, "/.cargo/") || strings.Contains(real, "/.rustup/") {
		return "rustup"
	}
	if strings.Contains(real, "/uv/python/") {
		return "uv"
	}
	if strings.HasPrefix(real, "/usr/bin/") || strings.HasPrefix(real, "/bin/") {
		return "ubuntu"
	}
	return "external"
}

func probeLanguage(ctx context.Context, bin, home, id, name string, commands []string, arg string, installed []runtimeInstallation, inventoryError string) languageStatus {
	result := languageStatus{ID: id, Name: name, State: "missing", Installations: installed}
	for _, command := range commands {
		path, err := exec.LookPath(command)
		if err != nil {
			path = ""
			candidates := []string{filepath.Join(bin, command)}
			if id == "rust" {
				candidates = append(candidates, filepath.Join(home, ".cargo", "bin", command))
			}
			if id == "dotnet" {
				candidates = append(candidates, filepath.Join(home, ".dotnet", command))
			}
			for _, candidate := range candidates {
				if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
					path = candidate
					break
				}
			}
		}
		if path == "" {
			continue
		}
		result.Path = path
		result.Source = runtimeSource(path, filepath.Join(bin, command), installed)
		data, err := environmentVersion(ctx, path, arg)
		if err == nil && strings.TrimSpace(string(data)) != "" {
			result.State = "installed"
			result.Version = strings.TrimSpace(string(data))
			return result
		}
		result.State = "error"
	}
	if result.State == "missing" && len(installed) > 0 {
		result.State = "not-selected"
		result.Source = "mise"
	} else if result.State == "missing" && inventoryError != "" {
		result.State = "unknown"
	}
	return result
}

func statusEnvironment(ctx context.Context, bin string) (any, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	status := environmentStatus{ManagedBin: bin, Versions: map[string]string{}, Languages: []languageStatus{}}
	inventory, inventoryError := environmentMiseInventory(ctx, bin)
	status.InventoryError = inventoryError
	var policy runtimePolicy
	if data, err := os.ReadFile(filepath.Join(filepath.Dir(bin), "runtime-policy.json")); err == nil && json.Unmarshal(data, &policy) == nil && policy.NodeMajor > 0 && policy.GoMajor > 0 && policy.MinimumReleaseAgeDays >= 0 {
		status.Policy = &policy
	}
	specs := []struct {
		id, name, arg string
		commands      []string
	}{
		{"python", "Python", "--version", []string{"python3", "python"}},
		{"node", "JavaScript / TypeScript (Node.js)", "--version", []string{"node"}},
		{"go", "Go", "version", []string{"go"}},
		{"rust", "Rust", "--version", []string{"rustc"}},
		{"java", "Java / Kotlin (JDK)", "-version", []string{"java"}},
		{"dotnet", "C# / .NET SDK", "--version", []string{"dotnet"}},
		{"ruby", "Ruby", "--version", []string{"ruby"}},
	}
	status.Languages = make([]languageStatus, len(specs))
	var pending sync.WaitGroup
	for i, spec := range specs {
		pending.Go(func() {
			status.Languages[i] = probeLanguage(ctx, bin, home, spec.id, spec.name, spec.commands, spec.arg, inventory[spec.id], inventoryError)
		})
	}
	for _, name := range []string{"uv", "mise", "duckdb"} {
		if data, err := environmentCommand(ctx, filepath.Join(bin, name), "--version"); err == nil {
			if value := strings.TrimSpace(string(data)); value != "" {
				status.Versions[name] = value
			}
		}
	}
	for _, command := range commonCommands {
		found := commandStatus{Name: command.name}
		for _, name := range append([]string{command.name}, command.alternatives...) {
			if path, err := exec.LookPath(name); err == nil {
				found.Path = path
				break
			}
		}
		status.Commands = append(status.Commands, found)
	}
	pending.Wait()
	if data, err := environmentCommand(ctx, "dpkg-query", "-W", "-f=${db:Status-Status}\t${binary:Package} ${Version}\n"); err == nil {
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
