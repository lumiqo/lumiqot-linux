---
name: lumiqot-agent-builder
description: Create a custom agent for the Lumiqot Issue Worker, from finding existing Agent Plugins to building the plugin image with apc and registering a Profile. Use when the user wants a new specialized agent or Profile, wants to package skills, commands or MCP servers for Worker, or wants to change, test or update an existing plugin agent.
---

# Build a Lumiqot agent

An agent is a Worker **Profile** (harness, model, limits) that runs an **Agent Plugin image** (skills, commands, MCP servers and their environment). `apc` builds the image from Git repositories. The Profile name is the Issue label that selects the agent.

Work through the three stages in order. Skip what is already settled, for example the search when the user names the plugin to change.

## A. Design: reuse before building

First state in a sentence or two what the agent must do, what it receives, and what a good result looks like. Ask only what you cannot infer. Then stop at the first level that satisfies this:

1. **Installed**: an existing Profile, or a new Profile on a plugin image that is already installed.
2. **Own repositories**: a repository with `.lumiqo/apc.yaml` or suitable skills that is not installed yet.
3. **Public**: a skill or Agent Plugin on the web.
4. **Build**: a new plugin, usually combining parts found above with a small skill of your own.

Commands and selection criteria are in [Finding existing parts](references/find.md).

Report the closest candidates with what each one lacks, and propose one plan: which parts to use, what to write, the environment, the harness and model, the repository location and visibility. **Get the user's agreement before creating a repository or adding third-party code.** A plain skill in one repository's `.lumiqo/skills/` is enough when only that repository needs it and no special environment is required; say so instead of building a plugin.

## B. Implement and iterate locally

Follow [Writing the plugin](references/plugin.md). Expect several rounds: the first version often runs correctly yet is not what the user had in mind. Nothing needs to be pushed or installed during this stage. Use the cheapest loop that covers the change:

| Changed | Loop | Tokens |
| --- | --- | --- |
| Commands, setup, dependencies, environment | `apc build`, then run the command in the image | none |
| Whether skills are found | `scripts/trial.sh --check` | none |
| Skill text | `scripts/trial.sh --live DIR` without rebuilding | yes |
| MCP servers, mounts, the complete agent | a temporary `-dev` Profile on the local image | yes |

Details are in [Local trials](references/trial.md). Show the user actual output early, and change the skill according to their reaction rather than patching the output by hand.

## C. Test with a real task

1. Choose a small theme that exercises the agent's main purpose and whose result the user can judge at a glance. Write down the pass criteria before running.
2. **Ask for permission before the first run that uses inference**, including trials in stage B. State the theme, harness and model, the number of runs, the time limit, and what is consumed: subscription quota or API tokens, or local GPU time. Permission covers the runs you described; ask again to go beyond them.
3. Run it, check the criteria yourself, and show the user the result. Also check that the agent used the intended skills and commands, since a capable model can succeed without them.
4. If it falls short, return to stage B.

Then publish, install and register the final version, and clean up, following [Release and update](references/release.md).

## Rules

- `apc` runs setup commands and Dockerfiles from every dependency. Read third-party repositories before building them.
- Never pass `--approve` to `lumiqot profile` on your own. It grants the plugin's `mounts` read and write access to the user's home directories. Show the listed directories and let the user decide.
- `lumiqot profile update` replaces the whole definition. Start from the current one.
- Pushing changes nothing for existing Profiles. They keep the pinned image ID until they are updated.
