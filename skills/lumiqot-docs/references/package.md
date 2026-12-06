# Script distribution and operation

Use the [SDK example](https://github.com/lumiqo/lumiqot-workflow-sdk-python/blob/main/examples/workflow.py) to prepare a Python script with a PEP 723 `script` block and a `lumiqot` TOML comment block. Dependencies may use the SDK's Git URL. Define an async function with `@workflow` and call it from `if __name__ == "__main__":`.

```sh
lumiqot workflow install < workflow.py > installed.json
```

The `lumiqot` block requires `name` and accepts `description`. List related repositories under `repositories` using Worker names such as `owner/repo` or `owner.gitea/repo`. The installer generates a workspace v2 manifest with read members at `main`.

The installer creates a private `workflow/NAME` repository containing the input source and generated definitions in its initial commit. Worker provisions `+local`. The execution environment supplies NATS, Gitea, and persistent state. Keep secrets out of input, dependency URLs, and logs. Only trusted callers should install scripts.

After receiving JSON, append the task instructions to `root_issue.body`. Submit an issue with the `codex` label in the returned repository using the managed Gitea account identified by `root_issue.author_ids`. For REST, use `root_issue.url` and `root_issue.label_id`. Preserve the marker and `/ai artifact-type workflow-results` line.

```sh
journalctl -u lumiqot-workflow-script-NAME.service
lumiqot workflow uninstall NAME
```

After resolving a startup failure, pass the same bytes to stdin again. Use a different name for a changed script. Once registration is ready, systemd restarts it at boot and after process exit, using the same SQLite state and durable consumer. Uninstall removes the unit but retains the repository, issues, artifacts, and persistent state.

See [CLI procedures](https://github.com/lumiqo/lumiqot-linux#script-workflows) and [Worker workspace v2](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/WORKSPACES_V2.md).
