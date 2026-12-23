---
name: lumiqot-docs
description: Reference manuals for Lumiqot. Consult when setting up a development environment, or when you need to understand Issue Worker or Workflow specifications, troubleshoot Lumiqot, run commands automatically on repository or issue events (hooks), or publish services and APIs externally.
---

# Lumiqot documentation

Consult only the relevant reference when additional information is needed. Routine operations using known commands do not require reading these manuals.

These manuals describe the Lumiqot configuration for `{{ .Home }}`.

- For development environment setup and choosing a personal or team repository strategy, consult [Development setup](references/development-setup.md).
- For details about managed repositories, issue submission, `/ai` directives, branches, and dependencies, consult [Worker](references/worker.md).
- For running tests, long jobs, or one-shot AI requests outside an issue, consult [Runner](references/runner.md).
- For Python workflow design and SDK behavior, consult [Workflow](references/workflow.md).
- For script installation and service operation, consult [Distribution and operation](references/package.md).
- For task submission, authorization, and artifact validation, consult [Issues and artifacts](references/issues-and-artifacts.md).
- For running a command when a repository is pushed or an issue turn changes state, consult [Event hooks](references/hooks.md).
- For SDK subscriptions and event recovery, consult [JetStream subscriptions](references/jetstream.md).

- For troubleshooting stuck jobs, retained work, and repository renames, consult [Worker troubleshooting](references/worker-diagnose.md).
- Before publishing services or APIs externally, consult [Gateway publication](references/gateway-publish.md).
- For optional authenticated browser access to managed Gitea, consult [Gitea web access](references/gitea-web-access.md).

Execute CLI commands as argument arrays and use exit status and JSON / REST contracts. Issue writes require an explicitly authorized workflow caller. AI agents running inside Worker save results in the worktree and leave publishing and issue responses to Worker. Install trusted scripts and dependencies.
