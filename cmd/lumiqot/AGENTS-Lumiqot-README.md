# Lumiqot-generated agent instructions

Lumiqot renders one template per agent entry point when it refreshes the
environment status:

- `~/.config/lumiqot/CODEX-template.md` to `~/.codex/AGENTS.md`
- `~/.config/lumiqot/PI-template.md` to `~/.pi/agent/AGENTS.md`
- `~/.config/lumiqot/CLAUDE-template.md` to `~/.claude/CLAUDE.md`
- `~/.config/lumiqot/REPOS-template.md` to `~/repos/AGENTS.md` (the Worker
  `human_path`), read only by agents started under that directory
- `~/.config/lumiqot/WELCOME-template.md` is rendered by Lumiqo Remote on
  each MCP `connect`.

Write your own instructions in `~/.config/lumiqot/USER.md` (every agent,
including Worker jobs) or `~/.config/lumiqot/REPOS-USER.md` (only agents
started under `~/repos`). These files are never replaced and may be removed.

Before customizing a template, remove its first line containing
`LUMIQOT-AUTO-UPDATE` to keep your changes. The templates receive the decoded
status JSON, with fields such as `.schemaVersion`, `.collectedAt`,
`.components.githubCli.value` and `.components.workerSettings.value.profiles`.

The same update rule applies to `~/.config/lumiqot/ENVIRONMENT-template.md`.
Lumiqot renders it to `~/.local/share/lumiqot/docs/ENVIRONMENT.md` during
status refresh. Remove its first line before customizing environment or
installation policies. It receives the status JSON and `.home`; managed
tool versions and common command paths are under
`.components.environment.value.versions` and
`.components.environment.value.commands`. The installed apt package list in
`.components.environment.value.aptPackages` is deprecated and will be removed. Rendering errors appear in
`environmentError` and leave the previous document in place.

Language-specific versions, installation sources, mise inventory, and probe
states are in `.components.environment.value.languages`. Runtime update
policy is in `.components.environment.value.policy`. The default document
selects installed/update or missing/install guidance and explains automatic
updates and the user-owned shared Python workspace.
