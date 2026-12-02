---
name: lumiqot-worker-diagnose
description: Diagnose stuck Lumiqot Worker jobs and repository rename problems, inspect retained work, and perform authorized recovery of jobs or persistent-local repository mappings.
---

# Diagnose Lumiqot Worker jobs

Determine where processing stopped, what work survives, and which recovery path applies. A healthy Worker service does not imply that an issue is progressing. A bot comment saying “Codex run finished” or `Status: implementing` is a report of the agent run, not proof of commit, push, or issue completion.

Use [inspection.md](references/inspection.md) for commands and targeted database queries. Run them on the host and as the user that actually runs Worker. Discover the active service command, config, package and `state_dir`; do not assume the current checkout or a connected remote is that deployment. If the user names `lumiqot-test-deploy`, inspect its installed script and transport and use `--check`; do not invoke its default deployment mode to diagnose. Use the deployment's connection records when necessary. Do not hardcode a particular machine, account, repository, issue, or job ID into the investigation.

For a repository rename/transfer, an old persistent-local name, or a companion name collision, read [rename-recovery.md](references/rename-recovery.md). Distinguish source-repository continuity from renaming its internal storage. Verify immutable identities before changing mappings; a successful rename in `tea` alone does not update Worker state.

## Gather evidence

1. Read the issue and comments from its actual provider (GitHub or managed Gitea). Establish open/closed state, selection labels/types, latest human input, and bot report timestamps. Use the connected provider tools where available.
2. Check service health, readiness, draining, active count, and the service journal. Query Worker `-mode status` and select all turns for the issue; identify the latest turn rather than diagnosing an older failed turn that already has a successful successor.
3. Read `phase`, `error`, `cleanup`, `runs`, `session_id`, `options`, `worker_result`, `workspace`, `publication`, and `scheduling`. In particular, inspect `run_state`, `resume_kind`, `available_at_ms`, `wait_reason`, failure counts, and `interrupted`. Convert epoch milliseconds and journal times to a consistent timezone.
4. Correlate the transition with `issue_events`, nearby journal entries, current repository eligibility/authentication, and persisted blocks/claims. For uncertain executions, inspect recorded process identity and descendants before concluding that it is safe to resume.
5. Check artifacts and publication evidence before suggesting a new run. Report separately whether a draft, candidate commit, local main update, or upstream publication exists.

Start with targeted time windows and jobs. State, patches, sessions, and config can contain private content or credentials; select needed fields instead of dumping them wholesale. Reading credentials to diagnose an authorized environment is allowed, but do not print tokens or private keys.

## Decide how to recover

| Observation | Meaning and next step |
| --- | --- |
| Service stopped, unhealthy, or draining | Investigate lifecycle/journal first. A comment alone cannot make a stopped service process work. A restart does not by itself release settled holds. |
| Queued/waiting scheduler with quota, backoff, workspace claim, or repo conflict | Check `wait_reason` and the owner of the constraint. Quota may wait on API confirmation after reset; elapsed time alone does not guarantee resumption. Additional comments do not bypass these gates. |
| Latest turn `waiting`, `hold`, or `failed`, with execution settled and cleanup complete | A new authorized human comment can normally create the next turn, subject to the eligibility checks below. This is a new inference turn with prior context/draft, not merely retrying a push. |
| Interrupted/uncertain execution | A new post-stop authorized comment is the supported recovery input. Worker checks processes and archives partial work before creating a fresh session. Older pending comments are not replayed. Process uncertainty or a persistent repo block can still prevent recovery. |
| Saved publication candidate or partial publication, finalization exhausted | Prefer explicit operator `retry` to reconcile saved candidates and continue finalization without reimplementing. Confirm that the installed version supports retrying the recorded phase/publication state. |
| Cleanup/archive failure | Diagnose storage, permissions, process identity and blocks. Operator `cleanup` only retries evidence preservation/worktree removal; it does not run Codex or publish changes. |
| `done`/pushed but issue still appears open | Compare the actual remote, close/outbox state, and latest turn. Do not rerun implementation just to repeat delivery or close. |
| Persistent `repo_blocks` entry | A comment or restart does not clear it. Inspect all relevant processes, PID namespace, boot/start identity, worktrees and remote state before considering manual repair. |
| Repository renamed/transferred, stale companion name, or companion name collision | Follow [rename recovery](references/rename-recovery.md). Check identity, saved references and duplicate intake before repairing names; restarting alone does not migrate jobs. |

### Can a comment recover this issue?

Verify these conditions before answering yes:

- The issue is open and selected by the current repository configuration. For GitHub, the repo is still installed/enabled and matches the discovery topics/selection. The author and commenter must pass current authorization; GitHub normally uses the owner/current collaborators, while managed Gitea follows its provider policy. Bot comments are not recovery input.
- The latest turn is terminal for conversation intake (`waiting`, `done`, `hold`, `failed`), with scheduler `settled`. An active turn can ingest comments without starting the next turn yet. Closed issues do not restart from comments.
- Delivery/cleanup has settled, or the supported uncertain-execution recovery can finish it. There is no unresolved process/repository block or unavailable authentication.
- The user posts a **new** normal comment after the stop boundary if one exists. Editing an already processed comment does not start work. No special slash command is needed.

Explain draft handling: the next turn uses the target branch's latest state. Unpublished drafts can be restored when the base agrees; changed bases require reconstruction/revalidation from retained evidence. Changes already applied to main must not be reapplied as drafts. A retained session ID is context, not proof of retained or published changes.

Example comment to suggest, adapted to the evidence:

> Continue from the saved changes. Compare them with the current target branch, verify completed operations, rerun the necessary checks, and finish publishing the result.

Do not post it on the user's behalf unless requested. If the user requested diagnosis only, report the recovery action without executing it. If recovery is already authorized, carry it out within that scope and verify the resulting new turn or finalization.

### Separate diagnostic errors from actual revocation

`repository is no longer enabled` can mask discovery/metadata/authentication failures. Some versions clear the installation catalog on discovery errors and translate a `currentRepository` error into an authorization hold. Compare nearby `GitHub discovery`, `App authentication rejected (HTTP ...)`, and clone/persistent-local errors with current app installation, topic and repo state. Do not claim that a user removed a topic or revoked access based on this message alone.

For HTTP 403, distinguish authorization, primary rate limit, and secondary throttling using the response body, rate-limit headers and reset/retry times when available. Current API success does not prove why a past request failed. Keep the underlying cause marked unknown when historical evidence is missing. Personal `gh` authentication success does not establish that the Worker's GitHub App credentials work.

## Operator actions and completion

Use the deployed Worker's `retry`/`cleanup` only after stopping the Worker that shares its config/state directory. `status` is read-only and works while it runs. Do not launch an extra `once`/`poll` against a live service. Prefer supported commands to hand-editing SQLite phases, deleting locks, or rerunning Codex. `retry` is not a generic permission to repeat inference: unsupported holds return “Codex execution is not retried; submit a new request”.

When manual database repair is actually needed, preserve a consistent SQLite backup (including WAL through the backup API), verify process/publication state, and scope the repair to the demonstrated fault. Do not clear `repo_blocks` just to force progress. No extra approval is needed for read-only investigation or work already authorized by the user.

Report: affected host/job/turn, current state, timestamped stopping evidence, confirmed cause versus uncertainty, retained/published work, whether a comment suffices and its prerequisites, and the concrete recovery action. After authorized recovery, verify the new turn ID or publication/cleanup outcome; comment submission or service health alone is insufficient.
