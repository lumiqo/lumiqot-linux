# Lumiqot Linux distribution

Build the Linux CLI with the bundled Worker, Worker MCP, Remote, Host, Gateway, Closed CLI, Isolator CLI, Runner CLI, Tool Proxy, Agent Plugin Composer (`apc`), kakiko, adopt, forkwork, Linkdex, Artifactdex, Taskdex, Testdex, Sessiondex, Issuedex, ghm, agent-trail, Web Studio (the browser build of `lumiqot-desktop`), the notification server and phone Inbox (`lumiqot-notify`), and the Workflow SDK's
`workflow-results-check` agent tool.
Each dependency can be built from an explicit Git commit.
The release contains binaries and dependency licenses.

```sh
go test ./...
scripts/package.sh v1.2.3 /path/to/worker WORKER_COMMIT \
    /path/to/gateway GATEWAY_COMMIT \
    /path/to/remote REMOTE_COMMIT /path/to/closed CLOSED_COMMIT \
    /path/to/isolator ISOLATOR_COMMIT /path/to/linkdex LINKDEX_COMMIT \
    /path/to/lumiqot-workflow-sdk-python WORKFLOW_SDK_COMMIT \
    /path/to/lumiqot-host HOST_COMMIT \
    /path/to/taskdex TASKDEX_COMMIT /path/to/sessiondex SESSIONDEX_COMMIT \
    /path/to/issuedex ISSUEDEX_COMMIT \
    /path/to/lumiqo-ghm GHM_COMMIT \
    /path/to/agent-trail AGENT_TRAIL_COMMIT \
    /path/to/artifactdex ARTIFACTDEX_COMMIT \
    /path/to/lumiqo-runner RUNNER_COMMIT \
    /path/to/testdex TESTDEX_COMMIT \
    /path/to/diffdex DIFFDEX_COMMIT \
    /path/to/lumiqot-desktop DESKTOP_COMMIT \
    /path/to/lumiqo-ops OPS_COMMIT
```

Packaging does not check that the selected sources are compatible with each
other. Use compatible sources, also when overriding the defaults. Before
publishing a release, run `scripts/check-package.sh` on the archive for the
build machine's architecture. `LUMIQOT_PACKAGE_ARCHES=amd64` builds only that
architecture. To exercise
the Taskdex upgrade test, set `LUMIQOT_TEST_TASKDEX_OLD` and
`LUMIQOT_TEST_TASKDEX_NEW` to absolute paths to executables built from the
older revision (`9a45fe54`) and the selected source before running `go test ./...`.

Web Studio comes from `lumiqot-desktop`, a private repository. The pair is the last two
arguments (`DESKTOP_REPO DESKTOP_COMMIT`, after the optional Diffdex pair); omitted, the build uses `HEAD`
of a `lumiqot-desktop` checkout beside `linkdex`. The build runs `npm ci` and `npm run bundle:web` in
that checkout's snapshot and ships only the output under `libexec/lumiqot/studio/` (`server.cjs` and
`public/`), so no source of `lumiqot-desktop` is committed here or packaged. Source maps are
removed from the output. `licenses/studio/` holds the licenses of the npm packages bundled into
`server.cjs`, and `public/THIRD-PARTY-LICENSES.md` those of the browser bundle. The output is plain
JavaScript, built once for both architectures; it runs on the Node.js of the Manager's environment.

lumiqo-ops (proposals from failed Tasks) is also a private repository. The optional
last pair `OPS_REPO OPS_COMMIT` (after the Desktop pair), or a `lumiqo-ops` checkout next to
`linkdex`, adds `libexec/lumiqot/lumiqo-ops` with its licenses. Without a checkout the build
succeeds and the release has no ops hooks or timer.

Build on Linux with Go 1.27 or newer, Python 3.11 or newer (only for the
archive step), Git, and tar. Taskdex, Testdex, Issuedex and Diffdex are built from
the given revisions as static Go binaries, like the other Go CLIs, and need no
Python or PyYAML at run time.
Use a Host commit with Unix socket support.
Trailing pairs after the Workflow SDK can be omitted. The build then uses HEAD of the
corresponding local checkout beside `linkdex` (for Host, beside the Workflow SDK) without
fetching it, so update those checkouts first. Pass an explicit commit for
reproducible releases. `apc`, which builds the Agent Plugin images of Worker profiles,
comes from `agent-plugin-composer` beside `linkdex` at HEAD; set `LUMIQOT_APC_REPO`
and `LUMIQOT_APC_REF` to choose another checkout or commit. `kakiko` ([lumiqo/kakiko](https://github.com/lumiqo/kakiko)) comes from a `kakiko` checkout beside `linkdex` at HEAD (a commit with the post/search MCP tools and a working `kakiko mcp --author NAME --tag TAG`, with repeatable preset tags); set `LUMIQOT_KAKIKO_REPO` and `LUMIQOT_KAKIKO_REF` to override.
The package builds `adopt` from HEAD of the `adopt` checkout beside `linkdex`.
Set `LUMIQOT_ADOPT_REPO` and `LUMIQOT_ADOPT_REF` to override the checkout and revision.
`lumiqot-notify` comes from HEAD of its checkout beside `linkdex` in the same way; `LUMIQOT_NOTIFY_REPO`
and `LUMIQOT_NOTIFY_REF` override it. Its pages are built once with npm and embedded in the binary.
Use Sessiondex `891a0fadb350f31536333dee9239d845640a4144` or a later compatible commit with `serve` and `/health`. The gh/gt launchers and git hooks come from [agent-trail](https://github.com/lumiqo/agent-trail).
The script archives the dependency commits, builds for Linux amd64 and arm64,
and generates two tarballs and a shared SHA256SUMS asset in `dist/`. Publish all
three assets together in the stable GitHub release for that exact tag. Manager installs the archive and owns
the active symlink. The Worker source also provides `lumiqo-worker-mcp`, a static stdio relay installed beside Worker under `libexec/lumiqot/`. Pi and Claude use it to reach the Worker MCP Unix socket. Run the bundled Gateway with
`lumiqot gateway`. Gateway configuration is prepared separately from package installation.

When selecting a Host revision with thumbnail support, build with Node.js 24 and npm
and allow access to the locked npm dependencies. The archive includes the renderer
under `libexec/lumiqot/thumbnails`. Provision Node.js, FFmpeg, poppler-utils, Blender
and the matching Chromium headless shell separately on the target as described in
the Host README.

## Install on a dedicated Ubuntu machine (`install.sh`)

`install.sh` installs Lumiqot on a plain Ubuntu 24.04 machine (bare metal or a
VM, amd64 or arm64). The machine should be dedicated to Lumiqot. The installer creates a
`lumiqo` user with passwordless sudo (full root access) and installs Docker Engine, the
Manager, the Lumiqot services and their tools. It is not for the managed WSL and Lima
environments (`/etc/lumiqo/winapp-managed`, `/etc/lumiqo/desktop-managed`), where it
refuses to run.

Until releases ship Gateway, install from a development bundle, which holds the Manager,
the Linux package for both architectures, `install.sh` and `SHA256SUMS` (see
`deploy/build-bundle` in the `lumiqot-project+local` companion). Copy the bundle directory
to the machine and run:

```sh
sudo ./install.sh --check  --bundle ./bundle       # checks only
sudo ./install.sh --bundle ./bundle                # install or update, after a confirmation
sudo ./install.sh --bundle ./bundle --yes --authorized-key ~/key.pub
```

| Option | Meaning |
| --- | --- |
| `--bundle DIR` | Install from a development bundle. |
| `--source release` | Install the published release. Not supported yet; it reports an error. |
| `--check` | Run all checks and change nothing. |
| `--yes` | Skip the confirmation (and accept the default SSH key choice below). |
| `--authorized-key FILE` | Add the public keys in `FILE` to `~lumiqo/.ssh/authorized_keys`. |

**Checks.** Before anything changes, the installer lists every problem at once and exits
with status 1: not root, a managed or WSL environment, not Ubuntu 24.04, no systemd, an
unsupported architecture, less than 15 GiB free, no outbound access (apt mirror, GitHub, npm,
Docker and Node.js hosts on port 443), a conflicting Docker (`docker.io`, `docker-compose`,
`podman-docker`, Ubuntu `containerd`/`runc`, Snap Docker, Docker Desktop), or a bundle file whose
SHA-256 differs from `SHA256SUMS`. Remove the conflicting Docker first, for example with
`sudo apt-get remove docker.io` and reboot.

**Steps.** After the confirmation the installer logs to `/var/log/lumiqot-install.log`,
installs `ca-certificates`, `curl` and `sudo`, creates the user, installs the Manager under
`/opt/lumiqo/manager`, runs `lumiqo-manager reconcile --apply --environment-only`,
installs the package with `lumiqo-manager install --archive-version ... --archive-sha256 ...`,
initializes Gateway with its bundled routes, and shows the service state and the next steps.
It does not install the Updater, so the build is never replaced by a release. No port is
opened for the LAN: Gateway listens on the loopback interface only, and SSH is installed only
when you give it keys.

**Run it again.** Every step is repeatable. If the command fails or is interrupted, run it
again with the same arguments to continue. With a newer bundle it updates the installation. An
already installed identical bundle is not reinstalled.

**SSH.** With `--authorized-key FILE`, the keys in `FILE` (public keys only) are added to the
`lumiqo` user; existing keys are never removed, and `openssh-server` is installed if it is
missing. Without the option, the installer offers the `authorized_keys` of the user who ran
`sudo`; `--yes` accepts that offer.

**Web Studio.** The installer ends with the command that opens Web Studio from your computer, with the
real UID and host name of the machine, for example

```sh
ssh -N -L 8080:/run/user/1000/lumiqot-studio/local.sock lumiqo@my-host
# then open http://localhost:8080/pwa/studio/
```

Keep the `ssh` command running and open the URL in a browser on your computer. Web Studio runs as the
`studio` service next to Host and does not depend on Gateway, so it opens with Gateway stopped, and it
starts again after a reboot. Show the instructions again at any time with `lumiqot studio` (options:
`--host NAME` for the name or address you reach the machine by, `--port PORT` for the local port,
`--user NAME`). The forward only reaches the private `local.sock`; see
[WEB.md](https://github.com/lumiqo/lumiqot-desktop/blob/main/WEB.md) for what it allows.

## Docker closed network

The Linux package installs the standalone `lumiqot-closed` executable under
`libexec/lumiqot/`. Run it through `lumiqot closed`. Installing or updating
the package does not provision Docker networks or start Squid.

```sh
lumiqot closed setup --network example-closed                 # internal network
lumiqot closed setup --network example-closed --proxy         # initialize allowlist
# Edit ${XDG_CONFIG_HOME:-$HOME/.config}/lumiqot/closed/example-closed/allowlist.txt
lumiqot closed start --network example-closed
lumiqot closed status --network example-closed
lumiqot closed stop --network example-closed
```

Use Docker Engine and, for Squid, Docker Compose v2.33.1 or later. Containers
attached to the internal network can use the proxy at
`http://lumiqot-squid:3128`. The allowlist starts empty and accepts hostnames
or leading-dot domains such as `.example.com` for a domain and its subdomains.
Run `start` again after saving the file to apply changes. Stopping Squid
preserves the allowlist and internal network.

## Git identity

Commits use the `user.name` and `user.email` that Git has configured at
commit time, so later Git configuration changes apply. Git's regular config
precedence applies, including repository-local settings, and Git keeps the
original author on cherry-pick, rebase, and amend. Lumiqot has no identity
setting of its own. Change the identity with `git config`.

On initial install and updates, package activation adds any missing
`user.name` and `user.email` to the managed user's Git global config as
`lumiqo <lumiqo@localhost.invalid>`, at the start of
`${XDG_CONFIG_HOME:-~/.config}/git/config`. An existing effective system or
global entry is preserved, including an explicit blank. Repository-local
settings and conditional user includes keep their precedence.

Worker runs Git without the user’s configuration. For each new commit,
it reads `user.name` and `user.email` from the user’s Git config, and
an unset value falls back to the default above. Workflow publication retries
reuse the identity saved with the original creation intent. Unfinished
registrations from older versions can recreate their original commit with the
original Workflow identity. Commits created in Gitea's web UI use Gitea's
identity rules. The GitHub CLI/App and Gitea account settings govern
authentication independently.

## Git LFS

On installation and updates, Manager provisions the Ubuntu `git-lfs` package.
Activation does not verify it. The system
binary is available to direct Git commands in standard login shells, Remote
Bash, and managed AI sessions. Worker-managed repositories use the standard
PATH-based Git LFS filters. [Filter migration and standalone Worker fallback](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/GITEA.md#gt-と通常の-git)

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

Package activation installs one instruction template per agent entry point
in `~/.config/lumiqot/` and `~/.codex/AGENTS-Lumiqot-README.md` if they are
missing:

| Template | Rendered to | Read by |
| --- | --- | --- |
| `CODEX-template.md` | `~/.codex/AGENTS.md` | Codex CLI and Worker `codex` Profiles |
| `PI-template.md` | `~/.pi/agent/AGENTS.md` (or `$PI_CODING_AGENT_DIR/AGENTS.md`) | Pi and Worker `pi` Profiles on the host |
| `CLAUDE-template.md` | `~/.claude/CLAUDE.md` (or `$CLAUDE_CONFIG_DIR/CLAUDE.md`) | Claude Code |
| `REPOS-template.md` | `~/repos/AGENTS.md` and `~/repos/CLAUDE.md` (the Worker `human_path`) | Agents started under `~/repos`, not Worker jobs |
| `WELCOME-template.md` | Rendered by Lumiqo Remote on each `connect` | MCP clients |

A status refresh renders the Codex, Pi and Claude Code templates. Each
generated file starts with a comment naming its template. Lumiqot replaces
`~/.codex/AGENTS.md` unconditionally, but leaves a Pi or Claude Code file
without that comment in place and reports it in `agentsError`; move the file
away to enable generated instructions. Lumiqot replaces templates that begin
with the `LUMIQOT-AUTO-UPDATE` comment with the bundled version. Remove that
line before editing a template. An older `AGENTS-template.md` is renamed to
`CODEX-template.md` when customized and removed otherwise.

Templates can use the decoded status JSON, including `.schemaVersion`,
`.collectedAt`, `.components.githubCli.value`, `.components.gateway.value`
and `.components.workerSettings.value.profiles`, plus `.home`. Each Profile
is keyed by its issue label and reports `harness`, `provider`, `model`,
`effort`, `concurrency`, `timeout`, `runtime`, `network`, `gpu` and the
optional `description`, plus `quotaProvider` for Profiles whose usage the
Worker measures. `.components.workerQuota.value` maps each such provider to
the Worker's last successful reading from `state_dir/quota.json`:
`observedAt` and `windows` with `label` (such as `5-hour`),
`remainingPercent` rounded to 5% and `resetsAt`. `workerQuota` is not
reported in `changedComponents`.

`lumiqot status --quota` prints the latest Worker reading as JSON in the same
format as `.components.workerQuota.value` without updating the cache or agent
instructions. Missing settings or readings produce `{}`. Invalid records
return an error.

Scripts that previously used `--quota` to refresh the cache should switch to
`lumiqot status --refresh-quota`. It runs silently on success, re-reads this
record into the cached `~/.cache/lumiqot/status.json` and re-renders the agent
instructions when it changes. Starting the Worker enables the user timer
`lumiqot-quota-refresh.timer`, which runs it every 15 minutes. The bundled
Repositories and Remote welcome templates list Profiles with a description as
delegation targets, with their remaining usage when known, and name the others
only by label. The Codex, Pi and Claude Code templates leave them out because
Worker jobs read those instructions.
Template errors are reported in `agentsError` and leave the previous output
in place; the other entry points still render.

Write your own instructions in two plain Markdown files, which package
activation creates empty and never replaces. They are inserted verbatim, not
executed as templates, and a missing file counts as empty:

- `~/.config/lumiqot/USER.md` applies everywhere, including Worker jobs. The
  bundled Codex, Pi and Claude Code templates end with
  `{{- with .userInstructions }}`; add the same block to a customized template
  to keep it.
- `~/.config/lumiqot/REPOS-USER.md` applies only to agents started under the
  human clone root (`human_path` in `worker.json`, default `~/repos`), such as
  a policy to merge to `main` and push without a pull request. Worker jobs run
  outside that directory and do not read it. `REPOS-template.md` inserts it
  with `{{ .reposUserInstructions }}`.

A status refresh renders `REPOS-template.md` to `<human_path>/AGENTS.md` when
that directory exists. Pi reads it as a parent context file. Lumiqot also
writes `<human_path>/CLAUDE.md`, which imports it with `@AGENTS.md`, and the
marker `<human_path>/.lumiqot-root`, and adds
`project_root_markers = [".lumiqot-root"]` to `~/.codex/config.toml` so Codex
reads AGENTS.md files from that root down. With this setting Codex no longer
stops at a `.git` directory, so a subdirectory of a repository outside the
human clone root reads only its own AGENTS.md. An existing
`project_root_markers` with another value, or a `CLAUDE.md` or `AGENTS.md`
there without the generated comment, is left unchanged and reported in
`agentsError`.

The Remote welcome template receives the same status JSON plus
`.environment` and `.skills`, and the `skillText` and
`skillPath` functions. Remote returns an empty welcome when the template is
missing or fails to render.

Package activation also installs `~/.config/lumiqot/ENVIRONMENT-template.md`.
It uses the same first-line `LUMIQOT-AUTO-UPDATE` comment: leave the comment
to receive new bundled defaults, or remove the entire first line before
customizing it. A status refresh renders this Go `text/template` to
`~/.local/share/lumiqot/docs/ENVIRONMENT.md`. The template receives the same
status JSON as AGENTS, plus `.home`. The
`.components.environment.value` object contains `versions` (a map of shared
tool names to version strings),
`managedBin` (Manager's command directory),
`commands` (common commands such as `git`, `gh`, `docker` and `jq`, each with
its `name` and PATH-resolved `path`, empty when not found), `languages`, and
`policy`. `aptPackages` (installed package names and versions, one per line) is
deprecated: the default template no longer renders it, and it remains only for
customized templates and will be removed in a later release. Each language reports its ID, name, executable, version, detected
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

## Local Lumiqot documentation

Package activation renders every file under [skills/lumiqot-docs](skills/lumiqot-docs/SKILL.md),
including `SKILL.md`, using the managed user's Worker configuration. The generated
skill is stored at `~/.local/share/lumiqot/skills/lumiqot-docs` and registered
under `~/.agents/skills/lumiqot-docs`. The [Worker manual](skills/lumiqot-docs/references/worker.md)
covers issue submission, progress, and `/ai` directives; other references cover
Python workflows, artifacts, JetStream, and [event hooks](skills/lumiqot-docs/references/hooks.md).
`lumiqot issue status --all --json` returns a Worker snapshot. Use `lumiqot issue status --watch --jsonl` to [subscribe to changes](skills/lumiqot-docs/references/hooks.md#read-worker-issue-status).

`lumiqot issue wait` and `lumiqot issue create --wait` block until Worker finishes an issue turn; run them as background commands (see [Wait for an issue turn](skills/lumiqot-docs/references/hooks.md#wait-for-an-issue-turn)).

[skills/lumiqot-agent-builder](skills/lumiqot-agent-builder/SKILL.md) guides agents through creating a Worker agent: finding existing Agent Plugins, building one with `apc`, trying it locally and registering its Profile. It is linked from the package as is, without rendering.

All files are Go text templates, including files without substitutions. The
available fields are `.Home` and `.Worker` (`Discovery`, `Repositories`,
`GiteaEnabled`, `GiteaURL`, `PersistentLocal`).
Only these allowlisted settings are exposed; credentials are not template data.
Add files under this directory to include them automatically, preserving paths.
AGENTS and ENVIRONMENT retain their separate template mechanisms.

`lumiqot status` regenerates the documentation, including after settings
changes. Activation and rollback render the active package's templates. A failed
render preserves the previous complete generation; status reports `docsError`.
A fresh installation without Worker configuration defers documentation
registration until settings are available and status is refreshed.
Unchanged output is not rewritten, and removed source files disappear from the
next generation. Generated documentation is replaced automatically; edit the
repository templates to make lasting changes. The former `lumiqot-workflow`
skill is replaced by `lumiqot-docs`; the old standalone
`~/.local/share/lumiqot/docs/WORKER.md` is no longer maintained.

## Global Shortcut Registry

Shortcuts share one ID namespace across all resource types for the managed
Linux user. IDs contain at least two ASCII letters or digits. IDs and
letter-only prefixes are normalized to lowercase. An automatic ID appends
the next positive integer after the largest numeric suffix already used for
that prefix, including retired IDs. The first suffix is 1.

```sh
lumiqot shortcut register --prefix w --type workspace --target /path/to/workspace
lumiqot shortcut register --id pd --type workspace --target /path/to/workspace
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
`lumiqot shortcut`. Keep the adjacent `shortcuts.yaml.lock` in place while
the CLI is in use. Back up the complete YAML file, including retired entries.
When restoring, use a snapshot that includes every registration and retirement
that has already occurred. Losing those records can make old IDs reusable.

## Script workflows

Run the CLI as the trusted Lumiqot runtime user on a host with bundled
Worker, managed Gitea and Persistent Local enabled, Manager-provisioned NATS
with the `LUMIQO_EVENTS` stream, `uv`, and systemd with noninteractive sudo access. The
Workflow SDK uses Worker-managed `gt` authentication. Update pinned SDK
dependencies before installing workflows on a fresh host. Existing hosts retain
their earlier Worker-managed tea login for older SDK builds. The SDK validates
published Git Artifacts in Python and needs no external CLI. Install runs dependency builds and Python with the
runtime user's permissions. Keep credentials out of scripts and dependency URLs.

Use the [Map/Reduce script](https://github.com/lumiqo/lumiqot-workflow-sdk-python/blob/main/examples/workflow.py).
Its PEP 723 dependency uses the SDK's Git distribution. You can pin the SDK
commit in the dependency URL. The installer locks resolved dependencies.

```sh
lumiqot workflow install < workflow.py > installed.json   # register or update only
lumiqot workflow submit [--input JSON] < workflow.py       # install or update, then run
# {"workflow":"NAME","revision":1,"commit_sha":"...","run_id":"run-1","state":"submitted"}
```

`submit` saves the script in its managed Git repository, resolves and locks
dependencies, registers or updates the workflow and immediately queues a
direct run, without a root Issue. It prints the workflow name, revision and
durable run ID as JSON. The run input defaults to JSON `null`; `--input JSON`
sets it explicitly (stdin carries the script). If installation or update fails,
no run starts and the previous registration stays usable.

The input is one UTF-8 Python script, up to 1 MiB, with two TOML comment
blocks. The PEP 723 `script` block specifies `requires-python` and
`dependencies`. The `lumiqot` block accepts these fields.

| Field | Value |
| --- | --- |
| `name` | 2–63 lowercase ASCII letters, digits or hyphens, starting with a letter or digit |
| `description` | Optional single-line description |
| `repositories` | Optional Worker identifiers in `owner/repo` (GitHub) or `owner.gitea/repo` (Internal Gitea) form. Existing repos become read-only workspace members on `main`, with aliases `related-1`, `related-2`, etc. An alias matching the primary name gets a `-repo` suffix. Worker resolves these repos and verifies access when it prepares the Issue workspace. |
| `write_repositories` | Optional identifiers in the same syntax as `repositories`, becoming writable (`access: write`) workspace members on `main`. Aliases continue after `repositories` (`related-N`). List a repo in only one array: a repo repeated within or across arrays (case-insensitively) is rejected. `repositories` and `write_repositories` together allow at most 16 repos. Worker publishes changes to writable members as for any Issue. |

The installer validates metadata, resolves dependencies with the shared uv
cache and initializes a private `workflow/NAME` repository on `main`. The
initial commit contains the submitted script, the common
`.lumiqo/artifacts/workflow-results.yaml` definition, and a workspace v2
manifest when related repositories are configured. Worker prepares the
`codex` label and the `+local` repository.

Call the script's `@workflow` entry point from the Python main block. The
SDK configures the registered Gitea identity, SQLite state and durable
JetStream consumer. The service uses the same NATS credentials file as
Worker, including an explicit `nats.credentials_file` override. Install
returns one JSON object on stdout after SDK readiness. Stage timings go
to stderr and program logs go to the unit journal.

### Run, list, inspect

`install` registers or updates without running; `run` queues a run of the saved
workflow. Start a run with one JSON value on stdin:

```sh
lumiqot workflow run NAME < input.json
# {"workflow":"NAME","revision":1,"commit_sha":"...","run_id":"run-1","state":"submitted"}
```

The command records the run durably in the workflow's SQLite ledger and
returns without waiting. The service starts it and passes the JSON value
unchanged to the `@workflow` function. No root Issue or root AI task is
created; a script that wants AI preprocessing calls `agent()` itself, and a
script without `agent()` calls just runs. Every run has its own ID, input,
state, child Issues and result, so several runs of one workflow are
independent. Restart and replay reuse each run's saved calls and never
duplicate child Issues. Child Issues still get per-agent profile labels,
artifacts and the configured writable related repositories.

```sh
lumiqot workflow list [--json]                    # installed workflows and service state
lumiqot workflow history [--workflow NAME] [--active | --state STATE ...] [--limit N] [--json]
lumiqot workflow status NAME [--run ID] [--json]  # latest run, or one run
lumiqot workflow trace NAME --run ID [--json]
lumiqot workflow logs NAME [--run ID] [--lines N] # service journal, optionally one run
lumiqot workflow force-stop NAME (--run ID | --all) [--children] [--reason TEXT] [--json]
```

`history` reads a separate read-only SQLite snapshot for each workflow without
starting scripts or services. By default it lists every run, newest creation
first, with missing dates last. Ties use workflow ID and run ID. Repeat
`--state` to match any listed state, or use `--active` for submitted, running,
blocked and cancelling. A positive `--limit` applies after filtering and sorting
across workflows. Text times are UTC. Duration includes time spent blocked.

`history --json` returns schema version 1 in `schema_version`, a Unix timestamp
in seconds in `generated_at`, and `runs`, `complete`, `errors` and `global_error`.
Identify each run by the pair (`workflow_id`, `run_id`). Each row includes
`workflow`, `state`, `revision`, `created_at`, `started_at`, `finished_at`,
`blocked_issue`, `legacy` (root Issue runs) and `children_by_state`.
Timestamps use Unix seconds. Missing timestamps, revisions and blocking Issue
numbers are null. Child counts are an object keyed by state, empty for zero
children and null when unavailable (shown as `?` in text).

Exit 0 means the requested query succeeded, including empty results. On exit 1,
parse stdout even on failure. Successful rows remain available, `complete` is
false, and `errors` maps affected workflow names to objects with `code` and
`message`. A failure to enumerate workflows sets `global_error` instead.
Keep previous snapshots for failed workflows. Invalid arguments exit 2.

`status --json` returns `run` (state `submitted`, `running`, `blocked`,
`cancelling`, `completed`, `cancelled` or `failed`, plus `input`, `result`, `error`, and `children` with
each known child Issue's number, profile and state) and `runs`, a summary of
all runs. Workflows decide their calls dynamically, so there is no fixed
total; `children` lists only the tasks created so far. `blocked` means a
child Issue failed and the run resumes when Worker recovers it.

`force-stop` is the emergency stop for a run (`--run ID`) or for every
unfinished run (`--all`). It records the request durably in the workflow's
SQLite ledger and wakes the service through a socket in the state directory.
The service then cancels the run's Python task and marks the run `cancelled`;
a restart never resumes it. The run shows as `cancelling` until the service
applies the request, which also happens on the next start if the service is
stopped. Child Issue requests not yet sent are dropped (`cancelled` in
`children`). Child Issues that are already running keep running unless
`--children` is given: then the service posts `/ai stop` (with the optional
single-line `--reason`) to every unfinished child Issue, including one whose
uncertain creation is confirmed later, and `children[].stop` reports
`pending` or `sent`. An `evaluate` or `promote` call already accepted by the
Worker finishes there. Runs that already finished are reported and left
unchanged. A script that ignores task cancellation is still recorded as
cancelled, but stop or restart its service to end the code itself.

Worker provides `$LUMIQO_ARTIFACT_DIR` for each child Issue. A verified
`results/<issue_number>/results.jsonl` in the companion repository becomes
that task's result. The install response identifies the Gitea instance,
repository, initial `commit_sha`, `workflow_id`, `artifact_repository` and
systemd `unit`. Its `root_issue` object is deprecated and only needed by
legacy root-Issue runs.

Compatibility: a workflow's SDK is locked at install time, so a script
installed before this change keeps the previous behavior and does not
support `run`, `status` or per-run logs until you install or submit a changed
script under the same name. After the upgraded SDK first opens an existing database, root Issues
created earlier still start runs, which finish normally and appear in
`status` as `issue-N`; root Issues created after that point are ignored.
Existing child Issues, results and state are kept.

### Retry, restart and uninstall

- The first valid request creates the workflow. Repeat the same input to
  recover from a failure or obtain the result again. The installer verifies
  saved repository identity and will only publish the initial commit to an
  empty repository it created. A retired (uninstalled) name cannot be reused.
- Installing or submitting a different script under an existing name updates
  that workflow in place. The repository, service, history, artifacts and run
  records are reused. Changed source or dependency lock becomes the next
  revision, committed on top of `main` (together with `workflow.py.lock` and the
  workspace manifest); identical content creates no commit. Each run records its
  revision, source digest and lock digest. While any run is `submitted`,
  `running` or `blocked`, an update that would change the revision is rejected
  with a list of those runs; resubmitting the identical revision is allowed.
  Updates and run admission are serialized per workflow. A failed update
  (resolution, Git, dependency install or service restart) restores the previous
  program and registration, and `submit` starts no run. Simultaneous execution of
  several revisions is not supported yet. Workflows whose SDK predates direct runs
  are upgraded by their first update.
- A failed dependency resolution or readiness check returns a nonzero
  status. For a readiness failure, inspect
  `lumiqot workflow logs NAME` (or `journalctl -u lumiqot-workflow-script-NAME.service`). Repeat the same install
  after resolving the cause. Repository creation and publication are
  resumed from the saved intent and an initial failed start is stopped.
- systemd starts successful registrations at boot and restarts exited
  processes. The durable name and the SQLite database stay fixed across
  restarts. `sudo systemctl restart lumiqot-workflow-script-NAME.service`
  waits for the next readiness signal.
- `lumiqot workflow uninstall NAME` stops, disables and removes the owned
  unit and retires the name. Uninstall can be repeated. Source repositories,
  Issues, `+local` artifacts, JetStream consumers and the local registration
  and state under `~/.local/share/lumiqot/script-workflows` are retained.
  Registrations from earlier versions remain on disk and their units
  continue to be managed through systemd. Use a fresh name to install the
  v2 script.

## Worker maintenance

Package activation registers bundled skills under `~/.agents/skills` through
links to the active package, with `lumiqot-docs` linked to its rendered
user-local generation. `lumiqot-docs` includes [Worker troubleshooting](skills/lumiqot-docs/references/worker-diagnose.md) and [Gateway publication](skills/lumiqot-docs/references/gateway-publish.md). Consult the relevant manual as needed.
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
paths are relative to the user manager's runtime directory. Gateway forwards
GitHub webhook deliveries on the fixed path `/hooks/github` to the Worker socket.
When building this CLI, select a Gateway revision with fixed webhook routing.
The registration command saves Worker verification settings.
Worker verifies deliveries using `~/.config/lumiqot/github-webhook.json` and
reconciles with GitHub during periodic polling. [Worker setup and migration](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/WEBHOOKS.md)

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

## Live Worker profiles

Run these commands as the service user while Worker is running. Configure
provider credentials first. Adding or enabling a profile can immediately pick
up existing open issues with exactly one matching enabled label.

```sh
lumiqot profile list
echo '{"harness":"codex"}' | lumiqot profile add coding
echo '{"harness":"codex","concurrency":2,"timeout":"45m"}' | lumiqot profile update coding
lumiqot profile disable coding
lumiqot profile enable coding
lumiqot profile remove coding
```

A docker profile can run an Agent Plugin image built with `apc` instead of an
`image`, for example `{"harness":"claude","runtime":"docker","plugin":{"image":"apc/github.com/lumiqo/callform-blender:…"}}`.
Managed startup links `apc` into `~/.local/bin` (also available as
`lumiqot apc`). Worker pins the image ID. When the plugin asks for directories in your home
directory, Worker lists them and refuses the change; trust the plugin, then
repeat the command with `--approve`, for example
`lumiqot profile update --approve claude-blender < profile.json`.

`lumiqot profile status --json` prints Worker's per-Profile `running` job count,
`active` and `inactive_reason`. `lumiqot profile validate NAME < profile.json`
runs the checks of add/update (including plugin inspection and approval) without
saving. When a plugin needs approval, `add`, `update` and `validate` print
Worker's `{"error":"needs_approval","image":…,"id":…,"mounts":[…],"message":…}`
object on stderr and exit with status 3, so a caller can ask the user and rerun
with `--approve`. Other refusals are plain errors with status 1.

## Agent Plugins

`lumiqot apc` remains a passthrough to the bundled `apc`. `lumiqot plugin` adds
what a UI needs:

```sh
lumiqot plugin list --json                  # apc list --json --host plus Worker usage
lumiqot plugin install [--version REF] [--update] github.com/owner/repo
lumiqot plugin status [--json]              # idle|running|succeeded|failed|cancelled
lumiqot plugin cancel
lumiqot plugin inspect [--version REF] github.com/owner/repo --json
lumiqot plugin remove [--dry-run] [--force] [--keep-latest] IMAGE|ID|IDENTITY --json
```

`list` adds `profiles` and `issues` (from Worker's `GET /plugins`) to each image,
and `usageKnown`, which is `false` when Worker is unreachable or reports Issues
whose image it cannot determine; empty lists then do not mean unused.
`install` runs `apc install --json` in a transient user service
(`lumiqot-plugin-install.service`), so it keeps running when the caller
disconnects; one installation runs at a time. `status` reports the state, the
last 50 lines of apc's stderr as `log`, `status` (latest line or error) and the
final `apc install --json` object as `result`. A job whose service vanished is
reported as `failed`. `cancel` stops the service with apc and its children.
`remove` refuses images that Worker reports in use and prints
`{"error":"plugin_in_use","message":…,"images":[{image,id,profiles,issues}]}` on stderr with
exit status 4. It also refuses (`worker_unreachable`, `usage_unknown`, same
status) when Worker cannot say what is in use, unless `--force` is given. On
success it prints `apc remove --json` output.

### Agent Plugins in Board Chat

`lumiqot plugin chat list --json` lists compatible local images from `apc list`.
Installing an image in `apc` is sufficient for Chat, including read/write access
to the home directories declared by the plugin. Install only plugins you trust.
Chat does not store separate approvals or change Worker Profile approval rules.
At launch, the exact image ID must still be installed in `apc`; protected mount
paths and symlinks are rejected.

Chat launches Pi with the bundled `lumiqot-ai:latest` tools image (`linux/amd64`),
mounts the selected directory below home, and makes the plugin's skills, commands,
and MCP configuration available. Servers that cannot start there (the sse
transport, `${PLUGIN_DATA}`) are left out with a warning. `lumiqo-isolator`
interprets the image, mounts its directories, and copies only the selected
provider's Pi credentials and models into temporary state. OAuth refresh happens on the host;
the refresh token is not passed into the container. The session uses the same
provider and image on reopen. A container ends after 30
minutes without use, even while a view is open, and after 12 hours at the latest;
reopening continues the session. A local model
endpoint must be reachable from the container (for example, via
`host.docker.internal` when configured to listen on a reachable address).

### Agent Profiles in Board Chat

`lumiqot profile chat list --json` lists the Profiles whose environment a chat can
use: active ones with harness `pi` and runtime `docker`. A chat takes the
provider, model, effort, network, image or plugin, GPU access and GPU memory
requirement of the Profile. Its timeout, concurrency and retries apply to Issues
only. Worker has approved the plugin's mounts, so `apc` is not consulted.

The chat stores these settings in `~/.local/share/lumiqot/chat-profile-sessions/`
and reopens with them, without Worker and regardless of later Profile changes.
The image must still exist. When the GPU memory requirement is not met, the chat
does not start (exit status 75). Lifetimes, credentials and work directories are
the same as for Agent Plugins.

Board Chat continues a session whose container ended with the next message. Work
in progress is only cut off at the 12-hour limit. Containers and temporary
credentials of a killed launcher are removed when a later chat starts.

Each command prints the current profile map as JSON. For Pi, supply a provider,
for example `{"harness":"pi","provider":"anthropic"}`. Claude Code profiles
use `{"harness":"claude"}` with an optional `model` and an `effort` of `low`,
`medium`, `high`, `xhigh` or `max`; sign in with `claude auth login` first.
Docker Claude profiles also need a long-lived token: run `claude setup-token`
and save the token alone in `~/.config/lumiqot/claude-oauth-token` (mode 0600). Install and configure
Ollama and pull a model separately before selecting a local model.

`update` replaces the profile definition and retains its enabled state.
Defaults are one parallel job and a 30-minute timeout. The live API accepts
1–64 parallel jobs per profile. Changes are saved in `worker.json`. Jobs
already running keep their settings. Disabling stops new claims and removal
requires no running jobs on that profile. Already accepted issues keep their
saved execution options. Labels on repositories are retained.

Use these commands or Desktop for live changes. If you edit the file directly,
restart Worker before using the live controls again.

## GitHub App

Desktop manages the Worker's GitHub App through these commands. They run as the
Lumiqot user and return one JSON object.

```sh
lumiqot github-app save < credentials.json   # app_id, app_slug, private_key_pem
lumiqot github-app token                     # App JWT, valid for nine minutes
lumiqot github-app preview INSTALLATION      # previewId and the repository report
lumiqot github-app apply PREVIEW             # or: discard PREVIEW
lumiqot github-app webhook APP INSTALLATION  # managed secret and Worker settings
lumiqot github-app disconnect
```

A preview leaves the active settings unchanged and becomes invalid when the
credentials or `state_dir` change. `apply` keeps Profiles and repository settings
and restarts an enabled Worker after its jobs finish. If the jobs take too long,
the settings are saved and Worker continues; restart it later. `disconnect` stops
Worker and removes the credentials and the App from the Worker settings. The token
and the webhook secret are credentials. Run `apply` and `disconnect` outside the
managed services, like the lifecycle commands.

## Service management and lifecycle protocol 2

Run these commands as the service user (`lumiqo`) in its systemd user
session. Worker, Remote, Host, Sessiondex, Hooks, Studio, and Notify start automatically on first install and on updates without saved preferences. Explicit preferences survive updates.
Remote's MCP socket is private to the service user. Bash execution requires
systemd with cgroup v2 and passwordless sudo for that user. PDF extraction uses
`pdftotext` from `poppler-utils`. Stopping or updating Remote stops active jobs.

Host listens on the service user's private runtime socket. It has no authentication
and grants file and command access as that user. Keep the runtime directory private.
For event subscriptions the Host user unit optionally loads Manager's
`NATS_URL` and `NATS_TOKEN` from `/etc/lumiqo/nats/clients/%U.env` (%U is the
numeric service UID). Restart Host after changing this file. Other Host APIs
remain available without NATS.

A Gateway configuration created with `lumiqot gateway init --bundled-routes`
forwards the `/lumiqot/host` subtree unchanged to Host with Bearer
authentication. WebSocket upgrades are forwarded. Any Gateway API key
grants the service user's file and command access through this route. The
managed Gateway creates this configuration on start when none exists.
Existing Gateway configurations are not changed. Path routes, including this one, answer on the Gateway listener with
`Host: lumiqot.invalid` even when `route_host` is set, for internal clients
such as IDEs. Add the route to one with:

```sh
lumiqot gateway route ensure --path-prefix /lumiqot/host --auth bearer --upstream "unix/$XDG_RUNTIME_DIR/lumiqot-host.sock"
curl -fsS -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8080/lumiqot/host/health
```
Check both direct HTTP and the stdio bridge after installation or an update.
Both requests should return `{"ok":true}`.

```sh
sock="${XDG_RUNTIME_DIR:?}/lumiqot-host.sock"
curl -fsS --unix-socket "$sock" http://localhost/lumiqot/host/health
printf 'GET /lumiqot/host/health HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n' |
    /opt/lumiqo/distribution/current/bin/lumiqot-host bridge --target "unix://$sock"
```

Worker creates `~/.config/lumiqot/worker.json` only when it is missing, with
`state_dir` set to `~/.local/share/lumiqot/worker` (expanded to an absolute path)
and an explicit empty `profiles` object. This starts the control socket without
AI credentials. Managed Gitea setup runs in the background on this first start.
Use `lumiqot service status gitea` to check readiness separately. Docker must be
available to the service account. No GitHub account is required.

Gateway is enabled by default. The managed Gateway reads
`$HOME/.config/lumiqo-gateway/gateway.yaml`. When the file is missing, each
start first runs the bundled Gateway's `init --bundled-routes`, which listens on
`127.0.0.1:8080` with local connectivity and adds the Bearer `/remote/mcp` and
`/lumiqot/host` routes. Requests to these routes fail until you issue an API
key. Existing files are not changed. Run `lumiqot service disable gateway` to
keep Gateway stopped.

Use `service list` to compare saved preferences with current state and health.
With `--json`, the result is an object keyed by service name.

All twelve services support `status`, `start`, `stop`, `restart`, `enable`, and
`disable`. The package manifest and bulk `lifecycle` commands cover only
`worker`, `remote`, `host`, `sessiondex`, `gateway`, `hooks`, `studio`, and `notify`.

| Additional service | Managed resource | Readiness check |
| --- | --- | --- |
| `claude-remote` | User unit `lumiqot-claude-remote.service` | Claude Code Remote Control started; see [Claude Code Remote](#claude-code-remote) |
| `ollama` | System unit `ollama.service` | Local version API |
| `nats` | System unit `lumiqo-nats.service` | NATS greeting on 127.0.0.1 port 4222 |
| `gitea` | Worker's Docker container | Local health endpoint |

Except for `claude-remote`, these commands operate on existing installations.
System unit changes use noninteractive sudo and affect every user of the host. Stopping NATS or Gitea
can interrupt dependent jobs. Ollama operations respect the model job lock.
Replace `ollama start` and `ollama stop` with `service enable ollama` and
`service disable ollama` to retain their boot behavior. Run `ollama status`
afterward for the model and job report.

`ollama install` runs Ollama's official installer, then pins the API to
`127.0.0.1:11434` with `/etc/systemd/system/ollama.service.d/10-lumiqot.conf`.
Containers on the default Docker bridge reach it through the
`lumiqot-ollama-relay.socket` system unit, which listens on the `docker0`
address (`172.17.0.1` if the bridge does not exist yet) port 11434 and forwards
to loopback with `systemd-socket-proxyd`. Use `http://host.docker.internal:11434`
or `http://172.17.0.1:11434` from containers. Rerun `ollama install` to restore
both settings after manual changes. Use `service start gateway` and
`service stop gateway` for the managed Gateway. The CLI no longer forwards
`gateway start` or `gateway stop` to the standalone binary.

For these services, `desired` reflects the unit's boot setting or Docker restart
policy. Gitea enable sets `unless-stopped` and starts the
container. Disable sets `no` and stops it. Docker remembers a manual stop under
`unless-stopped`. Worker setup can start the container again independently.
Browser access remains separately configurable through `gitea web`.

For the eight package services, the following rules apply.

`service start`, `stop`, and `restart` leave saved preferences and boot settings
unchanged. A disabled service can run until stopped, but its boot guard blocks
automatic restarts after the manual start completes. A later `lifecycle start`
or `lifecycle restart` restores the saved preferences. Use `service enable` or
`service disable` to save a change and apply it immediately.

| Command | Default deadline | Effect |
| --- | --- | --- |
| `lumiqot service list [--json]` | 8 seconds | Show all managed services. |
| `lumiqot service start SERVICE` | 60 seconds | Start and verify one service. |
| `lumiqot service stop SERVICE` | 120 seconds | Stop one service, draining the Worker before stopping it. |
| `lumiqot service restart SERVICE` | 960 seconds | Stop and then start one service. |
| `lumiqot service restart worker --if-enabled` | 960 seconds | Restart only if the saved Worker preference is enabled. |
| `lumiqot service drain worker` | 900 seconds | Pause admission and wait for active jobs to finish. |
| `lumiqot service resume worker` | 60 seconds | Resume admission on the running Worker without starting any services. |
| `lumiqot service enable worker` | 60 seconds | Save the enabled preference, start and verify the Worker, and resume admission. |
| `lumiqot service disable worker` | 120 seconds | Save the disabled preference, drain in-flight work, and stop the Worker. |
| `lumiqot service status worker --json` | 8 seconds | Report Worker intent, actual state, and health. |
| `lumiqot service enable remote` | 60 seconds | Save the enabled preference and wait for the Remote MCP socket. |
| `lumiqot service disable remote` | 120 seconds | Save the disabled preference and stop Remote and its jobs. |
| `lumiqot service status remote --json` | 8 seconds | Report Remote intent, actual state, and health. |
| `lumiqot service enable host` | 60 seconds | Save the enabled preference and wait for the Host socket. |
| `lumiqot service disable host` | 120 seconds | Save the disabled preference and stop Host. |
| `lumiqot service status host --json` | 8 seconds | Report Host intent, actual state, and health. |
| `lumiqot service enable sessiondex` | 60 seconds | Save enabled and wait for indexing and monitoring. |
| `lumiqot service disable sessiondex` | 120 seconds | Save disabled and stop Sessiondex. |
| `lumiqot service status sessiondex --json` | 8 seconds | Report Sessiondex intent, actual state, and health. |
| `lumiqot service enable gateway` | 60 seconds | Save the enabled preference and wait for Gateway readiness. |
| `lumiqot service disable gateway` | 120 seconds | Save the disabled preference and stop the Gateway. |
| `lumiqot service status gateway --json` | 8 seconds | Report Gateway intent, actual state, and health. |
| `lumiqot service enable hooks` | 60 seconds | Save the enabled preference and start running event hooks. |
| `lumiqot service disable hooks` | 120 seconds | Save the disabled preference and stop Hooks and its running commands. |
| `lumiqot service status hooks --json` | 8 seconds | Report Hooks intent, actual state, and health. |
| `lumiqot service enable studio` | 60 seconds | Save the enabled preference and wait for both Web Studio sockets. |
| `lumiqot service disable studio` | 120 seconds | Save the disabled preference and stop Web Studio. |
| `lumiqot service status studio --json` | 8 seconds | Report Web Studio intent, actual state, and health. |
| `lumiqot service enable notify` | 60 seconds | Save the enabled preference and wait for its socket. |
| `lumiqot service disable notify` | 120 seconds | Save the disabled preference and stop the service. |
| `lumiqot service status notify --json` | 8 seconds | Report Notify intent, actual state, and health. |
| `lumiqot lifecycle drain` | 900 seconds | Close Worker admission and wait for active jobs. Gateway drain returns immediately and leaves traffic flowing until stop. |
| `lumiqot lifecycle stop` | 120 seconds | Drain and temporarily stop managed services. |
| `lumiqot lifecycle start` | 60 seconds | Start and resume enabled services and converge disabled services to stopped. |
| `lumiqot lifecycle restart` | 960 seconds | Temporarily stop services, then converge to their saved preferences. If stopping fails, attempt convergence in a separate 60-second recovery window. |
| `lumiqot lifecycle status --json` | 8 seconds | Report aggregate and per-service status. |

Gateway forwards normal routes to explicit HTTP origins or Unix sockets.
A Remote route grants clients the service user's shell and filesystem access.
The wrapper uses the Gateway user service's configuration and returns JSON.

```sh
lumiqot gateway route list
lumiqot gateway route add --path /remote/mcp --auth bearer --upstream "unix/$XDG_RUNTIME_DIR/lumiqot-remote/mcp.sock" --rewrite /mcp
lumiqot gateway route remove --path /remote/mcp
```

Use `--path-prefix` for a subtree. Route edits apply immediately on a running
Gateway and are saved for the next start when stopped. Named API keys work
on every Bearer route in the instance.

Configure Worker verification for Gateway's fixed `/hooks/github` route
with an owner-only signing secret file.

```sh
lumiqot gateway worker-webhook register --secret-file /absolute/private/github-webhook-secret --installation 456
```

Worker verifies GitHub webhook signatures independently.

```sh
lumiqot gateway api-key issue --name my-client
lumiqot gateway api-key list
lumiqot gateway api-key delete --name my-client
```

Use `api_key.token` from the issue response as an `Authorization: Bearer`
credential. The token is displayed only at issuance. The list shows the
name and UTC creation time. Deleting a key revokes it immediately
when Gateway is running. Existing keys become shared automatically,
including keys issued through pairing.

Browser access to the Worker's managed Gitea is opt-in and uses Gateway OIDC.
It requires Gateway trusted reverse proxy mode and a dedicated hostname whose
DNS and edge already forward to Gateway. See
[Gitea web access](skills/lumiqot-docs/references/gitea-web-access.md).

```sh
lumiqot gitea web enable --host gitea.example.com
lumiqot gitea web login
lumiqot gitea web disable
```

`lumiqot url URL` prints a one-time Gateway sign-in link that opens an
internal `https://` URL on a Gateway session host, for example
`lumiqot url https://gitea.example.com/lumiqo/example/issues/123`. A browser
that already has a Gateway session goes straight to the URL. For the Gitea web
host, the link starts Gitea's `lumiqot` sign-in with the URL in `redirect_to`,
so the browser is signed in to Gitea and lands on the URL without further
interaction. A managed Gitea URL seen by internal clients, such as
`http://127.0.0.1:PORT/lumiqo/example/issues/123`, is mapped to the Gitea web
host when its port matches the managed Gitea. Treat the link as a credential.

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

### Claude Code Remote

`claude-remote` keeps the official `claude remote-control` server running, so that
claude.ai/code and the Claude mobile app can work on this host. It is off until you
enable it. There is no pairing: the apps show the host when they use the same
claude.ai account. The server makes only outbound HTTPS connections.

```sh
claude auth login                       # a claude.ai subscription; setup-token and API keys do not work
lumiqot claude-remote setup             # once, in a terminal: answer Claude Code's questions, then press Ctrl+C
lumiqot service enable claude-remote    # start now, at boot and after failures
lumiqot service disable claude-remote   # stop and stay stopped
lumiqot claude-remote status --json
journalctl --user -u lumiqot-claude-remote.service
```

| `state` | Meaning |
| --- | --- |
| `not_installed` | `claude` is not in `PATH` or `~/.local/bin` |
| `needs_login` | Signed out, or Remote Control refused the sign-in (`detail`) |
| `needs_confirmation` | `~/repos` is not trusted yet, or Remote Control was not confirmed. Run `setup` |
| `stopped`, `starting`, `running` | |
| `failed` | `detail` has the last error. With `restarting`, systemd tries again |

- **Restarts.** The server exits after about 10 minutes without a network connection.
  systemd starts it again after 5 seconds, then at growing intervals of up to 5 minutes,
  without a limit. The first three problems above do not cause restarts, because only
  you can solve them. `lumiqot claude-remote run`, the main process of the unit, reports
  them as exit codes 10 to 13, recognizing some of them by the messages of Claude Code.
  If a future version words them differently, the state is `failed` and restarts continue
  at the longest interval.
- **Confirmations.** Claude Code asks them in a terminal and saves the answers. Lumiqot
  never writes them.
- **Directory.** Sessions start in `~/repos`, where the host's instructions for agents
  are. Claude Code does not save trust for the home directory, so a service cannot use it.
  All sessions share the directory (`--spawn=same-dir`); `~/repos` is not a Git
  repository, which worktree mode needs.
- **Permissions.** Sessions start with `--permission-mode bypassPermissions`, like the
  other agents on the host (`danger-full-access` for Codex). Lumiqot is a dedicated AI
  environment; see the
  [security model](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/SECURITY_MODEL.md).
  Anyone with access to your claude.ai account can run commands as the service user.
- **Credentials.** The service uses the host's `claude auth login`. It removes
  `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN` from its
  environment, and does not read the Worker's `~/.config/lumiqot/claude-oauth-token`.
- **Updates.** It is not part of the `lifecycle` commands: a signed-out Claude Code cannot
  make a package update fail, and updates do not end sessions. An update replaces the unit
  file, which takes effect at the next start. The running server also stays on its version
  of Claude Code until then. Stopping or restarting it interrupts all its sessions.

### Desktop connection from Windows

Run `lumiqot desktop connection --json` via `wsl.exe` at Desktop startup.
On success stdout contains one JSON object, for example

```json
{"url":"http://172.20.1.2:48080/lumiqot/host","host":"lumiqot.invalid","apiKey":"EXAMPLE_ONLY"}
```

Use `url` as the Host API base URL, send `host` as the HTTP Host header,
and use `apiKey` as the bearer token. Keep stdout private. The command
reads the first global IPv4 address with `ip` on each
invocation: on WSL from `eth0`, elsewhere from the interface of the
lowest-metric default route, skipping container bridges and VPN tunnels.
It does not cache the address or check Gateway readiness.
Failures exit nonzero with diagnostics on stderr.

On first use the CLI runs `lumiqot gateway api-key issue --name desktop-local`
and stores `api_key.token` in `~/.local/share/lumiqot/desktop/api-key`
(mode 0600). An absolute `XDG_DATA_HOME` replaces `~/.local/share`.
Concurrent calls sharing that directory serialize access and reuse the token.
If the file is lost but the named key exists, the command fails. Restore
the file or, if it is safe to revoke that credential for all clients, run
`lumiqot gateway api-key delete --name desktop-local` and retry.

### Forward a hostname through Gateway with browser sign-in

Configure a dedicated `session_tls` listener and a certificate that covers
the service hostname, or use `trusted_reverse_proxy` when an external Caddy
terminates HTTPS. [Gateway setup and constraints](https://github.com/lumiqo/lumiqo-gateway#sign-in-to-a-web-service-with-a-one-time-link)

```sh
lumiqot gateway domain add --host app.example.net --upstream http://127.0.0.1:3000
lumiqot gateway domain list
lumiqot gateway domain remove --host app.example.net
```

The first registration uses the hostname from Gateway's `public_url` for
its existing path routes. If that URL is unset, pass `--route-host HOST` with
the hostname or IP your path clients already use. Existing path routes
continue to answer on that host, including after the last domain is removed.

Manage browser access with these commands.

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

## Isolator CLI

The package installs the standalone `lumiqo-isolator` (from `lumiqo/lumiqo-isolator`,
built for amd64 and arm64) under `libexec/lumiqot/`, like `lumiqot-closed`.
Run it through `lumiqot isolator COMMAND [ARGS...]`; arguments, stdin, and the
environment are forwarded unchanged. Worker resolves the Isolator installed next to its own executable without changing
`PATH`. Updates replace it with the release, and the `current` symlink keeps
it resolvable. Isolator behavior and Docker image builds remain Isolator's
responsibility. `lumiqot-project` deployment scripts that call `package.sh`
must pass the two new arguments (isolator repository and commit); that is a
change in a separate repository.

## Runner CLI

The package installs `lumiqo-runner` (from `lumiqo/lumiqo-runner`) under
`libexec/lumiqot/`. Run it through `lumiqot runner COMMAND [ARGS...]`; arguments,
stdin, the environment and the exit code are forwarded unchanged. `exec` runs a
command synchronously, `ask` answers one prompt with a model and `start` detaches
long jobs into a systemd user unit. It uses the bundled Worker and Linkdex for
`--repo`, `lumiqot isolator` for containers and `lumiqot status --quota` for
`ask`, which also requires `pi`. A running `start` job keeps the binary it was
started with when the package is updated.

The package includes `lumiqo-toolproxy` and its static daemon next to Runner.
The build uses HEAD of `lumiqo-toolproxy` beside `linkdex` by default.
Set `LUMIQOT_TOOLPROXY_REPO` and `LUMIQOT_TOOLPROXY_REF` to pin the source.
Use a compatible Isolator with the sandbox subcommand.
Run `lumiqot runner ask --kind light --execution toolproxy --tools read --input notes.txt`
with a prompt on stdin to read `/workspace/_input/notes.txt` in an ephemeral,
network-disabled container. Pi runs on the host. The default local image is `ubuntu:24.04`.

## Bundled dex CLIs and ghm

Run the bundled tools from any directory with the same arguments and environment
as their standalone commands. Taskdex, Testdex, Issuedex and Sessiondex are static binaries and need no
Python. Sessiondex stores its index for the invoking user. While the service
runs, `sync` requests a local scan from it. With the service stopped, `sync`
runs once and queries still work.

```sh
lumiqot artifactdex index status --json
lumiqot artifactdex status --json
lumiqot artifactdex list --repo project --hide-small --json
lumiqot taskdex --root ~/repos
lumiqot testdex --root ~/repos
lumiqot sessiondex sync
lumiqot sessiondex list --json
lumiqot issuedex --peek --json
```

Managed startup creates `~/.local/bin/testdex` if the path is free. If you
already have a standalone installation, use `lumiqot testdex` to select the bundled version.

### Archived repositories

These queries hide archived repositories by default. Add `--include-archived`
to see retained data. Issuedex accepts the flag with `--state` or `--since`.

```sh
lumiqot artifactdex list --include-archived
lumiqot taskdex search --include-archived
lumiqot testdex list --include-archived
lumiqot diffdex repos --include-archived  # when bundled
lumiqot issuedex --state all --include-archived
```

When Worker emits `repository.removed` with `reason: archived`, the heads
indexes retain collected rows even after the checkout disappears. The managed
hooks and index service use the bundled Worker and its configuration to read
archive status offline. Normal maintenance repairs missed events. CLI upgrades
and forced rebuilds preserve archived rows from the existing index, so keep
the index when upgrading. Missing checkouts cannot supply lost rows.

### Optional proposals for failed Tasks

Proposals from failed Tasks are made by
[lumiqo-ops](https://github.com/lumiqo/lumiqo-ops#proposals), which is bundled
as `lumiqot ops ...` (see its README for the queue, the limits, the diagnosis
and the proposal format). lumiqot only installs what feeds it:

- the managed hooks `task.finished/lumiqot-task-proposal` and
  `test.finished/lumiqot-test-proposal`, each a thin script running
  `lumiqot ops event EVENT`. The hook names are the same as in earlier
  releases, so an event waiting for a hook is not lost in an update. A hook of
  your own at either path takes precedence and is never replaced or removed;
- `lumiqot-ops.timer`, which runs `lumiqot ops proposals process` two minutes
  after each start and ten minutes after each run. It is registered, stopped,
  updated and rolled back together with `lumiqot-index.timer`.

A release built without the lumiqo-ops checkout (a private repository, like
Diffdex) contains neither, and an update to it removes the managed hooks and
the timer of the earlier release.

The hooks are **off by default**: lumiqo-ops stores nothing until
`~/.config/lumiqot/task-proposal.json` names a repository. To opt in, enable
the Hooks service (`lumiqot service enable hooks`) and write the private Gitea
proposal repository and Worker Profile:

```json
{"repo": "proposal/tasks", "profile": "codex"}
```

Remove `repo` to disable proposals. Startup and updates leave this file alone.
Sign in to `gt` (and `gh` for GitHub targets) and configure
[`adopt`](https://github.com/lumiqo/adopt#allowlist) separately.

Check the registration, the logs and the queue with

```sh
lumiqot hooks list
systemctl --user list-timers lumiqot-ops.timer
journalctl --user -u lumiqot-hooks.service -f | grep --line-buffered lumiqot-task-proposal
journalctl --user -u lumiqot-ops.service
lumiqot ops proposals status [--state retry]
lumiqot ops proposals process      # handle the queue now
```

The queue database is `~/.local/state/lumiqo-ops/proposals.db`. `proposals
status` lists `pending`, `retry`, `skipped` and `filed` events with the reason.

### agent-trail gh/gt/mise/just launchers and git hooks

Managed startup links `gh` and `gt` in `~/.local/bin` alongside Taskdex. It replaces
the default Worker-managed `gt` link and preserves other existing installations.
The links point to commented bash launchers from
[agent-trail](https://github.com/lumiqo/agent-trail), which run the real CLI through
the `agent-trail` program. The launchers use `/usr/bin/gh` and
`~/.local/share/lumiqot/worker/managed-gitea/bin/gt` by default. Override these
with absolute paths in `AGENT_TRAIL_REAL_GH` and `AGENT_TRAIL_REAL_GT` (the older
`SESSIONDEX_REAL_GH` and `SESSIONDEX_REAL_GT` are still read). Set
`AGENT_TRAIL_DISABLE=1` to run the real CLI directly.

Managed startup creates `~/.local/state/agent-trail` (mode 0700). While that
directory exists, agent-trail records supported noninteractive issue creations and
commits in identified sessions to `events.jsonl` in it, and Sessiondex reads the
same file (`sessiondex issue`, `issues`, `commit`, `commits`). `AGENT_TRAIL_EVENTS`
or `SESSIONDEX_EVENTS` names another file instead. To turn recording off across
restarts, replace the directory with an empty regular file of the same name.

Managed startup also links `mise` and `just` in `~/.local/bin` to the same
launcher, each only when that runner is installed elsewhere in `PATH` or as a mise
shim, and never over an existing file. The launcher runs the next `mise` or `just`
in `PATH` (or `AGENT_TRAIL_REAL_MISE` / `AGENT_TRAIL_REAL_JUST`). Startup creates
`~/.local/state/agent-trail/runs` (mode 0700), and while it exists `mise run` and
just recipes, whether run by people or agents, are recorded there with their state
and raw output. The command gets a pseudo-terminal when the caller has one and
pipes otherwise (`AGENT_TRAIL_TTY=auto|always|never`). Taskdex shows running and
last runs in its results, and `taskdex runs`, `taskdex log RUN_ID [-f]` and
`taskdex run NAME` (catalog commands, recorded the same way) use them. Finished
runs are removed after 14 days. To turn off only task runs across restarts,
replace `runs` with an empty regular file. See the agent-trail and Taskdex READMEs.

Managed startup also defines two agent-trail hooks in the global Git configuration,
`hook.agent-trail-commit` and `hook.agent-trail-rewrite`. They record commits made in
identified sessions and amend/rebase rewrites, and run in addition to each
repository's own hooks. This needs Git 2.54 or newer, which Manager installs; with an
older Git, startup prints a warning and commits are not recorded. To opt out, set
`git config --global hook.agent-trail-commit.enabled false` and the same for
`hook.agent-trail-rewrite`; startup keeps these settings. See the agent-trail README.

Earlier releases set the global `core.hooksPath` to
`/opt/lumiqo/distribution/current/libexec/lumiqot/agent-trail-hooks`. Startup removes
that value and keeps any other. Rolling back to such a release sets it again.

### adopt

Managed startup links `adopt` into `~/.local/bin` so Studio and Desktop can
offer **Approve** on proposals. Running `lumiqot adopt <proposal-issue-url>`
files the issues described in the proposal and marks the proposal complete.
Use `--dry-run` to preview the issues. Approval is a human decision, so the
package excludes `adopt` from `agent-tools/`.

Configure the `allow_repos` allowlist in `~/.config/lumiqot/adopt.json` and
authenticate `gh` for GitHub or `gt` for Gitea as needed. See the
[adopt README](https://github.com/lumiqo/adopt#readme) for details.

### forkwork

`forkwork` prepares and sends GitHub pull requests from internal forks. It is the
backend of the Pull Requests workspace of Studio, is linked into `~/.local/bin` by
managed startup and also runs as `lumiqot forkwork`. It comes from a
`lumiqo-forkwork` checkout beside `linkdex` at HEAD; set `LUMIQOT_FORKWORK_REPO`
and `LUMIQOT_FORKWORK_REF` to override. Authentication profiles are described in the
[forkwork README](https://github.com/lumiqo/lumiqo-forkwork).

### kakiko

`kakiko` (a tag-based message board with full-text search) is linked into
`~/.local/bin` by managed startup and also runs as `lumiqot kakiko`. All CLI commands
are available; `kakiko mcp --author NAME [--tag TAG]...` serves the post/search MCP
tools, and each `--tag` (repeatable) is added to every MCP post. The package also copies
`kakiko` into `libexec/lumiqot/agent-tools/` for the agent images. MCP
registration and author names are not configured automatically. See the
[kakiko README](https://github.com/lumiqo/kakiko).

### ghm

Run `ghm issue list` or `lumiqot ghm issue list` to query the local GitHub mirror.
ghm automatically includes archived repositories in mirror queries.
The launcher defaults to the bundled Worker and `~/.config/lumiqot/worker.json`.
Set `GHM_WORKER` or `GHM_CONFIG` to override them. Set `GHM_USER` for `@me`
and for `ghm repo list` without an owner. See the [ghm guide](https://github.com/lumiqo/lumiqo-ghm).

### Sessiondex service

`lumiqot-sessiondex.service` monitors local logs without accessing Worker's
`jobs.db`. It reads normal Pi logs from `~/.pi/agent/sessions` and adds
`worker/pi-sessions`, `chat-plugin-sessions` and `chat-profile-sessions` below
`~/.local/share/lumiqot` via `SESSIONDEX_PI_ROOTS`.
The unit optionally reads Manager's `/etc/lumiqo/nats/clients/%U.env` (numeric
UID), then `~/.config/lumiqot/sessiondex.env` (use mode 0600). Use absolute
paths in this file. If overriding `SESSIONDEX_PI_ROOTS`, include these
directories in the colon-separated list. Set the same `SESSIONDEX_INDEX` in
the shell and the unit if overriding the default index.

Manager's `NATS_URL` and `NATS_TOKEN` are optional. To override them set
`SESSIONDEX_NATS_URL` and `SESSIONDEX_NATS_TOKEN` together in the user file.
Local readiness is independent of NATS and the unit leaves broker settings
unchanged. Restart after configuration changes.

```sh
lumiqot service restart sessiondex
lumiqot service status sessiondex --json
curl -fsS --unix-socket "$XDG_RUNTIME_DIR/lumiqot-sessiondex.sock" http://localhost/health
```

The socket is private and has no Gateway route. Startup waits for both
`ok` and `ready` from `GET /health`. During initial indexing, `desired=enabled`
and `actual=running` give `converged=true`, while `health` remains `unhealthy`
until the first index commit and watch startup.

### Issuedex

Issuedex previews open issue changes with `--peek`. Without it, successful scans
update the saved snapshots. It uses `ghm` when available or authenticated `gh`
for GitHub, and authenticated `gt` for Gitea. See the [Issuedex setup guide](https://github.com/lumiqo/issuedex#install).

All three executables ship in `libexec/lumiqot/`. During managed activation,
Lumiqot links them into `~/.local/bin` through the current distribution, preserving
existing entries. They are not bundled in the Docker agent image.

## Event hooks

`lumiqot-hooks.service` runs your commands when the Worker publishes an event.
It is enabled by default and does nothing until you add a command. Put
executable files in a directory named after the event:

```text
~/.config/lumiqot/hooks.d/
├── repository.pushed/
│   └── taskdex
└── issue.turn_finished/
    └── notify.sh
```

The directory `NAME` receives `lumiqo.events.NAME`. The
[Worker's event reference](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/ISSUE_EVENTS.md)
lists the events and their JSON. Wildcards are not supported. Changes in
`hooks.d` take effect within seconds, without a restart. Hidden files, files
without the executable bit, and names containing characters other than ASCII
letters, digits, `_`, `-`, and inner dots are skipped. Symbolic links are followed.

```sh
lumiqot hooks list [--json]                        # hooks and why any are skipped
lumiqot hooks run repository.pushed/taskdex --last # run once with the latest retained event
lumiqot hooks run repository.pushed/taskdex < event.json
journalctl --user -u lumiqot-hooks.service         # results and hook output
```

Each hook receives the event JSON on stdin and these variables. It runs in the
home directory as the service user, without the NATS credentials in its environment.

| Variable | Value |
| --- | --- |
| `LUMIQOT_HOOK` | `EVENT/NAME`, such as `repository.pushed/taskdex` |
| `LUMIQOT_EVENT` | Event directory name |
| `LUMIQOT_EVENT_ID` | `event_id` from the JSON, for removing duplicates |
| `LUMIQOT_EVENT_ATTEMPT` | Delivery attempt, starting at 1 |

- Every hook has its own durable JetStream consumer. A hook handles one event at a
  time, and different hooks run in parallel without affecting each other.
- Exit code 0 completes the event. Other results are retried after 10 seconds,
  1 minute, 5 minutes, and 15 minutes. The event is dropped after the fifth
  attempt. Later events are handled in the meantime, so order can change.
- An execution is stopped after 10 minutes. Use `lumiqot runner start` from the hook for
  longer work. Stopping the service interrupts running hooks and returns
  their events to the queue, which also counts as an attempt.
- Delivery is at least once. Hooks must tolerate running twice for one event.
- A new hook starts with the next event. Events published while the service is
  stopped are delivered later, within the stream's retention.
- Removing a hook or its executable bit for over a minute discards its waiting
  events. Adding it back starts with the next event. Edits and quick replacements keep them.

The service uses the same NATS connection file as the Worker. Its health does not
depend on NATS, and it keeps retrying while the broker is unavailable.
`systemctl --user status lumiqot-hooks` shows the connection state.

## Linkdex CLI

The package installs the standalone `linkdex` (from `lumiqo/linkdex`, built for
amd64 and arm64) under `libexec/lumiqot/`, next to Worker. Run it through
`lumiqot linkdex COMMAND [OPTIONS...]`; arguments, stdin, and the environment are
forwarded unchanged. Before each trusted job Worker runs
`linkdex sync` (lockfile-based dependency install of the writable workspace members,
then linking the members to each other). For host jobs, Worker resolves the executable installed next to
its own binary (or `linkdex_binary` in its configuration), so the service `PATH` does not
need to contain it, and the `current` symlink keeps it resolvable after an update.

The package also copies `linkdex`, `lumiqo-worker-mcp` and `kakiko` into `libexec/lumiqot/agent-tools/` for the agent image.
Rebuild the image after upgrading so Docker jobs can run `linkdex sync` inside it.

Worker and Linkdex are installed and replaced together in one archive, so an update can
never leave a Worker that expects `sync` with an older Linkdex. `scripts/package.sh` does
not check their compatibility; that is covered by the Worker's tests with a real Linkdex build.

`package.sh` takes two more arguments (Linkdex repository and commit), after the Isolator
pair. `lumiqot-project` deployment scripts that call it must pass them; `deploy-linux`
in the persistent `lumiqot-project+local` companion is updated accordingly.

## Workflow results checker

The package builds `workflow-results-check` from the pinned Workflow SDK commit
(`lumiqo/lumiqot-workflow-sdk-python`, directory `workflow-results-check/`) and
installs it as `libexec/lumiqot/agent-tools/workflow-results-check`. Agents run it
before finishing a Workflow SDK child Issue to check `$LUMIQO_ARTIFACT_DIR` with the
same rules the SDK applies after publication; the SDK's Issue instructions ask for it
when the command is available. `agent-tools/` holds only commands meant for agents (`linkdex`, `kakiko`, `lumiqo-worker-mcp`, `workflow-results-check`):
Worker adds that directory, not the rest of `libexec/lumiqot/`, to the agent `PATH`.
Docker runtimes need the command in the image or mounted by Worker.

`scripts/package.sh` takes the SDK repository and commit after the Linkdex pair and
fails to build when that source lacks the command.
`lumiqot-project` deployment scripts that call it must pass them.

## Heads indexes

Artifactdex, Taskdex and Testdex answer from SQLite indexes of the Worker's
read-only heads (`<heads_path>/<owner>/<repo>`, Git LFS content expanded and
shared with the Worker caches as hard links), not from working clones.
The Worker uses `heads_path` in `worker.json` when set. Otherwise heads live
in `~/.local/heads` when `state_dir` is omitted or resolves to the default
`~/.local/share/lumiqot/worker`. A custom state directory uses a sibling
directory named `heads`. Setup saves the computed absolute path in `heads_path`.

Managed lifecycle start links the CLIs into `~/.local/bin` and:

- registers `lumiqot-{artifactdex,taskdex,testdex}-index` under
  `~/.config/lumiqot/hooks.d/repository.{synced,removed,renamed}/`. They run
  `<cli> index update --event` with the event on stdin and rely on the hooks
  service for retries. Files without the `lumiqot-managed-index-hook` marker
  are never overwritten or removed; start rewrites the managed ones and stop
  removes them.
- enables `lumiqot-index.timer`, which runs `lumiqot index maintain` one minute
  after start and then every 30 minutes, outside any hook. It builds an index
  with `index rebuild` the first time and when the CLI executable changes
  (tracked by SHA-256 stamps in `${XDG_STATE_HOME:-~/.local/state}/lumiqot/index/`),
  and otherwise runs `index reconcile` to repair missed events. It writes nothing while
  heads have no checkouts, skips a CLI that lacks `index`, and a repository
  still holding LFS pointers is retried later, so a working index is never
  replaced by an empty one. `lumiqot index maintain --rebuild` forces a rebuild.
  Paths follow `heads_path` and `state_dir` of `worker.json`, `XDG_*` and the CLIs' own
  environment variables.
- treats Diffdex (history and upstream-change index, `lumiqot diffdex`) the same way, but
  only when the release contains it. Its source is a private repository, so
  `scripts/package.sh` takes optional `DIFFDEX_REPO DIFFDEX_COMMIT` after the Testdex pair
  (or uses a `diffdex` checkout next to Linkdex) and is run only by a build environment with
  read access. It builds the static `diffdex` binary (plus its module and own license files); source and
  credentials never enter the archive or logs. A build without the checkout still succeeds
  and omits Diffdex: no `~/.local/bin/diffdex` link, no hooks, no maintenance, and the other
  CLIs are unaffected. Updating to a release that contains it installs hooks and builds
  its index on the next timer run; updating to one that lacks it removes only the managed
  hooks. User hooks of any name are never touched, and the stamp keeps reconcile from
  rebuilding again. Diffdex exit 4 (partial) or 5 (locked) is reported by the service and retried.
- keeps the former `lumiqot-artifactdex.timer` (a full scan every minute) only
  until artifactdex's first successful build from heads, then stops and
  removes it.

Check `journalctl --user -u lumiqot-index.service` and
`artifactdex|taskdex|testdex|diffdex index status`. See the
[Artifactdex](https://github.com/lumiqo/artifactdex#readme),
[Taskdex](https://github.com/lumiqo/taskdex#readme) and
[Testdex](https://github.com/lumiqo/testdex#readme) documentation.


## Web Studio

Web Studio (the browser version of Lumiqot Studio, built from `lumiqot-desktop`) is the `studio` service.
It is enabled by default and handled like the other package services: `lumiqot service
{status,start,stop,restart,enable,disable} studio`, `lumiqot lifecycle` (including the stop before an
update or rollback, and the saved preference), `lumiqot service list`, `lumiqot lifecycle status --json`
(`services.studio`), and the user journal (`journalctl --user -u lumiqot-studio`). `services.json` lists
it without Gateway endpoints.

The unit `~/.config/systemd/user/lumiqot-studio.service` starts
`/opt/lumiqo/environment/current/bin/node` (the Node.js that the Manager provisions) with
`/opt/lumiqo/distribution/current/libexec/lumiqot/studio/server.cjs`. The server creates two sockets in
`$XDG_RUNTIME_DIR/lumiqot-studio/`, both private to the user:

| Socket | Used by |
| --- | --- |
| `local.sock` | SSH port forward (`lumiqot studio`); no Gateway or login in front of it |
| `http.sock` | `lumiqot-notify`, which puts the Gateway login in front of Studio |

It reaches Host through `lumiqot-host.sock`, so it keeps working with Gateway stopped. The service is
ready when the running server file belongs to the active package and both sockets accept connections.
The unit only starts while the active package contains `studio/server.cjs`: after a rollback to a
package without Web Studio the service stays stopped and `service status` shows it. Starting it still
requires the saved preference, like every other package service.

### Moving from a manual installation

Earlier, Web Studio was installed by hand (WEB.md of `lumiqot-desktop`): a user unit
`~/.config/systemd/user/lumiqot-studio.service` running `node ~/.local/share/lumiqot-studio/server.cjs`.
That unit has the same name and the same sockets as the packaged one, so an update migrates it instead
of leaving two services that fight over them. When the `studio` service starts and finds a unit
that does not begin with the line `# Managed by the Lumiqot Linux package.` (or a
`lumiqot-studio.service.d` directory), it

1. stops the manual service and disarms its boot start,
2. copies the unit file (and drop-ins) to
   `~/.local/state/lumiqot/studio-migration/<UTC time>/` and removes them from the unit directory,
3. writes the packaged unit, starts it, and says so on standard error (visible in the update log).

`~/.local/share/lumiqot-studio` is **not** touched and no longer used; remove it when you no longer
need it. A packaged Studio that is already installed is never migrated again. To go back to the manual
installation, run `lumiqot service disable studio`, copy the saved unit back and run
`systemctl --user daemon-reload && systemctl --user enable --now lumiqot-studio.service`. Studio is
deployed with the package.

## Notifications

`lumiqot-notify` (the notification Inbox for phones, and the login-protected entry to Web Studio) is the
`notify` service. It is enabled by default and handled like the other package services. It listens on
`$XDG_RUNTIME_DIR/lumiqot-pwa/http.sock` only. From the first start it collects Worker notifications in
`~/.local/state/lumiqot-pwa/inbox.db`, but nothing is reachable from outside until you set the public
origin and add a Gateway route:

```sh
lumiqot-notify origin https://gateway.example.net     # saved in the database
lumiqot service restart notify
lumiqot gateway route add --path-prefix /pwa --auth session \
  --upstream "unix/$XDG_RUNTIME_DIR/lumiqot-pwa/http.sock"
```

The route needs a Gateway with `route_host` and HTTPS in front of it. See the
[lumiqot-notify README](https://github.com/lumiqo/lumiqot-notify#readme) for login and phone setup.
Managed startup links the command into `~/.local/bin`; it also runs as `lumiqot notify`.

Releases before the rename called it `lumiqot-pwa` with the service `pwa`. The first start after an update
removes that unit and keeps its enabled or disabled preference. The old names still work as commands. The
`/pwa/` URL, the socket directory, and the state directory keep the former name, so Gateway routes, installed
home screen apps, and subscriptions need no change.

A hand-installed PWA (a `lumiqot-pwa.service` without the line `# Managed by the Lumiqot Linux package.`)
is migrated when the service starts: the unit and `~/.local/bin/lumiqot-pwa` move to
`~/.local/state/lumiqot/pwa-migration/<UTC time>/`. The origin, keys, subscriptions and history stay in
the database, so phones need no new subscription. To go back, run `lumiqot service disable notify`, restore
both files, and run `systemctl --user daemon-reload && systemctl --user enable --now lumiqot-pwa.service`.
A rollback to a package without the PWA also leaves it stopped until you do this.

## Board sync

`lumiqot-board-sync.timer` runs `lumiqot board sync` every minute for the Board of Lumiqot Studio
(`~/ui/board.json`). It does nothing until Studio has created a Board. Otherwise it

- links the issues and commits that sessiondex knows for the sessions of open topics, every 5 minutes, and
- 30 minutes after the last new session started, has Pi (`openai/gpt-6-luna:low`, on the host, at most
  10 minutes) name the new topics, merge related ones and update the welcome text (`welcome_markdown`).

The agent's whole instruction is [`internal/board/prompt.md`](internal/board/prompt.md). It edits a copy;
the result replaces the Board only if it kept every reference and protected topic and nobody edited the
Board meanwhile. A failed review is retried after 10 minutes. Pi must be logged in to OpenAI.

`lumiqot board refresh` starts a full review right away in the background (Studio's **AI refresh** button),
and `lumiqot board refresh --status` reports it. `lumiqot board disable` turns the timer off, also across
updates; `lumiqot board enable` turns it on again. The timer is not part of `lumiqot service` or the
lifecycle status. Logs: `journalctl --user -u lumiqot-board-sync.service`. Backups of the Board before the
last change and review: `previous.json` and `before-review.json` in `~/.local/state/lumiqot-board-sync/`.

This replaces the Python script that `lumiqot-desktop` installed as
`~/.local/share/lumiqot-board/board_sync.py`. Activation overwrites its units. The script itself is left
for older Desktop versions, which still call it, and can be removed once Desktop is updated.
