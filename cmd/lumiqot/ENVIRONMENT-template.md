{{/* LUMIQOT-AUTO-UPDATE: This template is updated automatically. Remove this line before editing to keep your changes. */ -}}
{{- $environment := false -}}
{{- with .components }}{{ with index . "environment" }}{{ if eq .state "available" }}{{ $environment = .value }}{{ end }}{{ end }}{{ end -}}
# Lumiqot environment

## Common policy

- Follow the user's instructions and the project's existing runtime versions,
  package manager, lockfiles, and development commands. Recommendations below
  are defaults when no such instructions exist.
- Restore existing dependencies for normal development; update versions only
  as required by the task. Record intentional changes in project configuration.
- Keep project runtimes and dependencies separate from Manager's shared tools.
  For mise-managed projects, use `mise exec -- COMMAND` in noninteractive jobs.
- Install a project's Python libraries in that project.
  Install standalone Python CLI tools with `uv tool install TOOL`.

## Language runtimes
{{- if $environment }}
{{- if $environment.inventoryError }}

Mise inventory check: {{ $environment.inventoryError }}. A missing executable
alone does not establish that a runtime is uninstalled.
{{- end }}
{{- $missing := "" }}
{{- range $environment.languages }}
{{- if eq .state "missing" }}
{{- $install := printf "mise use %s@VERSION" .id }}
{{- if eq .id "python" }}{{ $install = "uv python install VERSION" }}
{{- else if eq .id "rust" }}{{ $install = "rustup toolchain install VERSION" }}{{ end }}
{{- $missing = printf "%s\n- %s: `%s`" $missing .name $install }}
{{- else }}

### {{ .name }}
{{- if eq .state "installed" }}

- Current version: `{{ .version }}`.
- Executable: `{{ .path }}`; installation source: {{ .source }}.
{{- if eq .source "manager" }}
- Manager controls this shared installation and updates it automatically
  (see the release policy below). To update it now, run
  `sudo lumiqo-manager reconcile --apply --environment-only`; this also
  updates or repairs other managed environment components.
- To use a different version for one project, select it with mise and save that
  selection in the project; leave the shared installation in place.
{{- else if eq .source "ubuntu" }}
- Ubuntu controls this installation through apt. Use the project-specific
  method below when a different version is needed.
{{- else if eq .source "external" }}
- The installer could not be identified. Check its management configuration
  before updating it; do not replace it merely to match these defaults.
{{- end }}
{{- else if eq .state "not-selected" }}

- Installed through mise, but no executable is currently selected on PATH.
  Select an installed version in the project before installing another copy.
{{- else if eq .state "error" }}

- Found `{{ .path }}`, but its version check failed. Diagnose the existing
  installation or selection before reinstalling it.
{{- else if eq .state "unknown" }}

- No executable was found, and the installed-version inventory failed.
  Check the existing installation before treating this language as absent.
{{- end }}
{{- with .installations }}
- Mise installations (not all are necessarily selected):
{{- range . }}
  - `{{ .version }}` at `{{ .path }}`.
{{- end }}
{{- end }}
{{- if eq .id "python" }}
- Project Python: install with `uv python install VERSION`, select with
  `uv python pin VERSION`, and use uv for project environments unless the
  project specifies another workflow. To upgrade, install and pin the new
  compatible version and sync the project. Leave system Python to Ubuntu.
{{- else if eq .id "rust" }}
{{- if eq .source "mise" }}
- This installation is managed by mise. Select or update its version with
  `mise use rust@VERSION` and keep the project's toolchain settings consistent.
{{- else }}
- Default installer: rustup. Install a toolchain with
  `rustup toolchain install VERSION` and select it in `rust-toolchain.toml`.
  Update a floating stable toolchain with `rustup update stable`; for a pinned
  project, install and record the desired new toolchain instead.
{{- end }}
{{- else }}
- Project installation or update: `mise use {{ .id }}@VERSION`.
  Choose a compatible supported release and record the version in the project.
{{- if eq .id "node" }}
- For JavaScript/TypeScript libraries, follow the project's `packageManager`,
  lockfile, and CI instructions. Keep its existing npm, pnpm, Yarn, or Bun
  workflow; this environment does not impose a project package manager.
{{- else if eq .id "java" }}
- Use the project's Maven/Gradle Wrapper and existing Kotlin toolchain settings.
{{- else if eq .id "dotnet" }}
- Keep the installed SDK and the project's `global.json` consistent.
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- if $missing }}

### Not detected

Unless the user or project specifies another method, install these with the
command shown and record the selected version in the project. Install rustup
from `https://rustup.rs` first if it is missing.
{{ $missing }}
{{- end }}
{{- else }}

Runtime detection is unavailable. Check installed versions before installing
or updating runtimes.
{{- end }}

## Automatic environment updates

- The bundled Updater timer checks daily, with up to 30 minutes of randomized
  delay. Missed runs are caught up after the host{{ if not .nonWsl }}/WSL{{ end }} next starts. Local timer
  overrides can change this schedule.
- When the timer is active, Updater updates Manager if needed, then runs
  `reconcile --apply`. Worker does not need to be enabled.
{{- if and $environment $environment.policy }}
- Manager-managed Node.js and Go follow this release policy: the latest stable
  release of Node.js {{ $environment.policy.nodeMajor }}.x and Go {{ $environment.policy.goMajor }}.x published at least {{ $environment.policy.minimumReleaseAgeDays }} days ago.
  The policy does not change a user-selected runtime shown above.
{{- else }}
- The installed Manager's runtime policy could not be read. Inspect its
  environment recipe before assuming a major-version pin or release-age rule.
{{- end }}
- uv, mise, and DuckDB follow versions pinned in Manager's recipe; they are not
  independently upgraded to their latest releases on each check.
- Project-selected runtimes, project dependencies, and the shared Python
  workspace are not automatically upgraded by this process.
{{- with .components }}
{{- with index . "updater" }}
{{- if eq .state "available" }}
- Updater timer now: active state `{{ index .value "timerActive" }}`; unit-file state `{{ index .value "timerEnabled" }}`.
{{- else }}
- The current Updater timer state could not be checked.
{{- end }}
{{- else }}
- The current Updater timer state could not be checked.
{{- end }}
{{- end }}

## Shared tools
{{- if and $environment $environment.versions }}
{{ range $name, $version := $environment.versions }}
- {{ $name }}: {{ $version }}
{{- end }}
{{- else }}

Shared tool version information is unavailable.
{{- end }}

## Common commands
{{- $commands := false }}{{ if $environment }}{{ $commands = index $environment "commands" }}{{ end }}
{{- if $commands }}
{{- $found := "" }}{{ $absent := "" }}
{{- range $commands }}
{{- if .path }}{{ $found = printf "%s%s`%s`" $found (or (and $found ", ") "") .name }}
{{- else }}{{ $absent = printf "%s%s`%s`" $absent (or (and $absent ", ") "") .name }}
{{- end }}
{{- end }}
{{- if $found }}

- On PATH: {{ $found }}.
{{- end }}
{{- if $absent }}
{{- if not $found }}
{{ end }}
- Not found: {{ $absent }}.
{{- end }}
{{- else }}
{{ end }}
- Check other commands with `command -v CMD` and Ubuntu packages with
  `dpkg -s PACKAGE` before assuming they are missing.
- Install system packages with `sudo apt-get install -y PACKAGE` only when no
  project-local or user-level method (uv, mise, npm) fits.
