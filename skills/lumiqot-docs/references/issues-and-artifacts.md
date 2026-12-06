# Issues and artifacts

Append task instructions to `root_issue.body` from the installer's ready response. An explicitly authorized caller uses the specified managed Gitea account to submit `title`, `body`, and `labels: [root_issue.label_id]` to `root_issue.url`. AI agents inside Worker save results in the worktree and leave publishing and responses to Worker. See [Worker authorization](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/INPUT_AUTHORIZATION.md).

For each `agent`, the SDK adds `/ai artifact-type workflow-results`, validated input references, the destination, and the output contract to the issue body. Related repositories are accessed through an authorized workspace. Worker sets `LUMIQO_ARTIFACT_DIR` to `results/<issue_number>/` in the primary repository's `+local` companion. See [Worker artifact output](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/WORKSPACES_V2.md).

Write UTF-8 `results.jsonl` with one JSON value per line. Represent an empty set with a zero-byte file. Store large reports and images in `files/`, and include relative paths such as `files/report.md` in the corresponding JSON object's `files` array.

## Read from a published commit

Reference artifacts by the companion repository's published commit SHA and issue number. Do not substitute the current branch tip.

Passing `Results` as input references the entire JSONL file; passing an individual `Record` references its specific line and attachments. After receiving Worker's `completed` event, the SDK validates that the commit belongs to the published branch and checks the exact artifact path, file modes, JSONL, and accompanying file paths. Missing output, invalid JSON, or inputs that fail validation cannot be used downstream.

Resume stopped processing through the retry/recovery procedures for the same Worker issue. The SDK reuses validated artifacts. If the outcome of issue submission is unknown, it reconciles both open and closed Gitea issues using the internal marker and author. See [SDK v2](https://github.com/lumiqo/lumiqot-workflow-sdk-python) for restart constraints and Map/Reduce examples.
