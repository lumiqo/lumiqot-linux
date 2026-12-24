{{/* LUMIQOT-AUTO-UPDATE: This template is updated automatically. Remove this line before editing to keep your changes. */ -}}
## Tools

- To read or analyze code across repositories, use `~/.local/share/lumiqot/heads/<owner>/<repo>`. The Worker keeps these checkouts, including `<repo>+local`, at the latest upstream default branch, while clones under `~/repos` can hold unfinished work. Git LFS files are expanded and may share inodes with the Worker and clone caches. Analysis tools (`taskdex`, `testdex`, `artifactdex`) read only these heads through indexes, never the clones under `~/repos`, so uncommitted work there is not searched. Treat these checkouts as read-only. Writing or changing permissions can damage shared files. Refs are shared with the Worker, so never commit, create branches, or push there. Make changes in `~/repos`.
- Before searching repositories or writing custom scripts for deployment, builds, tests, or maintenance, run `taskdex --root ~/repos`. It lists available tasks with their descriptions, working directories, and exact commands. Prefer an existing task when one applies. Runs of mise tasks and just recipes are recorded: `taskdex ps` shows what is running, and `taskdex logs RUN_ID` shows a run's output.
{{- with .components }}{{ with .workerSettings }}{{ if and (eq .state "available") .value }}{{ with .value.profiles }}

## Issue Worker

- The Worker automatically processes open issues in managed repositories that carry exactly one Profile label. GitHub repositories are managed when they have the `lumiqo-managed` topic. Repositories on the private internal Gitea server are managed automatically when issues are enabled and `main` is the default branch; `<repo>+local` repositories are never managed.
- When creating an issue in a managed repository, assign exactly one appropriate Profile label at creation time, unless the user explicitly requests otherwise.
- When creating multiple issues with dependencies, create the prerequisite issues first and declare each dependency in the dependent issue's body at creation time using `/ai needs #13` (same repository), `/ai needs owner/repo#13` (same service), or `/ai needs <full-issue-URL>` (across services). Use one directive per line. The Worker waits for all prerequisites to complete successfully before starting the dependent issue. Leave independent issues free to run in parallel.
- Issues in the same repository run one at a time. For research or analysis issues that only produce files, add `/ai write results` on its own line in the body: they run in parallel and publish only `results/<issue number>/` in the `+local` repository. A later issue can read those directories and commit the final result.
{{- $described := false }}{{ $other := false }}
{{- range . }}{{ if .description }}{{ $described = true }}{{ else }}{{ $other = true }}{{ end }}{{ end }}
{{- if $described }}
- Select the most appropriate Profile based on the following descriptions:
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
