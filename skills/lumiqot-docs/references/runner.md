# Runner

`lumiqot runner` runs commands and one-shot AI requests with a prepared working directory, a time limit and cleanup. Run `lumiqot runner COMMAND -h` for all options.

| Command | Use |
| --- | --- |
| `exec` | Run now; stdin, stdout, stderr and the exit code are the command's. Tests and other short commands |
| `ask` | Send one prompt from stdin to a model the runner selects; only the answer goes to stdout |
| `start` | Run detached for hours. Follow with `status`, `wait`, `logs`, `cancel` |

```sh
lumiqot runner exec --repo owner/repo --cwd api --no-changes -- go test ./...
lumiqot runner exec --dir . --runtime docker -- npm test
lumiqot runner ask --kind light < prompt.txt
lumiqot runner start --request-id exp-1 --repo owner/repo --max-time 24h -- python train.py
```

- `--repo` checks out pushed code of a managed repository with its related repositories and removes it afterwards by default. It reads Worker caches, which can lag upstream by several minutes; add `--online` right after a push.
- `--dir` runs in that directory without copying, so uncommitted changes are included and files the command changes stay changed. With neither option the run starts in an empty directory.
- `--input PATH` copies a file or directory to `$LUMIQO_RUNNER_INPUT`. The copy is writable; the original never changes.
- `exec` and `ask` add their own exit codes: 2 usage, 124 time limit, 125 the run could not be prepared or started, 143 stopped. `ask` also uses 1 for no valid answer and 75 for no quota left.
- `ask --kind` is `light` (short text from the given content), `writing` (judgement or research) or `work` (changes files). With the default `--execution direct`, `--tools read,bash,...` runs the model in Docker and defaults to the `closed` network, whose allowlist must contain the model provider. `--schema FILE` returns validated JSON.
- `ask --execution toolproxy --tools read --input notes.txt` runs pi on the host and the selected tools in a network-disabled Docker container. Use `/workspace/_input/notes.txt` in the prompt. Select one or more of read, bash, edit, write. The default image is local ubuntu:24.04. Inputs are copied (64 MiB total, 10,000 entries, no nested symlinks). Changes disappear on exit. This mode does not accept --repo, --dir, --agents or --env.
- `start` expects a line beginning with `LUMIQO-HEALTH-CHECK:` at least every 30 minutes and stops the command otherwise; `--health-interval 0` turns this off. Results stay in `~/runs/<id>/` and an issue can read them with `/ai run <id>`.

## Workspaces and Docker

Use `lumiqot runner` (formerly lumiqo-longrun) for job execution. Docker runs call `lumiqot isolator` (formerly lumiqo-runner) for isolation.

- To inspect a repository workspace after `exec`, `ask` or `start`, combine `--repo` with `--keep-workspace`. Omit `--no-changes`. Even failed and cancelled runs keep the workspace, including commits and copied inputs, in place instead of moving edits into `changes/`.
- Find finished runs with `lumiqot runner list --kept`. Save needed changes before `lumiqot runner clean ID`. It deletes the workspace including unpublished commits. Logs and results remain subject to normal retention. For a lost run, confirm its processes have exited first.
- With Docker and a linked Git worktree passed via `--dir`, the shared Git directory is read-only by default. Use `--git-write` only for trusted commands that need to commit. It exposes the entire shared Git directory, including hooks, config and other branches, for writing. It conflicts with `--read-only`.
