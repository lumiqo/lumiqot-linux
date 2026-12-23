# Script distribution and operation

Use the [SDK example](https://github.com/lumiqo/lumiqot-workflow-sdk-python/blob/main/examples/workflow.py) to prepare a Python script with a PEP 723 `script` block and a `lumiqot` TOML comment block. Dependencies may use the SDK's Git URL. Define an async function with `@workflow` and call it from `if __name__ == "__main__":`.

```sh
lumiqot workflow install < workflow.py > installed.json     # register/update without running
lumiqot workflow submit [--input JSON] < workflow.py         # install/update, then queue a run
```

`submit` prints `{"workflow","revision","commit_sha","run_id","state"}`; input defaults to JSON `null`. Installing or submitting a changed script under an existing name reuses the repository, history, artifacts and runs and creates a new revision commit (identical content creates none). Revision changes are rejected while the workflow has `submitted`, `running` or `blocked` runs; failed updates keep the previous registration and `submit` starts no run.

The `lumiqot` block requires `name` and accepts `description`. List related repositories under `repositories` using Worker names such as `owner/repo` or `owner.gitea/repo`. The installer generates a workspace v2 manifest with read members at `main`.

The installer creates a private `workflow/NAME` repository containing the input source and generated definitions in its initial commit. Worker provisions `+local`. The execution environment supplies NATS, Gitea, and persistent state. Keep secrets out of input, dependency URLs, and logs. Only trusted callers should install scripts.

`workflow run NAME` reruns a saved workflow. Start a run directly with a JSON value; no root issue is needed:

```sh
lumiqot workflow run NAME < input.json   # prints {"run_id":"run-1",...}; does not wait
lumiqot workflow list [--json]
lumiqot workflow status NAME [--run run-1] [--json]
lumiqot workflow trace NAME --run ID [--json]
lumiqot workflow logs NAME [--run run-1] [--lines 200]
lumiqot workflow force-stop NAME --run run-1 [--children] [--reason TEXT]   # or --all
```

```sh
lumiqot workflow logs NAME
lumiqot workflow uninstall NAME
```

After resolving a startup failure, pass the same bytes to stdin again. For an update, reuse the name after active runs finish or are cancelled. Once registration is ready, systemd restarts it at boot and after process exit, using the same SQLite state and durable consumer. Uninstall removes the unit but retains the repository, issues, artifacts, and persistent state.

See [CLI procedures](https://github.com/lumiqo/lumiqot-linux#script-workflows) and [Worker workspace v2](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/WORKSPACES_V2.md).
