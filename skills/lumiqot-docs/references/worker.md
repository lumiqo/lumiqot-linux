# Lumiqot Worker manual

## Repositories and authorization

{{ if .Worker.Discovery -}}
GitHub repositories with the `lumiqo-managed` topic are managed by this Worker. They must be accessible to Worker's GitHub credentials and must not be archived or disabled. Issue authors and follow-up commenters must be repository owners or current collaborators. To adopt a third-party report, an authorized person creates a separate issue identifying the source and requested work.
{{ else if .Worker.Repositories -}}
This Worker manages these explicitly registered GitHub repositories:
{{ range .Worker.Repositories }}
- `{{ . }}`
{{ end }}
Issue authors and follow-up commenters must be repository owners or current collaborators. To adopt a third-party report, an authorized person creates a separate issue identifying the source and requested work.
{{ else -}}
No GitHub repositories are registered, and GitHub topic discovery is disabled.
{{ end }}
{{ if .Worker.GiteaEnabled -}}
Managed Gitea is Worker's local Gitea instance at `{{ .Worker.GiteaURL }}`. Worker discovers its repositories without individual registration or topics and creates Profile labels in executable repositories. All users of this instance may submit requests. Requests may also change writable GitHub repositories connected to the starting workspace.
{{ else -}}
Managed Gitea is disabled in this environment.
{{ end }}

Attach exactly one label matching a configured Profile name, including case. Check `lumiqot profile list` before submitting. The examples below assume a Profile named `codex`. The Profile selects the harness and provider. Worker saves the execution settings at acceptance. Changing labels later does not switch providers.

## Archived repositories

Worker reports archive status offline with `-mode archived-repositories`. The following queries include archived repositories that are hidden by default. Issuedex requires `--state` or `--since`. Including a repository in search results does not enable task or test execution on an archived checkout.

```sh
lumiqot artifactdex list --include-archived
lumiqot taskdex search --include-archived
lumiqot testdex list --include-archived
lumiqot diffdex repos --include-archived  # when bundled
lumiqot issuedex --state all --include-archived
```

The bundled `ghm` automatically passes `-include-archived` to Worker's GitHub mirror. Its launcher uses the bundled Worker and `~/.config/lumiqot/worker.json` unless overridden by `GHM_WORKER` and `GHM_CONFIG`.

## Submitting issues and checking progress

Describe the goal, scope, and completion criteria in the body. Put execution settings on separate top-level lines. Save the contents of this example as `issue.md`:

```markdown
/ai timeout 60m

Update the README installation instructions to match the current CLI.

## Completion criteria

- Verify that the documented commands work with the current CLI.
```

Use an authenticated `gh` CLI. Replace the repository and issue number `42` with actual values:

```sh
gh issue create --repo owner/repo --label codex --title 'Update installation instructions' --body-file issue.md
gh issue list --repo owner/repo --label codex --state all
gh issue view 42 --repo owner/repo --comments
```
{{ if .Worker.GiteaEnabled }}
For Managed Gitea, use the actual Gitea URL and `owner/repo`.

```sh
gt issue create --host '{{ .Worker.GiteaURL }}' --user lumiqo --repo owner/repo --label codex --title 'Update installation instructions' --body-file issue.md --no-input
gt issue list --host '{{ .Worker.GiteaURL }}' --user lumiqo --repo owner/repo --label codex --state all --json number,title,state --no-input
gt issue view 42 --host '{{ .Worker.GiteaURL }}' --user lumiqo --repo owner/repo --comments --no-input
```
{{ end }}
Worker records progress and results in issue comments. It leaves the issue open when clarification or further work is needed. An authorized person replies or requests additional work through ordinary comments on that open issue. Depending on the result, Worker publishes Git changes and closes the issue. Publication failures leave the issue open.

## `/ai` directives

Write one `/ai key value` directive per top-level line in the initial issue body. Keys and enumerated values are case-sensitive. Separate tokens with inline whitespace; do not quote values or append explanations. Examples inside fenced code blocks, block quotes, lines indented by four spaces or a tab, and HTML comments starting at the beginning of a line are ignored.

| Syntax and example | Meaning and default |
| --- | --- |
| `/ai timeout 60m` | Time limit per turn. Defaults to the selected Profile’s `timeout`. |
| `/ai model <model-id>` | Model ID. Uses the Profile model or the harness default. |
| `/ai effort high` | Reasoning level. Uses the Profile effort or the harness default. |
| `/ai branch release/v2` | Shared starting and publication branch for ordinary writable repositories. Defaults to each repository’s default branch. |
| `/ai write results` | Publishes only `results/<issue number>/` in the `+local` companion (`LUMIQO_ARTIFACT_DIR`). Issues of one repository with this setting run in parallel. Changes to ordinary repositories are discarded; other `+local` changes fail the job. `/ai branch` then only selects an existing branch to read. Requires Persistent Local. |
| `/ai artifact-type report` | Uses `.lumiqo/artifacts/report.yaml` in the issue's repository to provision an artifact destination. Disabled when omitted. |
| `/ai needs #13` | Also accepts `/ai needs issue#13`. Waits for successful Worker completion of the referenced issue. One dependency per line; none by default. |
| `/ai run <id>` | Read-only access to a finished lumiqo-runner result at `<runs_root>/<id>/` (default `~/runs`). IDs match `[a-z0-9][a-z0-9._-]{0,63}`. One per line; the run must have `status.json` schema 1 with state succeeded/failed/killed/canceled, otherwise the issue is rejected (unfinished runs are not awaited). |

Repeat `needs` for multiple dependencies and `run` for distinct run IDs. Duplicate other keys, unknown keys and invalid values prevent acceptance. Remove obsolete `/ai provider` lines and choose a Profile label. Correct errors in the body before acceptance. Later body edits do not change accepted settings.

### Issue comments

Use the first nonblank line of an authorized comment on an open issue.

- `/ai note` on its own line saves the following text as context for later turns without starting one or answering a pending question.
- `/ai stop` optionally followed by a reason (up to 500 characters) stops queued work or interrupts the agent and preserves work on hold. Once the agent result is final, publication continues. Resume with a new ordinary comment, repeating any instructions still needed from before the stop.
- `/ai timeout 3h` starts a new turn with the new limit. Put instructions on subsequent lines. The limit persists for future turns and leaves an already running turn unchanged. Invalid values start no turn.

`/ai retry` and comment-based adoption of third-party issues are unavailable.

### Time, model, and reasoning level

- `timeout` must be a positive duration in whole seconds, with units such as `60s`, `60m`, `2h`, or `1h30m`. It covers one turn from implementation through required automatic integration and publication, excluding waiting time. Individual Git operation limits also apply.
- Model IDs must match `^[A-Za-z0-9][A-Za-z0-9._:/-]{0,199}$`. Choose a model supported by the Profile’s provider. Pi accepts full IDs including a colon, such as `qwen4-pi:latest`.
- Allowed effort values are `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` and `ultra`. Worker validates effort against the harness and model. Pi maps `none` to `off`. Implementation and automatic integration use the same provider, model and effort.

### Working branch

Worker uses the requested upstream branch for the starting repository, related ordinary writable repositories, and existing writable repositories attached during execution. If the branch is missing, Worker creates it upstream from the latest fetched commit of the repository’s upstream default branch before starting work in that repository. If another writer creates the branch first, Worker fetches and uses that branch. Worker records each creation's repository, branch, and starting SHA in its logs and in the issue comments. If preparation fails, Worker records the reason, stops the turn, and leaves any created branches upstream.

Read-only members use their configured refs. Persistent Local (`+local`) uses `main`. Creating and attaching new repositories is available for jobs targeting the default branch.

Branch names cannot contain whitespace, control characters, or `~^:?*[\`. They cannot be `@` alone, begin with `-`, end with `.`, or contain `..` or `@{`. Slash-separated components cannot be empty, begin with `.`, or end with `.lock`.

### Saving artifacts

{{ if .Worker.PersistentLocal -}}
Persistent Local is enabled. `artifact-type` must contain 1–64 lowercase ASCII letters, digits, or hyphens, beginning with a letter or digit. Before using `/ai artifact-type report`, create `.lumiqo/artifacts/report.yaml` as a regular file on the selected branch of the writable issue repository. Definition and output paths cannot use symbolic links.

Include a request such as "Save the findings to `$LUMIQO_ARTIFACT_DIR/report.md`" to select the runtime-provisioned `results/<issue_number>/` directory in the starting repository's `+local` companion. On successful answers or publication, Worker saves Persistent Local changes to Internal Gitea.
{{ else -}}
Persistent Local is disabled. The artifact output feature requires Persistent Local; enable it before submitting an issue with `/ai artifact-type`.
{{ end }}

### Waiting for preceding issues

```text
/ai needs #13
/ai needs owner/other-repo#5
{{ if .Worker.GiteaEnabled }}/ai needs {{ .Worker.GiteaURL }}/owner/local-repo/issues/7
{{ end }}```

`#number` refers to the same repository; `owner/repo#number` refers to another repository on the same service. Use a complete issue URL across services. GitHub URLs must use the HTTPS host used by Worker, such as `https://github.com/owner/repo/issues/5`.
{{ if .Worker.GiteaEnabled }}Managed Gitea URLs use `{{ .Worker.GiteaURL }}`.
{{ end }}URLs must end with `/owner/repo/issues/number`, without a query or fragment.

Worker waits until every dependency is recorded as successfully completed in the same Worker's state database. Dependencies must be issues in managed repositories available to the requester under Worker's input authorization. Invalid references, self-references, and unreadable issues fail acceptance; duplicates are combined. The requester creates and labels preceding issues.

Manual closure, invalidation, failure, holds, awaiting an answer, and waiting to continue after partial publication do not satisfy dependencies. Waiting consumes no execution slot, workspace lock, or execution time. Administrators can inspect `scheduling.unresolved_needs` in Worker `-mode status`. To resolve a dependency cycle, cancel the affected requests and create new issues with acyclic dependencies.
