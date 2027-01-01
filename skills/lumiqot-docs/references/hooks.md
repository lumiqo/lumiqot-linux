# Event hooks

`lumiqot-hooks.service` runs executables from `{{ .Home }}/.config/lumiqot/hooks.d/EVENT/` when Worker publishes `lumiqo.events.EVENT`. It is enabled by default and does nothing until a hook exists. Use hooks for short reactions on this host, such as refreshing an index or sending a notification. Use a [Workflow](workflow.md) for multi-step work that needs a ledger, and a dedicated [JetStream consumer](jetstream.md) for custom subscribers.

## Events

| Directory | When |
| --- | --- |
| `repository.pushed` | The default branch tip changed; `branch`, `before`, `after`, `trigger` |
| `repository.synced` | The read-only analysis checkout under heads is ready after a commit, branch or path change. Use this event to read files. Fields include `path`, `branch`, `before`, `after`, `trigger` |
| `repository.added`, `repository.removed` | A repository became managed, or stopped being managed for any reason |
| `repository.renamed` | `previous_repository` holds the old name |
| `repository.default_branch_changed` | `previous_default_branch` holds the old branch |
| `issue.started` | An attempt begins, before the agent starts |
| `issue.session_started`, `issue.session_finished` | The agent session ID is known; the agent has exited |
| `issue.turn_finished` | A turn's outcome is final; branch on `result` |
| `issue.completed`, `issue.stopped`, `issue.abandoned`, `issue.failed` | Specific outcomes, each also reported by `issue.turn_finished` |

Install a hook under `issue.turn_finished` or under the specific outcomes, not both, to avoid handling a turn twice. Held and invalid turns are only reported by `issue.turn_finished`. Fields are defined in the [Worker event specification](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/ISSUE_EVENTS.md). Any other event Worker publishes works the same way: name the directory after the subject without `lumiqo.events.`. Wildcards are not supported.

## Add a hook

Write the file elsewhere on the same filesystem, make it executable, and rename it into place. Changes take effect within seconds without a restart.

```sh
#!/bin/sh
# {{ .Home }}/.config/lumiqot/hooks.d/repository.pushed/example
set -eu
event=$(cat)
repository=$(printf '%s' "$event" | jq -r .repository)
after=$(printf '%s' "$event" | jq -r .after)
echo "$repository is now at $after"
```

```sh
lumiqot hooks list                                # state: ready, not executable, or invalid name
lumiqot hooks run repository.pushed/example --last # run once with the latest retained event
lumiqot hooks run repository.pushed/example < event.json
journalctl --user -u lumiqot-hooks.service        # results and hook output
```

`hooks run` executes the hook for real, including its side effects.

## Contract

- The event JSON arrives on stdin. `LUMIQOT_HOOK` (`EVENT/NAME`), `LUMIQOT_EVENT`, `LUMIQOT_EVENT_ID`, and `LUMIQOT_EVENT_ATTEMPT` (from 1) are set. The working directory is the home directory, and `PATH` includes `~/.local/bin`. NATS credentials are not passed.
- Exit 0 completes the event. Any other result is retried after 10 seconds, 1 minute, 5 minutes, and 15 minutes, then dropped after the fifth attempt.
- An execution is stopped after 10 minutes. For longer work, submit it with [`lumiqot runner start`](runner.md) and exit.
- Delivery is at least once. Make hooks safe to repeat, using `LUMIQOT_EVENT_ID` where needed.
- A hook handles one event at a time. Different hooks run in parallel, so hooks sharing a file need their own lock. Retries can change the order of events.
- A new hook starts with the next event. Events published while the service is stopped arrive after it starts, within stream retention.
- Deleting a hook or clearing its executable bit for over a minute discards its waiting events.

`repository.pushed` is recorded just before Worker advances its cache and the clone under `~/repos`, and Worker leaves a clone alone when it cannot fast-forward safely, for example with uncommitted changes. Do not assume the working tree is at `after`: check for that commit and exit nonzero to retry, or fetch it. Several pushes can arrive as one event, and `+local` repositories also send it.

Avoid loops: a hook that pushes to a managed repository or creates issues triggers further events.

## Hooks installed by Lumiqot

Managed lifecycle start registers `lumiqot-artifactdex-index`, `lumiqot-taskdex-index`, and `lumiqot-testdex-index` (and `lumiqot-diffdex-index` when the release includes diffdex) under `repository.synced`, `repository.removed`, and `repository.renamed`. Each runs `<cli> index update --event` with the event on stdin, so a nonzero exit is retried by the schedule above. Files carrying the `lumiqot-managed-index-hook` marker are rewritten on every start and removed on stop. A file with the same name that lacks the marker is never touched. Put your own hooks under other names.

Hooks only apply single events. `lumiqot-index.timer` runs `lumiqot index maintain` out of band, a minute after each start and every 30 minutes after that. It runs `index rebuild` for a CLI the first time and whenever the CLI executable changed, and `index reconcile` otherwise, which repairs missed events. Nothing is written while heads hold no checkouts, and a CLI without `index` support, or diffdex in a release built without it, is skipped, so an index is never replaced by an empty one. A repository whose Git LFS content is not yet expanded is retried on the next run. Stamps live in `${XDG_STATE_HOME:-~/.local/state}/lumiqot/index/`; `lumiqot index maintain --rebuild` forces a rebuild. Heads and index locations follow `heads_path` in `worker.json` and each CLI's environment variables. After artifactdex's first successful build, the former per-minute `lumiqot-artifactdex.timer` scan is removed.

For `repository.removed` with `reason: archived`, the index hooks keep collected rows and hide them from default queries. Managed hooks and maintenance use the bundled Worker and its configuration for archive lookups. If an event was missed, run `lumiqot index maintain`. Rebuilds after a CLI upgrade or with `--rebuild` carry archived rows forward from the existing index. Keep the database when troubleshooting because absent heads cannot be rescanned.

Heads are read-only. LFS files in them are hard links shared with the Worker's caches, so never write to or chmod them. Read analysis output through the CLIs, and edit in `~/repos`.

## Operation

```sh
lumiqot service status hooks
lumiqot service disable hooks   # or enable
systemctl --user status lumiqot-hooks   # shows the NATS connection state
```

Service health does not depend on NATS. If hooks do not run, check `hooks list`, the journal, the connection state, and `lumiqot service status nats`, in that order.

## Read Worker issue status

Use `lumiqot issue status --all --json` with Host exec for a single snapshot of open issues known to Worker. Use `lumiqot issue status --watch --jsonl` with Host stream for an initial snapshot followed by one JSON object per change. Both pass through the [Worker issue status contract](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/ISSUE_STATUS.md) on stdout. Keep stderr separate for diagnostics.

Replace the list with each snapshot's `items`. Apply every `upsert` (replace the entire `item`) and `remove` (delete by `key`) in arrival order, keyed by `(provider, repository, issue_number)`. Multiple lines can share a revision and revisions can skip numbers. Compare revisions only within one epoch. Once watching, ignore late bulk responses. On disconnect, an incomplete line or a read error, start a new watch and resync from its snapshot. Close the output pipe or send SIGTERM to stop watching.

An empty list has `items: []`. A nonzero exit means retrieval failed. If Worker reports an invalid mode or an uninitialized database, update Worker and start it normally once before retrying.

## Wait for an issue turn

`lumiqot issue wait ISSUE... [--any] [--timeout DURATION] [--since TIME] [--json]` blocks until Worker publishes `issue.turn_finished` for each issue (all of them, or the first with `--any`). ISSUE is an issue URL (GitHub or the `gt` host), `OWNER/REPO#N`, or `OWNER.gitea/REPO#N`. Each event is printed as one JSON line on stdout and a summary on stderr. `--since` takes an RFC 3339 time or a duration ago; `--timeout` defaults to 6h.

`lumiqot issue create --wait [--timeout DURATION] ARGS...` runs `gh issue create` or `gt issue create` from PATH with the arguments unchanged (so agent-trail records the issue), then waits for the printed issue URL. `-R OWNER.gitea/REPO` or a `gt` host URL selects `gt` (passed as `-R OWNER/REPO`); otherwise `gh`; without `-R` the `origin` remote decides. Run it as a background Bash command to be notified when the turn ends.

Exit status: 0 `implemented`/`answered`; 2 `pending`/`implemented_pending`/`stopped` (reply needed); 3 `failed`/`abandoned`/`invalid`; 4 timeout; 5 unknown result; 1 other errors. With several issues the worst status wins (order 0, 2, 4, 3, 5, 1).

Proposals from failed Tasks and Tests use `task.finished/lumiqot-task-proposal` and `test.finished/lumiqot-test-proposal`, managed hooks that run `lumiqot ops event EVENT` (lumiqo-ops, when the release includes it). `lumiqot-ops.timer` runs `lumiqot ops proposals process`. Proposals stay off until `~/.config/lumiqot/task-proposal.json` sets `repo`; check the queue with `lumiqot ops proposals status`.
