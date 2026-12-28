# Inspection commands

These examples target the packaged Linux deployment. Adapt paths and provider to the installed version. Execute on the Worker host as its Linux user. If connecting through SSH/WSL or a remote tool, use that environment's absolute paths and user runtime; the local journal and local `gh` login may be unrelated.

## Service and active configuration

```sh
lumiqot lifecycle status --json
systemctl --user show lumiqot-worker.service -p ExecStart -p MainPID -p ActiveState -p SubState
systemctl --user cat lumiqot-worker.service
journalctl --user -u lumiqot-worker.service --since '30 minutes ago' --no-pager -o short-iso
```

Use the `-config` argument from `ExecStart`. For a stopped service, its unit still describes the configuration. A root remote shell must run user commands as the Worker user with the correct `XDG_RUNTIME_DIR` and `DBUS_SESSION_BUS_ADDRESS`; do not mistake an empty root journal for missing Worker logs.

For the standard package (change these when the unit differs):

```sh
worker_config="$HOME/.config/lumiqot/worker.json"
worker_bin=/opt/lumiqo/distribution/current/libexec/lumiqot/lumiqo-worker
worker_state=$(jq -er '.state_dir | strings' "$worker_config")
jq '{state_dir,codex_binary,profiles: (.profiles // {} | keys),runs_root,repository_discovery}' "$worker_config"
"$worker_bin" -config "$worker_config" -mode status |
  jq --arg repo 'OWNER/REPO' --argjson issue 4 \
    '[.[] | select(.repo == $repo and .issue == $issue)] | sort_by(.turn)'
```

`null` configuration values may mean defaults. Consult the deployed version before assigning a meaning. `available_at_ms` is epoch milliseconds; for example use Python `datetime.fromtimestamp(value / 1000, timezone.utc)`. A status snapshot can change during observation; record collection time and recheck after a significant transition.

For GitHub App deployments, these diagnostics check discovery and app authentication without starting jobs. They may call GitHub and mint installation tokens; run only the checks needed, especially during throttling:

```sh
"$worker_bin" -config "$worker_config" -mode repositories
"$worker_bin" -config "$worker_config" -mode app-check
```

They do not use the personal `gh` login to validate the App. If the wrapper hides HTTP details, inspect the corresponding version's app-auth and discovery implementation, and obtain only needed status/body/header fields in a targeted request. Never enable token-bearing HTTP debug output. Do not repeatedly poll a failing API.

## Targeted read-only SQLite inspection

Use the status output first to find the full job ID and all turns. For additional state, this example opens a transaction in read-only mode, inspects the schema before querying, and binds job IDs. Set `JOB_ID` to the selected ID, without assuming it equals the issue number.

```sh
python3 - "$worker_state/jobs.db" 'JOB_ID' <<'PY'
import json
import sqlite3
import sys
from pathlib import Path

db, job = sys.argv[1:]
with sqlite3.connect(Path(db).resolve().as_uri() + '?mode=ro', uri=True) as conn:
    conn.row_factory = sqlite3.Row
    conn.execute('BEGIN')
    schema = {
        r['name']: r['sql'] for r in conn.execute(
            "SELECT name, sql FROM sqlite_master WHERE type='table'"
        )
    }
    print('schema:', json.dumps(schema, ensure_ascii=False))
    # Adjust these queries if the installed schema differs.
    row = conn.execute('SELECT data FROM issue_state WHERE id=?', (job,)).fetchone()
    if row is None:
        raise SystemExit('job not found in this state directory')
    state = json.loads(row['data'])
    keys = ('id', 'phase', 'attempt', 'runs', 'error', 'cleanup', 'agent_done',
            'uncertain', 'recovery_after', 'input_after', 'continue_at',
            'session_id', 'previous_job', 'draft_path', 'recovery_archive',
            'sha', 'base', 'worktree', 'workspace', 'publication', 'worker_result',
            'pgid', 'boot', 'started')
    print('state:', json.dumps({k: state[k] for k in keys if k in state}, ensure_ascii=False))
    for table, query in (
        ('job_control', 'SELECT * FROM job_control WHERE job_id=?'),
        ('issue_events', 'SELECT * FROM issue_events WHERE job_id=? ORDER BY seq'),
    ):
        if table in schema:
            print(table, json.dumps([dict(r) for r in conn.execute(query, (job,))], ensure_ascii=False))
    repo = state.get('issue', {}).get('repo')
    if repo:
        for table in ('repo_blocks', 'workspace_claims'):
            if table in schema:
                print(table, json.dumps([dict(r) for r in conn.execute(
                    f'SELECT * FROM {table} WHERE repo=?', (repo,))], ensure_ascii=False))
PY
```

For multi-repo workspaces, also query claims/blocks for every member's repository key from the recorded workspace, using bound values. Inspect `conversations` to establish which job is the current turn, and `comment_inbox`/`comment_outbox` when diagnosing intake or delivery. Query only needed columns/rows after checking their schema. Outbox bodies and inbox data contain private issue content. Schema differences are a reason to adapt the query, not to migrate or initialize the database.

Do not copy just `jobs.db` while it is live; its WAL may contain recent changes. For a consistent backup use SQLite's backup API. Do not use immutable mode to inspect a live WAL database.

## Retained work and publication

Standard evidence location: `<state_dir>/artifacts/<job_id>/<attempt>/`. Use the recorded `attempt`, workspace and recovery paths. Artifacts may include:

- `changes.patch`: uncommitted source changes. Inspect size and diff summary; an empty patch does not prove no work was done.
- `workspace.tar`: the whole workspace, including ignored files. Saved only for interrupted runs whose outcome is unknown. Inspect its member list before extracting, and extract only into a separate scratch directory when needed.
- `workspace.json` and per-member archives/patches, including `+local` persistent-local members.
- Candidate/published SHAs and job refs in the managed Git repositories. Committed changes may be present here even when the patch is empty.

Use `ls -l`, `tar -tf`, and `git apply --stat PATCH` to inspect without applying changes. Verify that recorded archive paths exist and contain the relevant member. `cleanup: done` means the working tree was cleaned up; it does not mean work was published or evidence deleted.

Locate each actual managed bare repository from the configuration, workspace metadata or deployed implementation. Inspect refs with `git --git-dir=PATH for-each-ref refs/lumiqo/` and commits with `git --git-dir=PATH show --stat SHA`. Ref naming varies by version; do not infer object loss from one missing assumed ref. Avoid checkout/reset/clean operations during diagnosis.

Compare `publication.members` (candidate, expected/observed origin, published SHA and target branch), `workspace.members`, `worker_result`, actual local refs, and upstream refs. A frozen candidate is not proof of a successful push. Verify the actual upstream branch and ancestry; a branch that advanced may still contain the published SHA. `update_main` may intentionally stop at local main, while `update_main_and_push` requests upstream publication. Inspect each writable member, including persistent-local Gitea repos, for partial success. Do not reapply an already published member or automatically force-push/rebase a conflict.

## Operator recovery commands

These are mutation examples for an authorized recovery, not initial investigation. Record the original service state, check active jobs and choose an appropriate timeout; lifecycle actions affect the whole bundled application. Stop must succeed before maintenance against the same state. A drain timeout is not permission to kill active work.

```sh
lumiqot lifecycle drain --timeout 900
lumiqot lifecycle stop --timeout 120
"$worker_bin" -config "$worker_config" -mode retry -job 'JOB_ID'
# Or, when the identified problem is evidence preservation/removal only:
# "$worker_bin" -config "$worker_config" -mode cleanup -job 'JOB_ID'
lumiqot lifecycle start --timeout 60
```

Check command results and restore the intended service state even if maintenance fails; do not blindly execute the next command after an error. `retry` queues reconciliation/finalization for supported saved states; the running service processes it after start. Do not separately launch `once` or `poll`. Re-query status/events and the provider to verify the result. If retry rejects replay of inference, diagnose the eligibility for a new human comment instead of modifying the phase to bypass it.

For exact behavior in a source checkout matching the deployment, useful locations in `lumiqo-worker` are `cmd/lumiqo-worker/main.go`, `internal/orchestrator/{conversation,recovery,scheduler,authorization,discovery,app_auth,store}.go`, and `docs/{CONVERSATIONS,WORKSPACES_V2,RUNNING}.md`. Version-specific implementation takes precedence over these examples.
