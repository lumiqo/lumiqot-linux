# Local trials

Run these in the plugin directory. `apc build` includes uncommitted and untracked files that are not ignored, so no commit, push or installation is needed.

## Build and check without inference

```sh
image=$(apc build --json . | jq -r .image)      # apc-local/<identity>:<hash>
docker run --rm --user 4321:4321 "$image" my-command --help
```

Run the commands as an arbitrary UID as shown. This finds permission problems that root hides. Each change of contents gives a new tag, so read the image from the output every time.

Then check that the harness finds the skills. This starts Pi in the container and sends no prompt:

```sh
SKILL_DIR/scripts/trial.sh --image "$image" --work /tmp/my-agent-trial --check
```

`SKILL_DIR` is the directory of this skill's `SKILL.md`.

## Run one prompt

This uses inference. Get the user's permission first, as described in stage C.

```sh
mkdir -p /tmp/my-agent-trial      # put sample input files here
SKILL_DIR/scripts/trial.sh --image "$image" --live . --work /tmp/my-agent-trial \
  --harness pi --provider anthropic --model MODEL < prompt.txt
```

- `--live .` takes the skills from the working copy instead of the image. After editing a skill, run again without building. Commands, dependencies and setup still come from the image, so rebuild after changing those.
- The container, tools image and skill links match what Worker uses. Worker's own instructions, MCP servers and `mounts` are absent.
- Use the harness, model and effort planned for the Profile. Results from another model say little.
- The work directory keeps the output. Use a new one for each comparison, or an earlier result will influence the next.
- For a local model use `--provider ollama`.

Open the output yourself before judging it; the agent's own report is not enough. Keep the prompt fixed while changing the skill, and change one thing at a time. When the user dislikes a result, find out which expectation was missing and write it into the skill in general terms. Do not tailor the skill to the sample prompt.

## Try the complete agent in Worker

A Profile accepts a local image, so the whole agent can be tested before publishing:

```sh
jq -n --arg image "$image" '{harness:"pi", provider:"anthropic", model:"MODEL",
  runtime:"docker", network:"bridge", timeout:"30m", plugin:{image:$image}}' > /tmp/profile.json
lumiqot profile validate my-agent-dev < /tmp/profile.json      # saves nothing
lumiqot profile add my-agent-dev < /tmp/profile.json
```

Submit a small Issue labeled `my-agent-dev` in a repository made for tests, preferably on the managed Gitea. Worker creates the label within a few minutes of adding the Profile; wait for it before submitting. Worker commits and pushes the result to that repository. After a rebuild, run `lumiqot profile update my-agent-dev` with the new image and open a **new** Issue; an existing Issue keeps the image it started with.

Agree on the temporary Profile and repository with the user, and remove both afterwards. See [Release and update](release.md#clean-up).
