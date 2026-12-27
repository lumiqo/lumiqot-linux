# Writing the plugin

## Layout

```text
my-agent/
  plugin.json                  name and description
  .lumiqo/apc.yaml             identity, dependencies, environment, setup
  .lumiqo/apc.lock             written by apc build; commit it
  skills/my-agent/SKILL.md
  bin/                         optional executables, on PATH at run time
  mcp.json                     optional MCP servers
  Dockerfile                   optional, instead of docker.base
  README.md
```

Create the repository directory locally with `git init -b main`. A remote is needed only for release.

```json
{
  "$schema": "https://agent-plugins.org/schemas/1.1.0/plugin.schema.json",
  "name": "my-agent",
  "description": "What the agent does, in one sentence."
}
```

```yaml
version: 1
repo: github.com/OWNER/my-agent
dependencies:
  - repo: github.com/example/tools
    version: v1.3.0
docker:
  base: python:3.12-slim
setup:
  - ./scripts/setup.sh
```

## Skill

Write what the model cannot know by itself: the intended workflow, the commands to use, the quality bar, and how to check the result. The `description` decides when the skill is read, so name the tasks and inputs that should trigger it. Keep `SKILL.md` short and move details to `references/`. Skill names use lowercase letters, digits and `-`, up to 64 characters, and match the directory name.

Put exact, repeatable work into a command in `bin/` rather than describing it in prose.

## Dependencies

- Pin third-party repositories with `version`. An omitted version means the default branch at lock time.
- The root wins over dependencies when skill, command or MCP server names collide. A skill is replaced as a whole.
- `apc build` reuses the commits in `apc.lock`. Refresh them deliberately with `apc build --update`.
- Dependency Dockerfiles and `docker` settings are ignored. The root must provide what the dependencies' setup needs.
- When developing a dependency at the same time, `apc link ../tools` makes local builds use that checkout. It also runs that repository's setup on the host. Remove it with `apc unlink`, and build with `--no-links` before release.

## Environment

The image is the whole working environment except the AI harness, which Worker adds from its tools image. Do not set `docker.harnesses`.

- Use `docker.base` when an existing image plus setup is enough, and a Dockerfile when system packages are needed. Setting both is an error. With neither, the base is `ubuntu:24.04`.
- Requirements: Linux x86_64, glibc 2.28 or later, libstdc++, `/bin/sh` and bash. Alpine and distroless images do not work.
- Pin the base by version, preferably by digest, and verify checksums of downloads.
- The container runs as the Worker's UID with HOME `/home/agent`, which starts empty. `/opt/plugin` must be treated as read-only. Setup must leave nothing in HOME, and installed files must be readable by any user.
- `setup` commands run in the repository directory as the image user. `APC_PLUGIN_ROOT` is the composed plugin root.
- **End setup with a check that exercises the real tool**, so that a broken combination fails the build instead of an Issue.
- Never put secrets in the repository or the image.

## MCP servers and persistent data

Declare servers in `mcp.json`:

```json
{
  "$schema": "https://agent-plugins.org/schemas/1.1.0/mcp.schema.json",
  "mcpServers": {
    "review": {"type": "stdio", "command": "./bin/review", "args": ["${PLUGIN_ROOT}/config.json"]}
  }
}
```

Worker expands `${PLUGIN_ROOT}` and `${HOME}`, and skips servers that use `${PLUGIN_DATA}`. A server that fails to start does not stop the job, so check that its tools appear. Prefer a command in `bin/` when a server adds nothing.

For data kept between runs, list home-relative directories under `mounts` in `apc.yaml`. All Profiles and runs share them, and the user must approve them. Omit `mounts` unless they are necessary.
