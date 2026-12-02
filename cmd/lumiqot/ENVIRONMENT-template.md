{{/* LUMIQOT-AUTO-UPDATE: This template is updated automatically. Remove this line before editing to keep your changes. */ -}}
{{- $environment := false }}
{{- with .components }}
{{- with index . "environment" }}
{{- if eq .state "available" }}
{{- $environment = .value }}
{{- end }}
{{- end }}
{{- end }}

# Lumiqot CLI environment

## Installing software and dependencies

- Use `uv` to manage project Python dependencies. Ubuntu manages the system `python3`.
- Use `mise` for language runtime management.
- Use `python-analysis` or `~/.venvs/analysis/bin/python` for the shared read-only analysis environment.
- Lumiqo Manager provisions the shared tools under `/opt/lumiqo/environment/current/bin`.
  To change their managed installation, update the Manager's environment recipe.
- Ubuntu provides `convert` (ImageMagick 6) and `yq` (the jq-based implementation).
  The Manager provides aliases for `fd` and `bat`.

## Managed versions
{{- if and $environment $environment.versions }}
{{ range $name, $version := $environment.versions }}
- {{ $name }}: {{ $version }}
{{- end }}
{{- else }}

Managed version information is unavailable.
{{- end }}

## apt packages
{{- if and $environment $environment.aptPackages }}

```text
{{ $environment.aptPackages }}```
{{- else }}

Package information is unavailable.
{{- end }}
