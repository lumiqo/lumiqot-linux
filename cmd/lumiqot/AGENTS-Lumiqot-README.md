# Lumiqot-generated Codex instructions

Lumiqot automatically updates `~/.codex/AGENTS.md` when it refreshes the
environment status. Before customizing `~/.config/lumiqot/AGENTS-template.md`,
remove the first line containing `LUMIQOT-AUTO-UPDATE` to keep your changes.
Lumiqot renders the template during the next status refresh.
The template receives the decoded status JSON, with fields such as
`.schemaVersion`, `.collectedAt`, and `.components.githubCli.value`.

The same update rule applies to `~/.config/lumiqot/ENVIRONMENT-template.md`.
Lumiqot renders it to `~/.local/share/lumiqot/docs/ENVIRONMENT.md` during
status refresh. Remove its first line before customizing environment or
installation policies. It receives the status JSON and `.home`; managed
tool versions and installed apt packages are under
`.components.environment.value.versions` and
`.components.environment.value.aptPackages`. Rendering errors appear in
`environmentError` and leave the previous document in place.

Language-specific versions, installation sources, mise inventory, and probe
states are in `.components.environment.value.languages`. Runtime update
policy is in `.components.environment.value.policy`. The default document
selects installed/update or missing/install guidance and explains automatic
updates and the user-owned shared Python workspace.
