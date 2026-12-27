# Release and update

## Publish and install

1. Build once without links so that the lock names only published commits: `apc build --no-links`.
2. Commit everything including `.lumiqo/apc.lock`, and push to the agreed repository. Check that no secrets or trial output are included.
3. Install from the remote repository:

```sh
image=$(apc install --no-links --json github.com/OWNER/my-agent | jq -r .image)      # apc/<identity>:<hash>
```

Add `--version TAG` to install a tag. For long builds use `lumiqot plugin install IDENTITY`, which continues in the background, and read `lumiqot plugin status --json`.

### Repositories on the managed Gitea

`apc` always fetches `https://<identity>.git`, while the managed Gitea serves plain HTTP on a local port. Choose a made-up domain for the identity, for example `repo: gitea.internal/OWNER/my-agent`, and rewrite it for the command:

```sh
GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=url.http://127.0.0.1:3031/.insteadOf GIT_CONFIG_VALUE_0=https://gitea.internal/ \
  apc install --no-links --json gitea.internal/OWNER/my-agent
```

Use the actual Gitea URL. The rewrite is needed again for every install and for builds with such dependencies. Prefer a normal HTTPS host for plugins that others will install.

## Register the Profile

```sh
jq -n --arg image "$image" '{harness:"pi", provider:"anthropic", model:"MODEL",
  runtime:"docker", network:"bridge", concurrency:1, timeout:"60m",
  description:"When to choose this agent.", plugin:{image:$image}}' > /tmp/profile.json
lumiqot profile validate my-agent < /tmp/profile.json
lumiqot profile add my-agent < /tmp/profile.json
```

- `harness` is `pi` (with `provider`), `claude` or `codex`. `runtime` must be `docker`, and `image` must be absent.
- `description` is what other agents read when they choose a Profile for an Issue. State the purpose and the limits.
- Optional fields: `effort`, `gpu_access` to expose the GPU, `gpu` to wait for free VRAM before local inference, and `max_retries`.
- Exit status 3 means that the plugin asks for `mounts`. Show the directories to the user, and add `--approve` only after they agree.

Finish with one small Issue using the released Profile, within the permission from stage C.

## Update

```sh
apc build --update --no-links      # only to refresh dependencies
# commit and push, then
image=$(apc install --no-links --json github.com/OWNER/my-agent | jq -r .image)
lumiqot profile list | jq --arg image "$image" '."my-agent" | .plugin = {image: $image}' > /tmp/profile.json
lumiqot profile update my-agent < /tmp/profile.json
```

`update` replaces the definition, so edit the current one as above. Update every Profile that uses the plugin. Issues accepted earlier continue on their old image.

## Clean up

```sh
lumiqot profile remove my-agent-dev
lumiqot plugin list --json | jq '.[] | {image, profiles, issues, usageKnown}'
lumiqot plugin remove --dry-run IMAGE --json
lumiqot plugin remove IMAGE --json
```

Close the test Issues before removing the `-dev` Profile. Deleting a temporary repository leaves the `+local` sibling that Worker created for it. On the managed Gitea it is stored under another owner and name, such as `OWNER.local/gitea.REPO.local`. Report what remains and delete it only with the user's agreement. `lumiqot plugin remove` refuses images that Profiles or unfinished Issues use; do not override that with `--force`. Keep the previous release image until the new one has proved itself, since updating the Profile back to it is the rollback.
