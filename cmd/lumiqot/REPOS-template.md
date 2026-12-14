{{/* LUMIQOT-AUTO-UPDATE: This template is updated automatically. Remove this line before editing to keep your changes. */ -}}
## Tools

- Use `gh` for GitHub and `gt` for the private internal Gitea server. `gt` is a `gh`-like Gitea CLI, not the Graphite CLI.
{{- with .components }}{{ if and .auth (eq .auth.state "available") .auth.value (eq .auth.value.gt "signed_in") }}
- The `gt` CLI is signed in.
{{- end }}{{ end }}
- Before searching repositories or writing custom scripts for deployment, builds, tests, or maintenance, run `taskdex --root ~/repos`. It lists available tasks with their descriptions, working directories, and exact commands. Prefer an existing task when one applies.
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
{{- with .reposUserInstructions }}

{{ . }}
{{- end }}
