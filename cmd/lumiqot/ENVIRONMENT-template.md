{{/* LUMIQOT-AUTO-UPDATE: This template is updated automatically. Remove this line before editing to keep your changes. */ -}}
{{- $environment := false }}
{{- with .components }}{{ with index . "environment" }}{{ if eq .state "available" }}{{ $environment = .value }}{{ end }}{{ end }}{{ end }}

# Lumiqot environment

## Common policy

- Follow the user's instructions and the project's existing runtime versions,
  package manager, lockfiles, and development commands. Recommendations below
  are defaults when no such instructions exist.
- Restore existing dependencies for normal development; update versions only
  as required by the task. Record intentional changes in project configuration.
- Keep project runtimes and dependencies separate from Manager's shared tools.
  For mise-managed projects, use `mise exec -- COMMAND` in noninteractive jobs.
- Install a project's Python libraries in that project. For Python libraries
  requested without a project context, use the shared `python-analysis` project.
  Install standalone Python CLI tools with `uv tool install TOOL`.

## Language runtimes
{{- if $environment }}
{{- if $environment.inventoryError }}

Mise inventory check: {{ $environment.inventoryError }}. A missing executable
alone does not establish that a runtime is uninstalled.
{{- end }}
{{- range $environment.languages }}

### {{ .name }}
{{- if eq .state "installed" }}

- Current version: `{{ .version }}`.
- Executable: `{{ .path }}`; installation source: {{ .source }}.
{{- if eq .source "manager" }}
- Manager controls this shared installation. Update it with
  `sudo lumiqo-manager reconcile --apply --environment-only` (this also updates
  or repairs other managed environment components).
{{- if and $environment.policy (eq .id "node") }}
- Automatic selection: latest stable Node.js {{ $environment.policy.nodeMajor }}.x
  published at least {{ $environment.policy.minimumReleaseAgeDays }} days ago.
{{- else if and $environment.policy (eq .id "go") }}
- Automatic selection: latest stable Go {{ $environment.policy.goMajor }}.x
  published at least {{ $environment.policy.minimumReleaseAgeDays }} days ago.
{{- end }}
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
{{- else }}

- Not detected. Unless the user or project specifies another method, use the
  recommended installation method below.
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
- If rustup itself is missing, install it from `https://rustup.rs` first.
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
{{- else }}

Runtime detection is unavailable. Check installed versions before installing
or updating runtimes.
{{- end }}

## Shared Python workspace

- `python-analysis` runs Python from the user-owned uv project at
  `{{ .home }}/.local/share/lumiqot/python-analysis`.
- For a request to install a Python library without a project context, use:

  ```sh
  uv add --project ~/.local/share/lumiqot/python-analysis PACKAGE
  ```

- Update a library with `uv lock --project ~/.local/share/lumiqot/python-analysis
  --upgrade-package PACKAGE`, then `uv sync --project
  ~/.local/share/lumiqot/python-analysis --locked`.
- To change this workspace's Python, update its `requires-python` constraint
  if needed, run `uv python pin --project ~/.local/share/lumiqot/python-analysis
  VERSION`, and sync the project. Manager does not change that selection.
- `pyproject.toml`, `uv.lock`, `.python-version`, and `.venv` belong to the user.
  Manager seeds the project only on first setup. Updates do not overwrite its
  configuration, re-sync an existing venv, or automatically upgrade this
  project's Python or libraries. If the venv is missing, Manager restores it
  using the user's lockfile and Python pin.
- Use this workspace for standalone analysis and ad hoc scripts. Project builds
  and tests should use their project's own declared dependencies.

## Automatic environment updates

- The bundled Updater timer checks daily, with up to 30 minutes of randomized
  delay. Missed runs are caught up after the host/WSL next starts. Local timer
  overrides can change this schedule.
- When the timer is active, Updater updates Manager if needed, then runs
  `reconcile --apply`. Worker does not need to be enabled.
- Manager-managed Node.js and Go follow the release policy reported above.
  uv, mise, and DuckDB follow versions pinned in Manager's recipe; they are not
  independently upgraded to their latest releases on each check.
{{- if and $environment $environment.policy }}
- Shared runtime policy: Node.js {{ $environment.policy.nodeMajor }}.x and
  Go {{ $environment.policy.goMajor }}.x; stable releases must be at least
  {{ $environment.policy.minimumReleaseAgeDays }} days old. This policy does
  not change a user-selected runtime shown above.
{{- else }}
- The installed Manager's runtime policy could not be read. Inspect its
  environment recipe before assuming a major-version pin or release-age rule.
{{- end }}
- Project-selected runtimes, project dependencies, and the shared Python
  workspace are not automatically upgraded by this process.
{{- with .components }}
{{- with index . "updater" }}
{{- if eq .state "available" }}
- Updater timer now: active state `{{ index .value "timerActive" }}`;
  unit-file state `{{ index .value "timerEnabled" }}`.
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

## Installed apt packages
{{- if and $environment $environment.aptPackages }}

```text
{{ $environment.aptPackages }}```
{{- else }}

Package information is unavailable.
{{- end }}
