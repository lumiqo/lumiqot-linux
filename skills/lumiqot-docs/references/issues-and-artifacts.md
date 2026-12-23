# Issues and artifacts

Workflows are started with `lumiqot workflow run NAME < input.json` (or `lumiqot workflow submit [--input JSON] < workflow.py` to install/update and run); the JSON value goes straight to the Python entrypoint and no root issue is created. AI agents inside Worker save results in the worktree and leave publishing and responses to Worker. See [Worker authorization](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/INPUT_AUTHORIZATION.md).

For each `agent`, the SDK adds `/ai artifact-type workflow-results`, validated input references, the destination, and the output contract to the issue body. Related repositories are accessed through an authorized workspace. Worker sets `LUMIQO_ARTIFACT_DIR` to `results/<issue_number>/` in the primary repository's `+local` companion. See [Worker artifact output](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/WORKSPACES_V2.md).

Write UTF-8 `results.jsonl` with one JSON value per line. Represent an empty set with a zero-byte file. Store large reports and images in `files/`, and include relative paths such as `files/report.md` in the corresponding JSON object's `files` array.

## Read from a published commit

Reference artifacts by the companion repository's published commit SHA and issue number. Do not substitute the current branch tip.

Passing verified `turn.results` (`Results`) as input references the entire JSONL file; passing an individual `Record` references its specific line and attachments. For a successful Worker outcome reported by `issue.turn_finished`, the SDK validates that the commit belongs to the published branch and checks the exact artifact path, file modes, JSONL, and accompanying file paths. Missing output, invalid JSON, or inputs that fail validation cannot be used downstream.

SDK v3 saves successful and failed outcomes for replay. Later turns on the same issue do not replace that outcome. If the outcome of issue submission is unknown, it reconciles both open and closed Gitea issues using the internal marker and author. See [SDK v3](https://github.com/lumiqo/lumiqot-workflow-sdk-python) for restart constraints and Map/Reduce examples.
