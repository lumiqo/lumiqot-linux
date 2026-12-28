package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"text/template"

	"github.com/pelletier/go-toml/v2"
)

func TestAgentsFilesAndStatusRendering(t *testing.T) {
	home := t.TempDir()
	if err := installAgentsFiles(home); err != nil {
		t.Fatal(err)
	}
	templatePath := agentTemplatePath(home, "CODEX-template.md")
	notice := filepath.Join(home, ".codex", "AGENTS-Lumiqot-README.md")
	generated := filepath.Join(home, ".codex", "AGENTS.md")
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if read(templatePath) != string(defaultCodexTemplate) || read(notice) != string(agentsReadme) {
		t.Fatal("package assets were not installed")
	}

	status := statusHistory{
		SchemaVersion: 1,
		statusSnapshot: statusSnapshot{Components: map[string]json.RawMessage{
			"auth":    json.RawMessage(`{"state":"available","value":{"gh":"signed_in"}}`),
			"gateway": json.RawMessage(`{"state":"available","value":{"config":{"listen":"[::]:8443"}}}`),
		}},
		ChangedComponents: []string{"gateway"},
	}
	if err := updateAgents(home, status); err != nil {
		t.Fatal(err)
	}
	if got := read(generated); !strings.Contains(got, "`gh` CLI is signed in") || strings.Contains(got, "python-analysis") {
		t.Fatalf("unexpected instructions: %q", got)
	}

	write(templatePath, "{{ .schemaVersion }} {{ index .changedComponents 0 }} {{ .components.gateway.value.config.listen }}")
	if err := updateAgents(home, status); err != nil {
		t.Fatal(err)
	}
	if got := read(generated); got != "1 gateway [::]:8443" {
		t.Fatalf("status JSON was not available to the template: %q", got)
	}

	write(notice, "Custom notice")
	write(templatePath, "Custom instructions")
	if err := installAgentsFiles(home); err != nil {
		t.Fatal(err)
	}
	if read(templatePath) != "Custom instructions" || read(notice) != "Custom notice" {
		t.Fatal("package activation overwrote an existing file")
	}
	custom := "Custom instructions"
	if err := updateAgents(home, status); err != nil || read(generated) != custom {
		t.Fatalf("custom template was not applied: %v", err)
	}
	write(templatePath, "{{")
	if err := updateAgents(home, status); err == nil || read(generated) != custom {
		t.Fatalf("invalid template did not preserve existing instructions: %v", err)
	}
}

func TestAgentsGitHubAccountInstructions(t *testing.T) {
	home := t.TempDir()
	for _, test := range []struct {
		accountType string
		label       string
	}{
		{"personal", "personal account"},
		{"work", "work account"},
		{"ai", "AI-dedicated account"},
	} {
		t.Run(test.accountType, func(t *testing.T) {
			status := statusHistory{SchemaVersion: 1, statusSnapshot: statusSnapshot{
				Components: map[string]json.RawMessage{
					"githubCli": json.RawMessage(`{"state":"available","value":{"login":"fixture-user","accountType":"` + test.accountType + `"}}`),
				},
			}}
			if err := updateAgents(home, status); err != nil {
				t.Fatal(err)
			}
			output, err := os.ReadFile(filepath.Join(home, ".codex", "AGENTS.md"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(output), "`fixture-user` ("+test.label+")") {
				t.Fatalf("unexpected account instructions: %q", output)
			}
		})
	}
}

func TestAgentsTemplateAutoUpdate(t *testing.T) {
	for _, test := range []struct {
		name string
		old  string
		want string
	}{
		{"managed", agentsUpdateMarker + " previous release */ -}}\nOld instructions\n", string(defaultCodexTemplate)},
		{"marker removed", "# Custom instructions\n", "# Custom instructions\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			path := agentTemplatePath(home, "CODEX-template.md")
			if err := writeAgentsFile(path, []byte(test.old), false); err != nil {
				t.Fatal(err)
			}
			if err := updateAgents(home, statusHistory{SchemaVersion: 1}); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != test.want {
				t.Fatalf("template = %q (%v), want %q", data, err, test.want)
			}
			output, err := os.ReadFile(filepath.Join(home, ".codex", "AGENTS.md"))
			if err != nil || strings.Contains(string(output), "LUMIQOT-AUTO-UPDATE") {
				t.Fatalf("generated instructions = %q (%v)", output, err)
			}
		})
	}
}

func TestAgentTargetsRenderSeparately(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := installAgentsFiles(home); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]byte{
		"CODEX-template.md": defaultCodexTemplate, "PI-template.md": defaultPiTemplate,
		"CLAUDE-template.md": defaultClaudeTemplate, "WELCOME-template.md": defaultWelcomeTemplate,
		"REPOS-template.md": defaultReposTemplate, userInstructionsFile: nil, reposUserInstructionsFile: nil,
	} {
		if data, err := os.ReadFile(agentTemplatePath(home, name)); err != nil || string(data) != string(want) {
			t.Fatalf("%s was not installed: %v", name, err)
		}
	}
	if err := updateAgents(home, statusHistory{SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	outputs := map[string]string{
		"CODEX-template.md":  filepath.Join(home, ".codex", "AGENTS.md"),
		"PI-template.md":     filepath.Join(home, ".pi", "agent", "AGENTS.md"),
		"CLAUDE-template.md": filepath.Join(home, ".claude", "CLAUDE.md"),
	}
	for _, path := range outputs {
		data, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(data), "<!--") || strings.Contains(string(data), "Generated by Lumiqot") || strings.Contains(string(data), "LUMIQOT-AUTO-UPDATE") {
			t.Fatalf("%s = %q (%v)", path, data, err)
		}
	}
	if data, _ := os.ReadFile(outputs["CLAUDE-template.md"]); !strings.Contains(string(data), "read its root `AGENTS.md`") {
		t.Fatalf("Claude Code instructions do not point to AGENTS.md: %s", data)
	}
	if entries, _ := os.ReadDir(filepath.Join(home, ".config", "lumiqot")); len(entries) != 7 {
		t.Fatalf("unexpected templates: %v", entries)
	}

	// A file the user wrote is left alone; the other targets still render.
	claude := outputs["CLAUDE-template.md"]
	if err := os.WriteFile(claude, []byte("# Mine\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agentTemplatePath(home, "PI-template.md"), []byte("pi {{ .home }}"), 0600); err != nil {
		t.Fatal(err)
	}
	err := updateAgents(home, statusHistory{SchemaVersion: 1})
	if err == nil || !strings.Contains(err.Error(), "not generated by Lumiqot") {
		t.Fatalf("existing CLAUDE.md was not reported: %v", err)
	}
	if data, _ := os.ReadFile(claude); string(data) != "# Mine\n" {
		t.Fatalf("existing CLAUDE.md was replaced: %s", data)
	}
	if data, _ := os.ReadFile(outputs["PI-template.md"]); string(data) != "pi "+home {
		t.Fatalf("Pi instructions were not rendered: %s", data)
	}
}

func TestLegacyAgentsTemplateMigration(t *testing.T) {
	for _, test := range []struct {
		name, legacy, want string
	}{
		{"managed", agentsUpdateMarker + " old */ -}}\nOld\n", string(defaultCodexTemplate)},
		{"customized", "# Custom\n", "# Custom\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			legacy := agentTemplatePath(home, "AGENTS-template.md")
			if err := writeAgentsFile(legacy, []byte(test.legacy), false); err != nil {
				t.Fatal(err)
			}
			if err := installAgentsFiles(home); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(legacy); !os.IsNotExist(err) {
				t.Fatalf("legacy template remains: %v", err)
			}
			if data, err := os.ReadFile(agentTemplatePath(home, "CODEX-template.md")); err != nil || string(data) != test.want {
				t.Fatalf("CODEX template = %q (%v)", data, err)
			}
		})
	}
}

func TestAgentsWorkerProfiles(t *testing.T) {
	render := func(t *testing.T, profiles string) string {
		t.Helper()
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, "repos"), 0700); err != nil {
			t.Fatal(err)
		}
		status := statusHistory{SchemaVersion: 1, statusSnapshot: statusSnapshot{Components: map[string]json.RawMessage{
			"workerSettings": json.RawMessage(`{"state":"available","value":{"profiles":` + profiles + `}}`),
			"workerQuota": json.RawMessage(`{"state":"available","value":{"openai":{"observedAt":"2026-12-10 07:15 UTC",
				"windows":[{"label":"5-hour","remainingPercent":70},{"label":"7-day","remainingPercent":45}]},"openai-codex":{"observedAt":"x","windows":[]}}}`),
		}}}
		if err := updateAgents(home, status); err != nil {
			t.Fatal(err)
		}
		// Only interactive sessions under the human clone root may delegate
		// issues, so the global instructions that Worker jobs read omit it.
		for _, global := range []string{filepath.Join(home, ".codex", "AGENTS.md"), filepath.Join(home, ".claude", "CLAUDE.md"), filepath.Join(home, ".pi", "agent", "AGENTS.md")} {
			data, err := os.ReadFile(global)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "Issue Worker") {
				t.Errorf("%s has a Worker section:\n%s", global, data)
			}
			if !strings.Contains(string(data), "`gt` for the private internal Gitea server") {
				t.Errorf("%s lacks the gt guidance:\n%s", global, data)
			}
		}
		data, err := os.ReadFile(filepath.Join(home, "repos", "AGENTS.md"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	mixed := render(t, `{"codex":{"harness":"codex","provider":"openai","quotaProvider":"openai","description":"General work."},
		"spark":{"harness":"pi","provider":"openai-codex","quotaProvider":"openai-codex","description":"Quick fixes."},
		"local":{"harness":"pi","provider":"ollama","model":"qwen"},"zz":{"harness":"pi","provider":"x"}}`)
	for _, want := range []string{
		"## Issue Worker",
		"  - `codex` (codex, openai): General work. Remaining usage as of 2026-12-10 07:15 UTC: 5-hour ~70%, 7-day ~45%.\n",
		"  - `spark` (pi, openai-codex): Quick fixes.\n",
		"- Other Profile labels: `local`, `zz`.\n",
	} {
		if !strings.Contains(mixed, want) {
			t.Errorf("missing %q in:\n%s", want, mixed)
		}
	}
	plain := render(t, `{"local":{"harness":"pi","provider":"ollama"}}`)
	if !strings.Contains(plain, "- Profile labels: `local`.") || strings.Contains(plain, "To delegate") {
		t.Errorf("unexpected undescribed output:\n%s", plain)
	}
	if none := render(t, `{}`); strings.Contains(none, "Issue Worker") {
		t.Errorf("empty Profiles rendered a Worker section:\n%s", none)
	}
}

// renderWelcome mirrors Lumiqo Remote, which renders the welcome template
// with these functions on each connect.
func renderWelcome(t *testing.T, data map[string]any) string {
	t.Helper()
	parsed, err := template.New("WELCOME-template.md").Funcs(template.FuncMap{
		"skillText": func(s string) string { return s },
		"skillPath": func(s string) string { return "`" + s + "`" },
	}).Parse(string(defaultWelcomeTemplate))
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	if err := parsed.Execute(&output, data); err != nil {
		t.Fatal(err)
	}
	return output.String()
}

func TestWelcomeTemplate(t *testing.T) {
	for _, tc := range []struct {
		name, components string
		gh, gt, worker   bool
	}{
		{"GitHub only", `{"auth":{"state":"available","value":{"gh":"signed_in","gt":"missing"}}}`, true, false, false},
		{"Gitea only", `{"auth":{"state":"available","value":{"gh":"signed_out","gt":"signed_in"}}}`, false, true, false},
		{"unavailable component", `{"auth":{"state":"error","value":{"gh":"signed_in","gt":"signed_in"}}}`, false, false, false},
		{"no components", `null`, false, false, false},
		{"Worker", `{"workerSettings":{"state":"available","value":{"profiles":{"claude":{"harness":"pi","provider":"anthropic","description":"Writing.","quotaProvider":"anthropic"}}}},
            "workerQuota":{"state":"available","value":{"anthropic":{"observedAt":"now","windows":[{"label":"5-hour","remainingPercent":60},{"label":"7-day","remainingPercent":70}]}}}}`, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data map[string]any
			if err := json.Unmarshal([]byte(`{"schemaVersion":1,"components":`+tc.components+`,
				"environment":{"home":"/home/fixture"},"skills":[{"Name":"notes","Description":"Notes","Path":"/s/SKILL.md"}]}`), &data); err != nil {
				t.Fatal(err)
			}
			welcome := renderWelcome(t, data)
			for _, check := range []struct {
				text string
				want bool
			}{
				{"LUMIQOT-AUTO-UPDATE", false},
				{"Default working directory: `/home/fixture`", true},
				{"Use `gh` for GitHub", true},
				{"The `gh` CLI is signed in.", tc.gh},
				{"The `gt` CLI is signed in.", tc.gt},
				{"## Issue Worker", tc.worker},
				{"  - `claude` (pi, anthropic): Writing. Remaining usage as of now: 5-hour ~60%, 7-day ~70%.", tc.worker},
				{"labeled `codex`", false},
				{"- **notes** — Notes (`/s/SKILL.md`)", true},
				{"## Environment\n\n- Default working directory", true},
				{"\n## Discover available tasks\n", true},
				{"### ", false},
			} {
				if strings.Contains(welcome, check.text) != check.want {
					t.Errorf("presence of %q should be %t in:\n%s", check.text, check.want, welcome)
				}
			}
		})
	}
}

func TestUserInstructions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := installAgentsFiles(home); err != nil {
		t.Fatal(err)
	}
	outputs := []string{
		filepath.Join(home, ".codex", "AGENTS.md"),
		filepath.Join(home, ".pi", "agent", "AGENTS.md"),
		filepath.Join(home, ".claude", "CLAUDE.md"),
	}
	render := func() []string {
		t.Helper()
		if err := updateAgents(home, statusHistory{SchemaVersion: 1}); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, path := range outputs {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, string(data))
		}
		return got
	}
	empty := render()
	user := agentTemplatePath(home, userInstructionsFile)
	if err := os.WriteFile(user, []byte("\n- Merge to main {{ not a template }}.\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for i, got := range render() {
		if want := strings.TrimSuffix(empty[i], "\n") + "\n\n- Merge to main {{ not a template }}.\n"; got != want {
			t.Fatalf("%s = %q, want %q", outputs[i], got, want)
		}
	}
	if err := os.Remove(user); err != nil {
		t.Fatal(err)
	}
	for i, got := range render() {
		if got != empty[i] {
			t.Fatalf("%s without USER.md = %q", outputs[i], got)
		}
	}
	// Without a human clone root nothing is written for repositories.
	for _, path := range []string{filepath.Join(home, "repos"), filepath.Join(home, ".codex", "config.toml")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("%s was created: %v", path, err)
		}
	}
}

func TestReposInstructions(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	home := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	repos := filepath.Join(home, "repos")
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if err := os.MkdirAll(repos, 0700); err != nil {
		t.Fatal(err)
	}
	if err := installAgentsFiles(home); err != nil {
		t.Fatal(err)
	}
	if err := updateAgents(home, statusHistory{SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	base := read(filepath.Join(repos, "AGENTS.md"))
	if !strings.Contains(base, "~/.local/heads/<owner>/<repo>") || !strings.HasPrefix(base, "## Tools\n") || !strings.Contains(base, "`taskdex --root ~/repos`") ||
		strings.Contains(base, "`gt`") ||
		strings.Contains(base, "Issue Worker") || !strings.HasSuffix(base, "shows a run's output.\n") {
		t.Fatalf("AGENTS.md without REPOS-USER.md = %q", base)
	}

	codexConfig := filepath.Join(home, ".codex", "config.toml")
	original := "model = \"gpt\"\n\n[profiles.fast]\nmodel = \"mini\"\n"
	write(codexConfig, original)
	write(agentTemplatePath(home, reposUserInstructionsFile), "- Push to main without a PR.\n")
	for range 2 {
		if err := updateAgents(home, statusHistory{SchemaVersion: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(filepath.Join(repos, "AGENTS.md")); got != base+"\n- Push to main without a PR.\n" {
		t.Fatalf("AGENTS.md = %q", got)
	}
	if got := read(filepath.Join(repos, "CLAUDE.md")); got != "@AGENTS.md\n" {
		t.Fatalf("CLAUDE.md = %q", got)
	}
	if _, err := os.Stat(filepath.Join(repos, reposRootMarker)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(filepath.Join(home, ".codex", "AGENTS.md")), "Push to main") {
		t.Fatal("repository instructions leaked into the global Codex instructions")
	}
	updated := read(codexConfig)
	var config struct {
		ProjectRootMarkers []string `toml:"project_root_markers"`
		Model              string
		Profiles           map[string]struct{ Model string }
	}
	if err := toml.Unmarshal([]byte(updated), &config); err != nil || !strings.HasSuffix(updated, "\n"+original) ||
		len(config.ProjectRootMarkers) != 1 || config.ProjectRootMarkers[0] != reposRootMarker ||
		config.Model != "gpt" || config.Profiles["fast"].Model != "mini" {
		t.Fatalf("config.toml = %q (%v)", updated, err)
	}

	// A user-chosen marker list and a hand-written CLAUDE.md are kept.
	write(codexConfig, "project_root_markers = [\".git\"]\n")
	write(filepath.Join(repos, "CLAUDE.md"), "# Mine\n")
	err := updateAgents(home, statusHistory{SchemaVersion: 1})
	if err == nil || !strings.Contains(err.Error(), "not generated by Lumiqot") {
		t.Fatalf("hand-written CLAUDE.md was not reported: %v", err)
	}
	if read(filepath.Join(repos, "CLAUDE.md")) != "# Mine\n" {
		t.Fatal("hand-written CLAUDE.md was replaced")
	}
	if err := os.Remove(filepath.Join(repos, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	err = updateAgents(home, statusHistory{SchemaVersion: 1})
	if err == nil || !strings.Contains(err.Error(), "project_root_markers") || read(codexConfig) != "project_root_markers = [\".git\"]\n" {
		t.Fatalf("existing project_root_markers was not reported: %v", err)
	}

	// human_path in worker.json moves the target.
	other := filepath.Join(home, "work")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(home, ".config", "lumiqot", "worker.json"), `{"human_path":"`+other+`"}`)
	write(codexConfig, "")
	if err := updateAgents(home, statusHistory{SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if got := read(filepath.Join(other, "AGENTS.md")); got != base+"\n- Push to main without a PR.\n" {
		t.Fatalf("human_path AGENTS.md = %q", got)
	}
	if got := read(codexConfig); !strings.HasSuffix(got, "project_root_markers = [\".lumiqot-root\"]\n") {
		t.Fatalf("empty config.toml = %q", got)
	}
}

func TestGeneratedHeaderIsRemovedButOwnershipKept(t *testing.T) {
	home := t.TempDir()
	if err := installAgentsFiles(home); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(home, ".codex", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(out), 0700); err != nil {
		t.Fatal(err)
	}
	// A file written by an older version with the header is migrated.
	if err := os.WriteFile(out, []byte(generatedHeader("CODEX-template.md")+"old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := updateAgents(home, statusHistory{SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	if strings.Contains(string(data), "<!--") || !strings.Contains(string(data), "# Lumiqot") {
		t.Fatalf("header remained or body lost: %q", data)
	}
	// The template itself keeps its marker.
	tpl, _ := os.ReadFile(agentTemplatePath(home, "CODEX-template.md"))
	if !strings.Contains(string(tpl), "LUMIQOT-AUTO-UPDATE") {
		t.Fatal("template marker was removed")
	}
	// Pi output is recognised as generated on later renders, but edits are kept.
	pi := filepath.Join(home, ".pi", "agent", "AGENTS.md")
	if err := updateAgents(home, statusHistory{SchemaVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pi, []byte("hand edited"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agentTemplatePath(home, "PI-template.md"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := updateAgents(home, statusHistory{SchemaVersion: 1}); err == nil {
		t.Fatal("hand-edited output was overwritten")
	}
}

func TestTemplatesWSLWording(t *testing.T) {
	templates := map[string][]byte{"CLAUDE": defaultClaudeTemplate, "CODEX": defaultCodexTemplate, "PI": defaultPiTemplate, "WELCOME": defaultWelcomeTemplate, "ENVIRONMENT": defaultEnvironmentTemplate}
	for name, source := range templates {
		for _, nonWSL := range []bool{false, true} {
			parsed, err := template.New(name).Funcs(template.FuncMap{
				"skillText": func(s string) string { return s },
				"skillPath": func(s string) string { return s },
			}).Option("missingkey=error").Parse(string(source))
			if err != nil {
				t.Fatal(err)
			}
			data := map[string]any{"nonWsl": nonWSL, "home": "/home/x", "components": map[string]any{}, "environment": map[string]any{}}
			var out strings.Builder
			if err := parsed.Execute(&out, data); err != nil {
				t.Logf("%s nonWSL=%v: %v", name, nonWSL, err)
				continue
			}
			text := out.String()
			if name != "ENVIRONMENT" {
				want := "Ubuntu environment running under WSL2."
				if nonWSL {
					want = "Ubuntu environment."
				}
				if !strings.Contains(text, want) {
					t.Errorf("%s nonWSL=%v missing %q", name, nonWSL, want)
				}
			}
			if nonWSL && strings.Contains(text, "WSL") {
				t.Errorf("%s non-WSL output mentions WSL", name)
			}
			if !nonWSL && name == "ENVIRONMENT" && !strings.Contains(text, "host/WSL next starts") {
				t.Errorf("ENVIRONMENT WSL output changed")
			}
		}
	}
}
