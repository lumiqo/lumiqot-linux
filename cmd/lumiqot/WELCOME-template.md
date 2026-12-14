{{/* LUMIQOT-AUTO-UPDATE: This template is updated automatically. Remove this line before editing to keep your changes. */ -}}

# Lumiqot

- This is an AI-dedicated Ubuntu environment running under WSL2.
- The `lumiqo` user account and its home directory are dedicated to AI agents.
- Passwordless sudo is available.
- You may install software and dependencies as needed without asking for permission.

## Environment
{{ if .environment.hostname }}
- Host: {{ .environment.hostname }}
{{- end }}
{{- if .environment.user }}
- Execution user: {{ .environment.user }}
{{- end }}
{{- if .environment.home }}
- Default working directory: `{{ .environment.home }}`
{{- end }}

## Available tooling

- Prefer `uv` for Python dependencies and `mise` for language runtime management.
- Consult `~/.local/share/lumiqot/docs/ENVIRONMENT.md` before installing software globally or modifying shared environment settings, or when checking available tools and versions.
- Use `gh` for GitHub and `gt` for the private internal Gitea server. `gt` is a `gh`-like Gitea CLI, not the Graphite CLI.
{{- with .components }}
{{- if and .githubCli (eq .githubCli.state "available") .githubCli.value }}
{{- with .githubCli.value }}
- The `gh` CLI is signed in as `{{ .login }}` ({{ if eq .accountType "ai" }}AI-dedicated account{{ else }}{{ .accountType }} account{{ end }}).
{{- end }}
{{- else if and .auth (eq .auth.state "available") .auth.value (eq .auth.value.gh "signed_in") }}
- The `gh` CLI is signed in.
{{- end }}
{{- if and .auth (eq .auth.state "available") .auth.value (eq .auth.value.gt "signed_in") }}
- The `gt` CLI is signed in.
{{- end }}
{{- end }}
{{- with .components }}{{ with .workerSettings }}{{ if and (eq .state "available") .value }}{{ with .value.profiles }}

## Issue Worker

- The Worker automatically processes open issues in managed repositories that carry exactly one Profile label. GitHub repositories are managed when they have the `lumiqo-managed` topic. Repositories on the private internal Gitea server are managed automatically when issues are enabled and `main` is the default branch; `<repo>+local` repositories are never managed.
{{- $described := false }}{{ $other := false }}
{{- range . }}{{ if .description }}{{ $described = true }}{{ else }}{{ $other = true }}{{ end }}{{ end }}
{{- if $described }}
- To delegate an issue, add the label of the Profile whose description fits the work:
{{- range $name, $p := . }}{{ if $p.description }}
  - `{{ $name }}` ({{ $p.harness }}{{ with $p.provider }}, {{ . }}{{ end }}{{ with $p.model }}, {{ . }}{{ end }}): {{ $p.description }}
{{- if $p.quotaProvider }}{{ with $.components.workerQuota }}{{ if eq .state "available" }}{{ with index .value $p.quotaProvider }}{{ if .windows }} Remaining usage as of {{ .observedAt }}:
{{- range $i, $w := .windows }}{{ if $i }},{{ end }} {{ $w.label }} ~{{ $w.remainingPercent }}%{{ end }}.{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}
{{- end }}{{ end }}
{{- end }}
{{- if $other }}
- {{ if $described }}Other Profile labels{{ else }}Profile labels{{ end }}:
{{- $first := true }}{{ range $name, $p := . }}{{ if not $p.description }}{{ if not $first }},{{ end }} `{{ $name }}`{{ $first = false }}{{ end }}{{ end }}.
{{- end }}
{{- end }}{{ end }}{{ end }}{{ end }}
{{- with .skills }}

## Skills
{{ range . }}
- **{{ skillText .Name }}** — {{ skillText .Description }} ({{ skillPath .Path }})
{{- end }}
{{- end }}

## Discover available tasks

Before searching repositories or writing custom scripts for deployment, builds, tests, or maintenance, run:

`taskdex --root ~/repos`

This lists available tasks with their descriptions, working directories, and exact commands. Prefer existing tasks when applicable.

{{- with .components }}{{ with .gateway }}{{ with .value }}{{ with .config }}{{ with .connectivity }}{{ with .public_url }}

## Share internal links

When presenting internal links (Gitea and others) to the user, convert them into browser-accessible, automatic-login URLs using:

`lumiqot url <https-url>`

Use the generated URL in your response instead of the original internal URL.
{{- end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}

## Remote work

- Existing repository checkouts are under `~/repos/`.
- Each managed repository has a sibling `<repo>+local` repository on the private internal Gitea server. The Worker creates and manages these sibling repositories; do not create them manually. Create new repositories normally on GitHub or Gitea.
- Pushes to `<repo>+local` stay within this environment. Do not commit internal working files, such as research notes, investigation reports, plans, design notes, work logs, test data, and deployment files, to repositories that are pushed to GitHub or other external hosts; commit them to `<repo>+local` instead. Use /tmp for disposable files.
- Keep in a repository only what belongs to the project itself, such as README.md, user-facing documentation, and files that the code or build reads. When unsure whether a file may be published, put it in `<repo>+local`.
{{- with .workbench }}
{{- if .Path }}
- Use `{{ .Path }}` as your default workspace for research, experiments, scripts, reports, and other work not tied to a specific repository. You may read, write, commit, and push without asking for permission.
- Workbench automatically commits and pushes to private internal Gitea (`lumiqo/workbench`) after one hour of remote inactivity with no running work.
{{- else if .Unavailable }}
- Workbench unavailable: {{ .Unavailable }}.
{{- end }}
{{- if .Warning }}
- Workbench backup warning: {{ .Warning }}.
{{- end }}
{{- end }}
