# Workflow SDK v2 task instructions

These artifact rules apply to both root and child Issues. The Issue body defines the task and the expected output record structure.

## Artifact directory

The Worker sets these variables for typed Issues.

| Variable | Meaning |
| --- | --- |
| `LUMIQO_ARTIFACT_DIR` | Absolute path to this Issue's output directory, `results/<issue_number>/` in the task repository's persistent `+local` checkout. Write the outputs here. |
| `LUMIQO_ARTIFACT_TYPE` | Artifact type selected when the Issue was opened. SDK v2 tasks use `workflow-results`. |
| `LUMIQO_ARTIFACT_DEFINITION` | Absolute path to the artifact definition in the task repository checkout. |
| `LUMIQO_ISSUE_NUMBER` | Current Issue number in decimal. |
| `LUMIQO_REPOSITORY` | Worker's repository identifier for the current Issue. |

## Required results

Write `$LUMIQO_ARTIFACT_DIR/results.jsonl` as UTF-8, with exactly one valid JSON value per physical line and no blank lines. Keep the total file size at or below 8 MiB (8,388,608 bytes). For zero results, create a zero-byte `results.jsonl`. Use the fields and value types requested in the Issue.

Save attachments under `$LUMIQO_ARTIFACT_DIR/files/` and list their paths relative to the output directory in the corresponding JSON object's `files` array. For example, save a Markdown report at `$LUMIQO_ARTIFACT_DIR/files/report.md` and reference it in a JSONL record like the second line below.

```jsonl
{"topic":"inventory","count":3}
{"topic":"summary","files":["files/report.md"]}
```

Use safe, normalized, slash-separated relative paths. Avoid absolute paths, empty components, `.`, `..`, `.git` (any case), backslashes, and control characters. Use regular files throughout the output tree, with no symlinks or Git submodules. Store the actual attachment content as a regular Git blob and avoid Git LFS pointer files.

## Input artifacts and publication

For each input artifact, use the repository, commit SHA, and path specified in the Issue body. If a line number is specified, read that one-based physical JSONL line. Resolve input attachment paths relative to the source Issue's results directory at the same commit. Follow the Issue's requested record structure when producing outputs.

Leave artifact collection and publication to the Worker.
