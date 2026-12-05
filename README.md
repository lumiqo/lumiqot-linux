# Lumiqot Linux distribution

Build the Linux CLI with the bundled Worker, Librarian, Remote, Gateway, and
Artifact Collector. Each dependency can be built from an explicit Git commit.
The release contains binaries and dependency licenses.

```sh
go test ./...
scripts/package.sh v1.2.3 /path/to/worker WORKER_COMMIT \
    /path/to/gateway GATEWAY_COMMIT /path/to/librarian LIBRARIAN_COMMIT \
    /path/to/remote REMOTE_COMMIT /path/to/artifact-collector COLLECTOR_COMMIT
```

Build on Linux with Go 1.26 or newer, Python 3.11 or newer, Git, and tar.
The script archives the five input commits, builds for Linux amd64 and arm64,
and generates two tarballs and a shared SHA256SUMS asset in `dist/`. Publish all
three assets together in the stable GitHub release for that exact tag. Manager installs the archive and owns
the active symlink. The installed Gateway is available at
`/opt/lumiqo/distribution/current/bin/lumiqo-gateway`. Gateway configuration is prepared separately from package installation.

Manager publishes `artifact-collector` on PATH through
`/usr/local/bin/artifact-collector`, which points to the active package's
`bin/artifact-collector`. The same command is available to managed Worker jobs.
The archive records the full Collector source commit in
`share/lumiqot/artifact-collector.commit`, a file covered by the package manifest.
Use a Manager release that supports this link before installing the distribution.

```sh
artifact-collector --help
artifact-collector scan /path/to/artifacts --definition /path/to/definition.yaml --json
```

Worker jobs with `LUMIQO_ARTIFACT_DIR` and `LUMIQO_ARTIFACT_DEFINITION` can use
`artifact-collector` directly or pass `--json` for machine-readable results.

## Settings overview

Run `lumiqot status --json` as the managed Linux user to refresh the settings
overview. The command writes `~/.cache/lumiqot/status.json` with the latest
`components`, the snapshot before the last detected change in `previous`,
and the component names that changed in `changedComponents`. Identical
collections update the collection time and retain the last change. The report
includes Gateway connectivity, SSH public keys, selected Worker settings, and
the active GitHub CLI login and account type. Account types are stored per
GitHub login in `~/.config/lumiqot/github-cli.json` and default to personal.
Use `lumiqot github-cli set-account-type LOGIN personal|work|ai` to save a
classification and refresh the status cache.

Package activation installs `~/.config/lumiqot/AGENTS-template.md` and
`~/.codex/AGENTS-Lumiqot-README.md` if they are missing. A status refresh
renders the template to `~/.codex/AGENTS.md`. Lumiqot replaces templates
that begin with the `LUMIQOT-AUTO-UPDATE` comment with the bundled version.
Remove that line before editing the template. Templates can use
the decoded status JSON, including `.schemaVersion`, `.collectedAt`,
`.components.githubCli.value`, and `.components.gateway.value`.
Template errors are reported in `agentsError` and leave the previous
`AGENTS.md` in place.

Package activation also installs `~/.config/lumiqot/ENVIRONMENT-template.md`.
It uses the same first-line `LUMIQOT-AUTO-UPDATE` comment: leave the comment
to receive new bundled defaults, or remove the entire first line before
customizing it. A status refresh renders this Go `text/template` to
`~/.local/share/lumiqot/docs/ENVIRONMENT.md`. The template receives the same
status JSON as AGENTS, plus `.home`. The
`.components.environment.value` object contains `versions` (a map of shared
tool names to version strings),
`managedBin` (Manager's command directory),
`aptPackages` (installed package names and versions, one per line), `languages`,
and `policy`. Each language reports its ID, name, executable, version, detected
installation source, mise installations, and state: `installed`, `not-selected`,
`missing`, `error`, or `unknown`. PATH-visible runtimes and installed but
unselected mise versions are distinguished. A failed version check or inventory
does not turn into a claim that the language is uninstalled. Version probes run
outside the calling project. The policy comes from Manager's
`runtime-policy.json`, so major pins and release ages are not duplicated in
the template.

The default document covers Python, Node.js/JavaScript/TypeScript, Go, Rust,
Java/Kotlin, .NET, and Ruby. Installed runtimes get their version, source, and
update guidance; missing runtimes get a recommended installer with user and
project instructions taking precedence. It omits generic library-management
tutorials and PHP/C++ guidance. JavaScript package managers follow each
project's existing configuration and lockfile. Updater's default daily timing,
random delay, catch-up behavior, current timer state, and the distinction
between shared automatic updates and project-owned versions are documented.

Manager remains responsible for installing shared tools;
Lumiqot supplies and renders the documentation. Unavailable probes are
reported in the default document. Invalid template syntax or missing data
fields set `environmentError` in status and preserve the last good document.
Unchanged output is not rewritten. To restore automatic template updates,
delete the custom template and refresh status.

## Global Shortcut Registry

Shortcuts share one ID namespace across all resource types for the managed
Linux user. IDs contain at least two ASCII letters or digits. IDs and
letter-only prefixes are normalized to lowercase. An automatic ID appends
the next positive integer after the largest numeric suffix already used for
that prefix, including retired IDs. The first suffix is 1.

```sh
lumiqot shortcut register --prefix w --type workflow --target /path/to/workflow
lumiqot shortcut register --id pd --type workflow --target /path/to/workflow
lumiqot shortcut resolve w1 --json
lumiqot shortcut list
lumiqot shortcut retire w1
```

Supply exactly one of `--id` and `--prefix` when registering. Type and target
are required nonblank strings without control characters. The caller manages
the referenced resource and can reserve an ID before the resource exists.
Retirement is permanent and leaves the resource in place. Repeating retirement
of a retired ID succeeds.

- `register` prints the assigned ID, or `{"id":"w1"}` with `--json`.
- `resolve` prints the type and target separated by a tab. JSON includes
  `id`, `type`, `target`, and `retired: false`.
- `list` sorts by ID in lexicographic order. Text output uses tab-separated
  ID and state (`active` or `retired`), followed by type and target for
  active records. JSON returns an array with the same fields as `resolve`
  for active entries and just `id` and `retired: true` for retired entries.
- `retire` returns no output on success.

Exit status `0` means success, `2` indicates invalid arguments, and `1`
indicates a registry error. Diagnostics go to stderr. Unknown and retired IDs
have distinct diagnostics when resolving.

The Registry lives in `~/.config/lumiqot/shortcuts.yaml`. Manage entries with
`lumiqot shortcut` or their resource command. Retire Workflow IDs with
`lumiqot workflow uninstall`. Keep the adjacent `shortcuts.yaml.lock` in place while
the CLI is in use. Back up the complete YAML file, including retired entries.
When restoring, use a snapshot that includes every registration and retirement
that has already occurred. Losing those records can make old IDs reusable.

## Workflow packages

Use the bundled [lumiqot-workflow skill](skills/lumiqot-workflow/SKILL.md)
for package development and examples that connect Issue Worker, Artifacts,
and JetStream. Package activation registers it under `~/.agents/skills`.

A Workflow package is a trusted GitHub or Internal Gitea repository with a
`.lumiqo/workflow.yaml` at its root. Run the installer as the managed Linux
user. GitHub is the default provider and uses the active `gh` login. Select
`--provider gitea` to use the Worker's managed Gitea connection and credentials
for a package repository that account can read, including private repositories.
Setup and services run arbitrary package code with that user's access. Review
the exact revision before installing
and pass credentials through your application's normal secret store.
Parameters and manifest arguments are plain strings and are recorded on disk.

Use one task repository per Workflow instance by default, separate from the
distribution repository. Issues in the same task repo run serially. Select
the output contract with `/ai artifact-type <type>` in the initial Issue body.
Keep definitions in the task repo and enable Persistent Local for typed Issues.
Worker saves outputs under `results/<issue_number>/` in the task repo's private
`+local` companion. The daemon uses the completion event's `artifact_commit`
to verify that snapshot and records its repository, SHA, and output paths in
downstream Issues. See the [Issue and Artifact example](skills/lumiqot-workflow/references/issues-and-artifacts.md)
for Git inputs, fan-out/fan-in, and validation with the bundled
`artifact-collector`. The installer supports multiple task repositories
through multiple entries in `repositories`.

```yaml
version: 1
name: product-discovery
description: Product discovery workflow
parameters:
  target_repository:
    required: true
  cadence:
    default: weekly
repositories:
  research:
    template: tasks/research
setup:
  - [npm, ci]
services:
  - name: discovery
    command: [node, src/workflow.js]
```

```sh
lumiqot workflow install lumiqo/product-discovery-workflow --param target_repository=lumiqo/lumiqot-project
lumiqot workflow install lumiqo/product-discovery-workflow --id pd --ref v1.0.0 --param target_repository=lumiqo/lumiqot-project
lumiqot workflow install --provider gitea --id localpd --ref v1.0.0 --param target_repository=lumiqo/lumiqot-project lumiqo/internal-discovery-workflow
lumiqot workflow list --json
lumiqot workflow info pd
lumiqot workflow info pd --json
```

Without `--ref`, the installer uses GitHub HEAD or the head of the Gitea
repository's default branch. The installer resolves the ref to a full commit
SHA and downloads that commit's archive.
Archives accept directories and regular files, including dotfiles and
executable files. Links, special files, `.git` entries and escaping paths
are rejected. Templates are package-relative directories. Each produces
one independent root commit on `main`, including ignored and hidden files
such as `AGENTS.md` and `.lumiqo/artifacts/<type>.yaml`. Git tracks files, so empty
directories do not appear in the resulting repo. Templates are copied once.

Parameter keys must be nonblank strings without equals signs or control
characters. A `required: true` parameter needs a nonempty value. A string
`default` may supply it. Unknown and repeated keys are rejected. Quote
manifest strings that YAML would otherwise interpret as numbers or booleans.
A parameter can refer to any related repository. The installer treats it as
a string and leaves that repository alone.

Workflow IDs use 2–32 ASCII letters or digits. The Shortcut Registry folds
case and assigns IDs such as `w1` if `--id` is omitted. Repository keys
and service names use 1–32 characters from lowercase ASCII letters, digits,
underscores and hyphens. They start with a letter or digit. IDs are permanent even after
uninstall. Multiple instances have separate directories, repos and units.

Packages that declare repositories require the Worker-managed Gitea configured
in `~/.config/lumiqot/worker.json`. If necessary, initialize it with the
bundled Worker before installing.

```sh
/opt/lumiqo/distribution/current/libexec/lumiqot/lumiqo-worker \
  -config "$HOME/.config/lumiqot/worker.json" -mode gitea-setup
```

The installer uses Worker's existing Gitea credentials and Git login helper.
It creates a dedicated private `workflow` organization on first use, then private
repos such as `workflow/pd-research`. A pre-existing unrelated namespace or repo
blocks installation. Preserve the organization and repository description
markers while an installation may need to resume. Worker discovers the
nonempty, Issue-enabled repos on its normal next scan and provisions the
`codex` label. Existing Worker Issue admission and authorization apply.

Each instance lives under `~/.local/share/lumiqot/workflows/<id>/`, with
`program/`, `state/` and `installation.yaml`. Setup and services receive
the absolute paths through `LUMIQOT_WORKFLOW_CONFIG` and
`LUMIQOT_WORKFLOW_STATE_DIR`. Use the state directory for durable data.
The Global Shortcut Registry at `~/.config/lumiqot/shortcuts.yaml` stores
the absolute path to each Workflow’s `installation.yaml` as its target.
An installed `pd` instance has a record like the following excerpt.

```yaml
version: 1
id: pd
source: lumiqo/product-discovery-workflow
source_provider: github
revision: 0123456789abcdef0123456789abcdef01234567
name: product-discovery
status: installed
parameters:
  target_repository: lumiqo/lumiqot-project
  cadence: weekly
repositories:
  research:
    provider: gitea
    host: http://127.0.0.1:3031
    instance_id: 0123456789abcdef0123456789abcdef
    name: workflow/pd-research
    repository_id: 123
    initial_commit: 89abcdef0123456789abcdef0123456789abcdef
    published: true
    template: tasks/research
services:
  discovery:
    unit: lumiqot-workflow-pd-discovery.service
    command: [node, src/workflow.js]
    executable: /usr/local/bin/node
state_directory: /home/lumiqo/.local/share/lumiqot/workflows/pd/state
setup_done: 1
```

Gitea packages also record `source_instance_id` for the Worker's managed
Gitea instance. Older records without `source_provider` are read as GitHub
installations. Source credentials stay in the existing authentication
configuration.

Setup steps run noninteractively in manifest order after task repositories are
initialized.
Setup and service commands are argv arrays with `program/` as their working
directory. A service executable can be a bare name on the managed PATH, an
absolute path or a package-relative path such as `./bin/discovery`. Use
`systemctl` and `journalctl` for runtime operations as usual.

```sh
sudo systemctl start lumiqot-workflow-pd-discovery.service
sudo systemctl stop lumiqot-workflow-pd-discovery.service
journalctl -u lumiqot-workflow-pd-discovery.service
```

The installer uses sudo to register system units and reload systemd.
Install leaves the units disabled and stopped. Units run as the managed
Linux user with `Restart=on-failure`. They are ordered after Docker and
JetStream. The Workflow program handles service readiness and reconnection.
JetStream enablement is managed separately by Manager.

Setup commands and systemd services receive `NATS_URL` and `NATS_TOKEN` from
the connection file that Manager provisions for the runtime account. The
Workflow can use these variables with any NATS client to publish events,
subscribe and manage its own streams and Consumers. For example, a Workflow
command can use `nats --no-context stream info LUMIQO_EVENTS` with the
Manager-provided CLI. Keep the token out of parameters, files in the program
tree and log output. Processes running under the same OS user, and root, can
read the environment or access the mode `0600` connection file.

When a package declares setup commands or services, its install requires
valid Manager connection information. If the file is missing or unreadable,
apply `sudo lumiqo-manager install nats` and run the Installer as the managed
`lumiqo` user. A previously registered service with a missing connection file
fails during startup. Packages containing only task repository templates can
be installed without a NATS connection file.

To test authenticated setup against a temporary broker with a random loopback
port, run the following as a non-root user.

```sh
LUMIQO_NATS_SERVER_TEST="$(command -v nats-server)" \
LUMIQO_NATS_CLI_TEST="$(command -v nats)" \
  go test ./internal/workflow -run '^TestWorkflowNATSJetStream$' -count=1
```

If installation stops partway through, inspect `workflow info ID` and its
`status` and `stage`. Fix the reported error and resume the same instance.

```sh
lumiqot workflow install --resume pd
lumiqot workflow uninstall pd
```

Resume uses the saved package files, revision and parameters. It makes no
new request to the package source. It checks the task repositories' Gitea
identity, creation markers and repository IDs before using saved resources.
Completed setup steps are skipped. A failed or interrupted step may run again, so
write setup steps that can resume safely after partial completion. Install
and uninstall operations are serialized for the managed user.

Uninstall stops, disables and removes the instance's units, deletes
`program/` and retires the shortcut. Rerun uninstall if a step fails.
Task repos, Issues, Artifacts, `state/` and the installation record are
retained. Installed and retained instances both appear in `workflow list`.
NATS consumers belong to the Workflow program and remain in place. This
installer handles distribution and deployment. Workflows implement their own
processing and event handling.

## Worker maintenance

Package activation registers bundled skills under `~/.agents/skills` through
links to the active package. `lumiqot-worker-diagnose` covers stuck issue/job
investigation, retained artifacts, and choosing between a follow-up comment and
operator recovery. Its source is [SKILL.md](skills/lumiqot-worker-diagnose/SKILL.md).
New directories under `skills/` are packaged and registered automatically;
existing user-owned entries with the same name are preserved.

Run the bundled Worker maintenance commands as the Worker user.

```sh
lumiqot worker fetch-all
lumiqot worker push-all --dry-run
lumiqot worker push-all
```

`fetch-all` updates the GitHub tracking refs of managed repositories.
`push-all` publishes unpublished `main` commits recorded by Worker, and
`--dry-run` previews the candidates. Both commands print per-repository
results as JSON. They use `~/.config/lumiqot/worker.json` by default.
Use `--config FILE` for a separately configured Worker.

## Managed service endpoints

Run `lumiqot service manifest` to inspect the bundled `services.json`. Socket
paths are relative to the user manager's runtime directory. Use
`endpoint: worker.github-webhook` with
`auth: github-webhook`, a webhook secret file, and the event, repository ID, and
installation ID allowlists to forward verified deliveries to Worker. Gateway
returns HTTP 503 if Worker cannot accept a delivery. Worker reconciles with
GitHub during periodic polling.

## Package format 1

Assets are named `lumiqot-linux-v1.2.3-linux-amd64.tar.gz`,
`lumiqot-linux-v1.2.3-linux-arm64.tar.gz`, and
`lumiqot-linux-v1.2.3-SHA256SUMS`. The checksum file uses standard
`sha256sum` syntax. GitHub's HTTPS release channel is the trust root for the
archive and checksum assets.

The first entry in the tar.gz is a regular `manifest.json` with mode 0644.
All subsequent entries are the declared regular files at archive root-relative
paths, with no enclosing package directory. For example, the manifest structure
is:

```json
{
  "format": 1,
  "package": "lumiqot-linux",
  "version": "v1.2.3",
  "os": "linux",
  "arch": "amd64",
  "cli": "bin/lumiqot",
  "lifecycle": 2,
  "files": [
    {"path": "bin/lumiqot", "mode": 493, "sha256": "<64 lowercase hex characters>"}
  ]
}
```

The manifest tag and architecture must match the selected asset and host.
Paths use ASCII letters, digits, slash, dot, underscore, plus, at sign, and
hyphen. They must be canonical relative paths, at most 512 bytes, with distinct
names and no dot or parent traversal segments. File modes are JSON integers
420 (0644) or 493 (0755). `bin/lumiqot` is mandatory and executable, and its `version` command must
print the manifest tag. Manager
limits compressed downloads to 128 MiB, decompressed tar input to 512 MiB,
and the manifest to 1 MiB and fewer than 4096 listed files. It rejects
unlisted, missing, duplicate, or digest-mismatched entries, directories and
special entries such as symlinks, hard links and devices. Manager creates
parent directories and assigns permissions itself. Package owners, timestamps,
and extended attributes are ignored. Lifecycle protocol 2 is required by the matching Manager. The format has no install hooks.

## Service management and lifecycle protocol 2

Run these commands as the service user (`lumiqo`) in its systemd user
session. Librarian and Remote start automatically on first install. The defaults
apply whenever a service has no saved preference. Explicit preferences survive
updates.
Remote's MCP socket is private to the service user. Bash execution requires
systemd with cgroup v2 and passwordless sudo for that user. PDF extraction uses
`pdftotext` from `poppler-utils`. Stopping or updating Remote stops active jobs.

Worker and Gateway are disabled by default. Configure their credentials before
enabling them. The managed Gateway reads
`$HOME/.config/lumiqo-gateway/gateway.yaml`, which you can create using the
bundled Gateway's `init` command.

| Command | Default deadline | Effect |
| --- | --- | --- |
| `lumiqot service enable worker` | 60 seconds | Save the enabled preference, start and verify the Worker, and resume admission. |
| `lumiqot service disable worker` | 120 seconds | Save the disabled preference, drain in-flight work, and stop the Worker. |
| `lumiqot service status worker --json` | 8 seconds | Report Worker intent, actual state, and health. |
| `lumiqot service enable librarian` | 60 seconds | Save the enabled preference and wait for the Librarian process. |
| `lumiqot service disable librarian` | 120 seconds | Save the disabled preference and stop the Librarian. |
| `lumiqot service status librarian --json` | 8 seconds | Report Librarian intent, actual state, and health. |
| `lumiqot service enable remote` | 60 seconds | Save the enabled preference and wait for the Remote MCP socket. |
| `lumiqot service disable remote` | 120 seconds | Save the disabled preference and stop Remote and its jobs. |
| `lumiqot service status remote --json` | 8 seconds | Report Remote intent, actual state, and health. |
| `lumiqot service enable gateway` | 60 seconds | Save the enabled preference and wait for Gateway readiness. |
| `lumiqot service disable gateway` | 120 seconds | Save the disabled preference and stop the Gateway. |
| `lumiqot service status gateway --json` | 8 seconds | Report Gateway intent, actual state, and health. |
| `lumiqot lifecycle drain` | 900 seconds | Close Worker admission and wait for active jobs. Gateway drain returns immediately and leaves traffic flowing until stop. |
| `lumiqot lifecycle stop` | 120 seconds | Drain and temporarily stop managed services. |
| `lumiqot lifecycle start` | 60 seconds | Start and resume enabled services and converge disabled services to stopped. |
| `lumiqot lifecycle restart` | 960 seconds | Temporarily stop services, then converge to their saved preferences. If stopping fails, attempt convergence in a separate 60-second recovery window. |
| `lumiqot lifecycle status --json` | 8 seconds | Report aggregate and per-service status. |

Gateway discovers `remote.mcp` through the package manifest.
To publish Remote, create a bearer-authenticated route targeting `remote.mcp`.
The route grants clients the service user's shell and filesystem access.

Manage public routes with the Gateway CLI wrapper. Commands return JSON.
The secret file must already exist, contain the key, and be private to the
Gateway user.

```sh
lumiqot gateway route list
lumiqot gateway route add --path /mcp --auth bearer --endpoint remote.mcp --secret-file /absolute/private/mcp-key
lumiqot gateway route remove /mcp
```

For a local HTTP backend, use `--upstream http://127.0.0.1:9000` in place of
`--endpoint`. A GitHub webhook route uses `--auth github-webhook` and requires
`--event` and `--installation`. Repeat either flag to allow multiple values.
The route covers every repository in each allowed installation. Bearer routes can repeat `--secret-file` for key rotation.

The list includes saved and active routes and indicates whether they agree
when Gateway is running. Add and remove apply to a running Gateway or save
the validated configuration for the next start. Removal leaves secret files
in place. The wrapper uses the same configuration file as the Gateway user
service.

To issue named API keys for a new Bearer route, enable managed keys when
adding it. For an existing Bearer route, set `managed_api_keys: true` in
the Gateway YAML and reload before issuing keys.

```sh
lumiqot gateway route add --path /mcp --auth bearer --endpoint remote.mcp --managed-api-keys
lumiqot gateway api-key issue --name my-client --path /mcp
lumiqot gateway api-key issue --name global-client
lumiqot gateway api-key list
lumiqot gateway api-key delete --name my-client
```

Omit `--path` to issue a key for every Bearer route in this Gateway
instance, including routes that use secret files. Global keys have
an empty `path` in the list. GitHub webhook routes still require webhook
signatures.

Use `api_key.token` from the issue response as an `Authorization: Bearer`
credential. The token is displayed only at issuance. The list shows the
name, route, and UTC creation time. Deleting a key revokes it immediately
when Gateway is running.

Each service has a private preference file at
`$HOME/.local/state/lumiqot/services/<service>`. The CLI writes it atomically
as the service user. A missing file selects that service's documented default.
A read error or invalid value prevents automatic startup and appears in status.
The registered user unit checks this preference through the active CLI before
each start, including at boot and on automatic restart. Manager enables
lingering. The Worker control socket and temporary admission marker use the
systemd RuntimeDirectory, surviving automatic service restarts within a
session while clearing at explicit shutdown or reboot. Worker configuration
and job data live outside the distribution.

Mutations use the same `.update.lock` as Manager. Interactive commands wait
up to 20 minutes for the lock, then apply their `--timeout SECONDS` deadline.
If activation happened while a command waited, it dispatches through the new
CLI under the lock. Manager temporarily disarms unit startup during package
switches, then converges the active or recovered version. Preference changes
queued behind a transaction apply to the version that wins activation or
rollback. If a user operation acquires the lock first, a competing Manager
transaction reports the lock conflict and can be retried. If convergence fails or a drain times out after a preference is
saved, the preference remains in effect and a later start or reconciliation
retries convergence. The CLI never force-kills in-flight jobs. Status reads
are point-in-time observations during a transaction.

### Forward a hostname through Gateway

```sh
lumiqot gateway domain add --host app.example.net --upstream http://127.0.0.1:3000 --auth public
lumiqot gateway domain list
lumiqot gateway domain remove --host app.example.net
```

The first registration uses the hostname from Gateway's `public_url` for
its existing path routes. If that URL is unset, pass `--route-host HOST` with
the hostname or IP your path clients already use. Existing path routes
continue to answer on that host, including after the last domain is removed.
With `--auth public`, the upstream service handles application login.

For browser sign-in through Gateway, configure a dedicated `session_tls`
HTTPS listener and a certificate that covers the service hostname. Then use
`--auth session` in the domain registration and manage access with the
following commands. [Gateway setup and constraints](https://github.com/lumiqo/lumiqo-gateway#sign-in-to-a-web-service-with-a-one-time-link)

```sh
lumiqot gateway session issue --host app.example.net --path /viewer
lumiqot gateway session list
lumiqot gateway session revoke --id ID
```

Use a Gateway build that supports session domains with these commands.
Use `local` or `home-relay` connectivity. Configure
the public DNS, TLS, and ingress mapping separately. The ingress must preserve
the request's Host header.

### JSON status

`service status <service> --json` returns one service object. Lifecycle status
indexes the same objects by service ID.

- `desired` is `enabled`, `disabled`, or `unknown` when the preference cannot be read.
- `actual` is `running`, `stopped`, `draining`, `failed`, or `partial` during a systemd transition.
- `health` is `healthy`, `unhealthy`, `not_applicable` when stopped, or `unknown` when health cannot be determined. Running health checks local readiness and the executable paired with the active CLI.
- `converged` compares intent with actual state independently of process health.
- `load`, `systemd`, and `boot_enabled` describe the unit. `ready` reports service readiness. For Worker, `draining` and `active` report admission state and the active job count. `error` is included when a probe fails.

Lifecycle status adds an aggregate `state` of `healthy`, `disabled`,
`draining`, `stopped`, `failed`, or `partial`. Its `converged` means all
services match their preferences. Aggregate `ready` means all enabled
services are healthy and set up for boot and all disabled services are stopped.
An entirely disabled installation has `state: "disabled"` and `ready: true`.
Exit codes are 0 for success (including status reports containing probe
errors), 1 for operational failure, 2 for invalid arguments, and 124 for a
mutation deadline. See the Worker journal with
`journalctl --user -u lumiqot-worker.service`.

### Release and verification

Use a Worker commit that implements `-control-socket` and `-drain-marker`
and a Gateway commit that implements `drain` when packaging either architecture. Publish a Manager with protocol 2
support before using the new package with WinApp. Use matching releases on a
fresh WSL installation. The package manifest still uses archive format 1.

Run `go test ./...` for contract tests. Set `LUMIQOT_TEST_SYSTEMD=1` in a
running Linux user systemd session to also exercise the bundled startup
condition on a disposable unit.
