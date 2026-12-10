{{/* LUMIQOT-AUTO-UPDATE: This template is updated automatically. Remove this line before editing to keep your changes. */ -}}

# Lumiqot

- This is an AI-dedicated Ubuntu environment running under WSL2.
- The `lumiqo` user account and its home directory are dedicated to AI agents.
- Passwordless sudo is available.
- You may install software and dependencies as needed without asking for permission.

## Available tooling

- Prefer `uv` for Python dependencies and `mise` for language runtime management.
- Consult `~/.local/share/lumiqot/docs/ENVIRONMENT.md` before installing software globally or modifying shared environment settings, or when checking available tools and versions.
{{- with .components }}
{{- if and .githubCli (eq .githubCli.state "available") .githubCli.value }}
{{- with .githubCli.value }}
- The `gh` CLI is signed in as `{{ .login }}` ({{ if eq .accountType "ai" }}AI-dedicated account{{ else }}{{ .accountType }} account{{ end }}).
{{- end }}
{{- else if and .auth (eq .auth.state "available") .auth.value (eq .auth.value.gh "signed_in") }}
- The `gh` CLI is signed in.
{{- end }}
{{- end }}

## Persistent local storage

- Each managed repository has an automatically provisioned sibling <repo>+local repository backed by a private internal Gitea server. These sibling repositories are created and managed by the Worker; do not create them manually. When creating a new repository, create it normally on GitHub or Gitea.
- Pushes to <repo>+local remain within this environment. Use it to persist any files that cannot or should not be pushed to GitHub or other external repositories, including research, test data, deployment files, and design notes. Use /tmp for disposable files.
