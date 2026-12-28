package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/pelletier/go-toml/v2"
)

//go:embed CODEX-template.md
var defaultCodexTemplate []byte

//go:embed PI-template.md
var defaultPiTemplate []byte

//go:embed CLAUDE-template.md
var defaultClaudeTemplate []byte

//go:embed REPOS-template.md
var defaultReposTemplate []byte

//go:embed WELCOME-template.md
var defaultWelcomeTemplate []byte

//go:embed AGENTS-Lumiqot-README.md
var agentsReadme []byte

const agentsUpdateMarker = "{{/* LUMIQOT-AUTO-UPDATE:"

// User-written instruction files in ~/.config/lumiqot. They are inserted
// verbatim, never executed as templates, and a missing file reads as empty.
const (
	userInstructionsFile      = "USER.md"
	reposUserInstructionsFile = "REPOS-USER.md"
)

// reposRootMarker makes Codex treat the human clone root as the project
// root, so interactive Codex sessions read <root>/AGENTS.md while Worker jobs,
// which run outside it, do not.
const reposRootMarker = ".lumiqot-root"

// agentTarget is one agent entry point. Each has its own template so the
// instructions can differ by how the agent reaches this environment.
type agentTarget struct {
	name     string
	template string
	defaults []byte
	// output returns the rendered instructions path; nil means another
	// program renders the template (the Remote welcome). An empty path skips
	// the target.
	output func(home string) (string, error)
	// after runs once the output is current, with its path.
	after func(home, output string) error
	// adopt replaces an existing output that Lumiqot did not generate.
	// Only Codex predates the generated-file header.
	adopt bool
}

var agentTargets = []agentTarget{
	{name: "Codex", template: "CODEX-template.md", defaults: defaultCodexTemplate, adopt: true,
		output: func(home string) (string, error) { return filepath.Join(home, ".codex", "AGENTS.md"), nil }},
	{name: "Pi", template: "PI-template.md", defaults: defaultPiTemplate, output: piAgentsPath},
	{name: "Claude Code", template: "CLAUDE-template.md", defaults: defaultClaudeTemplate, output: claudeInstructionsPath},
	{name: "Repositories", template: "REPOS-template.md", defaults: defaultReposTemplate, output: reposAgentsPath, after: finishReposInstructions},
	{name: "Remote welcome", template: "WELCOME-template.md", defaults: defaultWelcomeTemplate},
}

func agentTemplatePath(home, name string) string {
	return filepath.Join(home, ".config", "lumiqot", name)
}

// piAgentsPath follows Pi's global agent directory, which
// PI_CODING_AGENT_DIR overrides.
func piAgentsPath(home string) (string, error) {
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "AGENTS.md"), nil
	}
	return filepath.Join(home, ".pi", "agent", "AGENTS.md"), nil
}

// claudeInstructionsPath follows Claude Code's user memory file, whose
// directory CLAUDE_CONFIG_DIR overrides.
func claudeInstructionsPath(home string) (string, error) {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "CLAUDE.md"), nil
	}
	return filepath.Join(home, ".claude", "CLAUDE.md"), nil
}

// humanReposRoot is the Worker's human clone root: human_path in worker.json,
// or ~/repos. It returns "" while the directory does not exist.
func humanReposRoot(home string) (string, error) {
	root := filepath.Join(home, "repos")
	config := filepath.Join(home, ".config", "lumiqot", "worker.json")
	data, err := os.ReadFile(config)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err == nil {
		var settings struct {
			HumanPath string `json:"human_path"`
		}
		if err := json.Unmarshal(data, &settings); err != nil {
			return "", fmt.Errorf("read human_path from %s: %w", config, err)
		}
		if settings.HumanPath != "" {
			if !filepath.IsAbs(settings.HumanPath) {
				return "", fmt.Errorf("human_path in %s must be absolute", config)
			}
			root = filepath.Clean(settings.HumanPath)
		}
	}
	info, err := os.Stat(root)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", root)
	}
	return root, nil
}

func reposAgentsPath(home string) (string, error) {
	root, err := humanReposRoot(home)
	if root == "" || err != nil {
		return "", err
	}
	return filepath.Join(root, "AGENTS.md"), nil
}

// finishReposInstructions lets every agent started under the human clone
// root read its AGENTS.md: Claude Code through an importing CLAUDE.md, Codex
// through the project root marker. Pi reads parent AGENTS.md files itself.
func finishReposInstructions(home, agents string) error {
	root := filepath.Dir(agents)
	header := generatedHeader("REPOS-template.md")
	claude := filepath.Join(root, "CLAUDE.md")
	content := []byte("@AGENTS.md\n")
	existing, err := os.ReadFile(claude)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && !bytes.Equal(existing, content) && !generatedOwned(home, claude, existing, header) {
		return fmt.Errorf("%s exists and was not generated by Lumiqot; move it away to enable generated instructions", claude)
	}
	if !bytes.Equal(existing, content) {
		if err := writeAgentsFile(claude, content, true); err != nil {
			return err
		}
	}
	if err := recordGenerated(home, claude, content); err != nil {
		return err
	}
	marker := []byte("Lumiqot: Codex treats this directory as the project root (project_root_markers).\n")
	if err := writeAgentsFile(filepath.Join(root, reposRootMarker), marker, false); err != nil {
		return err
	}
	return ensureCodexProjectRootMarker(home)
}

// ensureCodexProjectRootMarker adds project_root_markers to the Codex user
// config, keeping the rest of the file unchanged. A different existing value
// is the user's choice and is reported instead of replaced.
func ensureCodexProjectRootMarker(home string) error {
	path := filepath.Join(home, ".codex", "config.toml")
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var config map[string]any
	if err := toml.Unmarshal(data, &config); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if value, ok := config["project_root_markers"]; ok {
		if markers, ok := value.([]any); ok && len(markers) == 1 && markers[0] == reposRootMarker {
			return nil
		}
		return fmt.Errorf("%s sets project_root_markers; set it to [%q] so Codex reads the repositories AGENTS.md", path, reposRootMarker)
	}
	setting := "# Added by Lumiqot: read AGENTS.md from the human clone root.\nproject_root_markers = [\"" + reposRootMarker + "\"]\n"
	if len(data) != 0 {
		setting += "\n"
	}
	return writeAgentsFile(path, append([]byte(setting), data...), true)
}

// readUserInstructions reads a user-written instruction file. A missing file
// is empty; surrounding blank lines are dropped.
func readUserInstructions(home, name string) (string, error) {
	data, err := os.ReadFile(agentTemplatePath(home, name))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func generatedHeader(templateName string) string {
	return "<!-- Generated by Lumiqot from ~/.config/lumiqot/" + templateName + "; edit the template instead. -->\n"
}

// migrateLegacyAgentsTemplate renames AGENTS-template.md, which only ever
// rendered Codex instructions, to CODEX-template.md. A managed copy is
// removed so the bundled CODEX template replaces it.
func migrateLegacyAgentsTemplate(home string) error {
	legacy := agentTemplatePath(home, "AGENTS-template.md")
	data, err := os.ReadFile(legacy)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	firstLine, _, _ := bytes.Cut(data, []byte("\n"))
	if bytes.HasPrefix(firstLine, []byte(agentsUpdateMarker)) {
		return os.Remove(legacy)
	}
	codex := agentTemplatePath(home, "CODEX-template.md")
	if _, err := os.Lstat(codex); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(legacy, codex)
}

func syncManagedTemplate(path string, defaults []byte) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := writeAgentsFile(path, defaults, false); err != nil {
			return nil, err
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	if bytes.Equal(data, defaults) {
		return data, nil
	}

	firstLine, _, _ := bytes.Cut(data, []byte("\n"))
	if !bytes.HasPrefix(firstLine, []byte(agentsUpdateMarker)) {
		return data, nil
	}
	if err := writeAgentsFile(path, defaults, true); err != nil {
		return nil, err
	}
	return defaults, nil
}

func syncAgentTemplates(home string) error {
	if err := migrateLegacyAgentsTemplate(home); err != nil {
		return fmt.Errorf("migrate AGENTS template: %w", err)
	}
	var errs []error
	for _, target := range agentTargets {
		if _, err := syncManagedTemplate(agentTemplatePath(home, target.template), target.defaults); err != nil {
			errs = append(errs, fmt.Errorf("sync %s template: %w", target.name, err))
		}
	}
	return errors.Join(errs...)
}

func installAgentsFiles(home string) error {
	if err := syncAgentTemplates(home); err != nil {
		return err
	}
	path := filepath.Join(home, ".codex", "AGENTS-Lumiqot-README.md")
	if err := writeAgentsFile(path, agentsReadme, false); err != nil {
		return fmt.Errorf("install AGENTS notice: %w", err)
	}
	for _, name := range []string{userInstructionsFile, reposUserInstructionsFile} {
		if err := writeAgentsFile(agentTemplatePath(home, name), nil, false); err != nil {
			return fmt.Errorf("install %s: %w", name, err)
		}
	}
	return nil
}

// updateAgents renders every entry point's instructions. A failing target
// keeps its previous output and does not block the others.
func updateAgents(home string, status statusHistory) error {
	if err := syncAgentTemplates(home); err != nil {
		return err
	}
	// Decode the snapshot as JSON so templates see the same field names and
	// value types as consumers of status.json.
	raw, err := json.Marshal(status)
	if err != nil {
		return err
	}
	user, userErr := readUserInstructions(home, userInstructionsFile)
	reposUser, reposUserErr := readUserInstructions(home, reposUserInstructionsFile)
	errs := []error{userErr, reposUserErr}
	for _, target := range agentTargets {
		if target.output == nil {
			continue
		}
		var templateData map[string]any
		if err := json.Unmarshal(raw, &templateData); err != nil {
			return err
		}
		templateData["home"] = home
		if target.template == "REPOS-template.md" {
			heads := filepath.Clean(configuredHeadsPath(home, filepath.Join(home, ".config/lumiqot/worker.json")))
			if rest, ok := strings.CutPrefix(heads, filepath.Clean(home)+"/"); ok {
				heads = "~/" + rest
			}
			templateData["headsPath"] = heads
		}
		templateData["userInstructions"] = user
		templateData["reposUserInstructions"] = reposUser
		if err := renderAgentTarget(home, target, templateData); err != nil {
			errs = append(errs, fmt.Errorf("%s instructions: %w", target.name, err))
		}
	}
	return errors.Join(errs...)
}

func renderAgentTarget(home string, target agentTarget, data map[string]any) error {
	output, err := target.output(home)
	if output == "" || err != nil {
		return err
	}
	if err := writeAgentTarget(home, target, data, output); err != nil {
		return err
	}
	if target.after != nil {
		return target.after(home, output)
	}
	return nil
}

func writeAgentTarget(home string, target agentTarget, data map[string]any, output string) error {
	path := agentTemplatePath(home, target.template)
	source, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	parsed, err := template.New(target.template).Parse(string(source))
	if err != nil {
		return err
	}
	var rendered bytes.Buffer
	if err := parsed.Execute(&rendered, data); err != nil {
		return err
	}
	path = output
	existing, err := os.ReadFile(path)
	if err == nil && bytes.Equal(existing, rendered.Bytes()) {
		return recordGenerated(home, path, existing)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && !target.adopt && !generatedOwned(home, path, existing, generatedHeader(target.template)) {
		return fmt.Errorf("%s exists and was not generated by Lumiqot; move it away to enable generated instructions", path)
	}
	if err := writeAgentsFile(path, rendered.Bytes(), true); err != nil {
		return err
	}
	return recordGenerated(home, path, rendered.Bytes())
}

// Generated files carry no in-file marker. Ownership is the legacy header
// (older versions wrote it into the output) or a recorded content hash.
const generatedRegistryFile = ".generated-instructions.json"

func generatedHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readGeneratedRegistry(home string) map[string]string {
	registry := map[string]string{}
	if data, err := os.ReadFile(generatedRegistryPath(home)); err == nil {
		if json.Unmarshal(data, &registry) != nil || registry == nil {
			registry = map[string]string{}
		}
	}
	return registry
}

func generatedOwned(home, path string, existing []byte, legacyHeader string) bool {
	if bytes.HasPrefix(existing, []byte(legacyHeader)) {
		return true
	}
	return readGeneratedRegistry(home)[path] == generatedHash(existing)
}

func recordGenerated(home, path string, content []byte) error {
	registry := readGeneratedRegistry(home)
	hash := generatedHash(content)
	if registry[path] == hash {
		return nil
	}
	registry[path] = hash
	data, err := json.MarshalIndent(registry, "", "  ")
	if err != nil {
		return err
	}
	return writeAgentsFile(generatedRegistryPath(home), append(data, '\n'), true)
}

func writeAgentsFile(path string, data []byte, replace bool) error {
	if !replace {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".agents-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	if replace {
		return os.Rename(file.Name(), path)
	}
	if err := os.Link(file.Name(), path); !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

func generatedRegistryPath(home string) string {
	return filepath.Join(home, ".local", "state", "lumiqot", generatedRegistryFile)
}
