# Lumiqot Workflow

Implement each workflow as a single Python script with PEP 723 metadata. Run deterministic processing in code; delegate judgment and generation to independently executable Worker issues. Specify inputs, expected artifacts, and completion criteria for each issue.

The installer creates an Internal Gitea task repository and shared artifact definition for each workflow. Each issue writes `results.jsonl`, and Worker saves the output in the primary repository's `+local` companion. Store accompanying files in the issue's `files/` directory and reference them with relative paths from the corresponding record.

### Child outcomes in SDK v3

Inside the async `@workflow` function, await each request once. `await agent(...)`, `wait_turn()` and `wait_completed()` return a `TurnResult` for the first accepted turn. `await parallel(...)` returns a list of these outcomes in input order. Execution order can vary.

```python
turn = await agent("Collect the source data")
if not turn.success:
    raise RuntimeError(turn.message or turn.status)
return await agent("Summarize the data", inputs=[turn.results])
```

Check `success` before reading `results`. Verified `implemented`, `implemented_pending` and `answered` outcomes succeed, even with empty JSONL. Other outcomes and permanent artifact verification failures return `success=False` and `results=None`. Inspect `status`, optional recovery `message` and `artifact_error`. A normal return completes the workflow even if a child failed. Raise an exception to fail the run. Replay reuses recorded outcomes including failures. Keep requests and submission order deterministic. Use `await record.read_file("files/x")` to read attachment bytes at the exact artifact commit.

### Running workflows

Direct runs: `lumiqot workflow submit [--input JSON] < workflow.py` installs or updates the script and queues a run in one step (input defaults to JSON `null`; output includes workflow, revision and run ID; no run starts if the install/update fails). Same-name install/submit updates in place, keeping the repository, history, artifacts and runs; changed source or lock makes a new revision, rejected while any run is `submitted`, `running` or `blocked`. `install` registers/updates without running. `lumiqot workflow run NAME < input.json` queues a run for the registered workflow with one JSON value and prints a durable run ID (`run-1`, `run-2`, ...) without waiting. The value is passed unchanged to the `@workflow` function; no root issue or root AI task exists, so call `agent()` explicitly for AI preprocessing. Workflows that never call `agent()` also work. Each run has its own input, state, result and child issues, and restarts replay it without duplicating issues. `lumiqot workflow list [--json]` lists installed workflows. `lumiqot workflow status NAME [--run ID] [--json]` shows a run's state (`submitted`, `running`, `blocked`, `completed`, `failed`), the child tasks created so far with their states, and the result or error; dynamic workflows have no fixed total. `lumiqot workflow trace NAME --run ID [--json]` prints the execution trace for that run. `lumiqot workflow logs NAME [--run ID] [--lines N]` prints the service journal. `lumiqot workflow force-stop NAME (--run ID | --all) [--children] [--reason TEXT] [--json]` is the emergency stop: it durably records the request, the service cancels the run (state `cancelling` until applied, then `cancelled`; never resumed), unsent child requests are dropped, and `--children` also posts `/ai stop` to unfinished child Issues (otherwise they keep running). Compatibility: workflows installed with an earlier SDK keep that SDK until a changed script is installed or submitted under the same name; their root-issue runs that already started continue after upgrade, but new root issues no longer start runs.

Use `lumiqot workflow history --json` for all registered workflows’ runs, newest first. Filter by `--workflow NAME`, `--active` (including blocked and cancelling) or repeated `--state STATE`, then apply a global `--limit N`. The command reads local databases without running scripts. Identify runs by `workflow_id` and `run_id`. Times are Unix seconds or null. On exit 1 check `complete`, `errors` and `global_error` before using partial results. Preserve previous data for failed workflows.

Per-agent profile: `agent(task, profile="codex")` selects the Worker profile label (for example `qwen-bridge` or `claude`) for that child issue. The default is `codex`, and the profile is part of the durable call identity, so changing it for an already-recorded call halts replay.

Parallel children: the Worker runs one issue of a repository at a time, so ordinary requests in `parallel()` run one after another. Pass `agent(task, results_only=True)` for research and analysis children that only write their results directory. It adds `/ai write results`, and the Worker runs such children together up to the Profile's `concurrency`. Their changes to ordinary repositories are not published. The option is part of the durable call identity and requires a Worker and SDK that support it.

Related repositories: in the `lumiqot` TOML block, `repositories` lists read-only workspace members and `write_repositories` lists writable ones, both as `owner/repo` (GitHub) or `owner.gitea/repo` (Internal Gitea). A repository appears in only one array; duplicates (case-insensitive, within or across arrays) are rejected, and the two arrays together allow at most 16. Aliases are `related-1`, `related-2`, ... with read-only members first.

{{ if .Worker.GiteaEnabled -}}
Internal Gitea is configured at `{{ .Worker.GiteaURL }}`.
{{ else -}}
Internal Gitea is disabled in this environment. Workflow installation requires enabling it.
{{ end -}}
{{ if not .Worker.PersistentLocal }}
Persistent Local is disabled. Workflow artifact output requires enabling it.
{{ end }}
