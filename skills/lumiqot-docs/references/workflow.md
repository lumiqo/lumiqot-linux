# Lumiqot Workflow

Implement each workflow as a single Python script with PEP 723 metadata. Run deterministic processing in code; delegate judgment and generation to independently executable Worker issues. Specify inputs, expected artifacts, and completion criteria for each issue.

The installer creates an Internal Gitea task repository and shared artifact definition for each workflow. Each issue writes `results.jsonl`, and Worker saves the output in the primary repository's `+local` companion. Store accompanying files in the issue's `files/` directory and reference them with relative paths from the corresponding record.

Define an async function with `@workflow`, and use `await agent(...)` and `await parallel(...)`. Write conditionals and loops in Python. The SDK submits issues with input references, waits for completion over JetStream, and validates Git commits and results. Do not assume execution order within a repository; `parallel` returns results in request order.

The SDK retains validated results in a ledger and replays the fixed script after a restart. Construct issue contents and submission order deterministically. Use the existing recovery procedures for failed Worker issues. Services use systemd and journald.

{{ if .Worker.GiteaEnabled -}}
Internal Gitea is configured at `{{ .Worker.GiteaURL }}`.
{{ else -}}
Internal Gitea is disabled in this environment. Workflow installation requires enabling it.
{{ end -}}
{{ if not .Worker.PersistentLocal }}
Persistent Local is disabled. Workflow artifact output requires enabling it.
{{ end }}
