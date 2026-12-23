# Event hooks

`lumiqot-hooks.service` runs executables from `{{ .Home }}/.config/lumiqot/hooks.d/EVENT/` when Worker publishes `lumiqo.events.EVENT`. It is enabled by default and does nothing until a hook exists. Use hooks for short reactions on this host, such as refreshing an index or sending a notification. Use a [Workflow](workflow.md) for multi-step work that needs a ledger, and a dedicated [JetStream consumer](jetstream.md) for custom subscribers.

## Events

| Directory | When |
| --- | --- |
| `repository.pushed` | The default branch tip changed; `branch`, `before`, `after`, `trigger` |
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

## Operation

```sh
lumiqot service status hooks
lumiqot service disable hooks   # or enable
systemctl --user status lumiqot-hooks   # shows the NATS connection state
```

Service health does not depend on NATS. If hooks do not run, check `hooks list`, the journal, the connection state, and `lumiqot service status nats`, in that order.
