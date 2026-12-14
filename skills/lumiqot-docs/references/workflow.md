# Lumiqot Workflow

Implement each workflow as a single Python script with PEP 723 metadata. Run deterministic processing in code; delegate judgment and generation to independently executable Worker issues. Specify inputs, expected artifacts, and completion criteria for each issue.

The installer creates an Internal Gitea task repository and shared artifact definition for each workflow. Each issue writes `results.jsonl`, and Worker saves the output in the primary repository's `+local` companion. Store accompanying files in the issue's `files/` directory and reference them with relative paths from the corresponding record.

Define an async function with `@workflow`, and use `await agent(...)` and `await parallel(...)`. Write conditionals and loops in Python. The SDK submits issues with input references, waits for completion over JetStream, and validates Git commits and results. Do not assume execution order within a repository; `parallel` waits for all children and returns a `list[Results | IssueFailed]` in request order: a failed child is a returned `IssueFailed` value (exported by the SDK), while a single `await agent()` raises it. Raise a returned `IssueFailed` explicitly to block the run for recovery; failed outcomes are not saved, so replay reads current child state and a changed plan stops with `ReplayMismatch`. `await record.read_file("files/x")` returns an attachment as bytes from the artifact's exact commit SHA.

The SDK retains validated results in a ledger and replays the fixed script after a restart. Construct issue contents and submission order deterministically. Use the existing recovery procedures for failed Worker issues. Services use systemd and journald.

Direct runs: `lumiqot workflow submit [--input JSON] < workflow.py` installs or updates the script and queues a run in one step (input defaults to JSON `null`; output includes workflow, revision and run ID; no run starts if the install/update fails). Same-name install/submit updates in place, keeping the repository, history, artifacts and runs; changed source or lock makes a new revision, rejected while any run is `submitted`, `running` or `blocked`. `install` registers/updates without running. `lumiqot workflow run NAME < input.json` queues a run for the registered workflow with one JSON value and prints a durable run ID (`run-1`, `run-2`, ...) without waiting. The value is passed unchanged to the `@workflow` function; no root issue or root AI task exists, so call `agent()` explicitly for AI preprocessing. Workflows that never call `agent()` also work. Each run has its own input, state, result and child issues, and restarts replay it without duplicating issues. `lumiqot workflow list [--json]` lists installed workflows. `lumiqot workflow status NAME [--run ID] [--json]` shows a run's state (`submitted`, `running`, `blocked`, `completed`, `failed`), the child tasks created so far with their states, and the result or error; dynamic workflows have no fixed total. `lumiqot workflow trace NAME --run ID [--json]` prints the execution trace for that run. `lumiqot workflow logs NAME [--run ID] [--lines N]` prints the service journal. Compatibility: workflows installed with an earlier SDK keep that SDK until a changed script is installed or submitted under the same name; their root-issue runs that already started continue after upgrade, but new root issues no longer start runs.

Per-agent profile: `agent(task, profile="codex")` selects the Worker profile label (for example `qwen-bridge` or `claude`) for that child issue. The default is `codex`, the root issue profile is unchanged, and the profile is part of the durable call identity, so changing it for an already-recorded call halts replay.

Related repositories: in the `lumiqot` TOML block, `repositories` lists read-only workspace members and `write_repositories` lists writable ones, both as `owner/repo` (GitHub) or `owner.gitea/repo` (Internal Gitea). A repository appears in only one array; duplicates (case-insensitive, within or across arrays) are rejected, and the two arrays together allow at most 16. Aliases are `related-1`, `related-2`, ... with read-only members first.

{{ if .Worker.GiteaEnabled -}}
Internal Gitea is configured at `{{ .Worker.GiteaURL }}`.
{{ else -}}
Internal Gitea is disabled in this environment. Workflow installation requires enabling it.
{{ end -}}
{{ if not .Worker.PersistentLocal }}
Persistent Local is disabled. Workflow artifact output requires enabling it.
{{ end }}
