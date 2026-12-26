{{/* LUMIQOT-AUTO-UPDATE: This template is updated automatically. Remove this line before editing to keep your changes. */ -}}

# Lumiqot

- This is an AI-dedicated Ubuntu environment{{ if not .nonWsl }} running under WSL2{{ end }}.
- The `lumiqo` user account and its home directory are dedicated to AI agents.
- Passwordless sudo is available.
- You may install software and dependencies as needed without asking for permission.

## Available tooling

- Prefer `uv` for Python dependencies and `mise` for language runtime management.
- Consult `~/.local/share/lumiqot/docs/ENVIRONMENT.md` before installing software globally or modifying shared environment settings, or when checking available tools and versions.
- Use `gh` for GitHub and `gt` for the private internal Gitea server. `gt` is a `gh`-like Gitea CLI, not the Graphite CLI.
- To file an issue for Worker and wait for it to finish, run `lumiqot issue create --wait ...` (same arguments as `gh`/`gt issue create`) as a background Bash command; wait for an existing issue with `lumiqot issue wait ISSUE...`. Exit status 0 means done, 2 means Worker needs a reply, 3 failed, 4 timed out.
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

## Repository instructions

- Repositories in this environment keep their agent instructions in `AGENTS.md`, which Claude Code does not load automatically. Before working in a repository, read its root `AGENTS.md` and any `AGENTS.md` in directories you edit, and follow them as you would `CLAUDE.md`.

## Persistent local storage

- Each managed repository has a sibling `<repo>+local` repository on the private internal Gitea server. The Worker creates and manages these sibling repositories; do not create them manually. Create new repositories normally on GitHub or Gitea.
- Pushes to `<repo>+local` stay within this environment. Do not commit internal working files, such as research notes, investigation reports, plans, design notes, work logs, test data, and deployment files, to repositories that are pushed to GitHub or other external hosts; commit them to `<repo>+local` instead. Use /tmp for disposable files.
- Keep in a repository only what belongs to the project itself, such as README.md, user-facing documentation, and files that the code or build reads. When unsure whether a file may be published, put it in `<repo>+local`.
{{- with .userInstructions }}

{{ . }}
{{- end }}
