---
name: lumiqot-docs
description: Use the local Lumiqot manuals to submit Worker issues, configure execution directives, build Python workflows, consume issue events, and read Git artifacts.
---

# Lumiqot documentation

These manuals describe the Lumiqot configuration for `{{ .Home }}`.

- For managed repositories, issue submission, `/ai` directives, branches, and dependencies, read [Worker](references/worker.md).
- For Python workflow design and SDK behavior, read [Workflow](references/workflow.md).
- For script installation and service operation, read [Distribution and operation](references/package.md).
- For task submission, authorization, and artifact validation, read [Issues and artifacts](references/issues-and-artifacts.md).
- For SDK subscriptions and event recovery, read [JetStream subscriptions](references/jetstream.md).

Execute CLI commands as argument arrays and use exit status and JSON / REST contracts. Issue writes require an explicitly authorized workflow caller. AI agents running inside Worker save results in the worktree and leave publishing and issue responses to Worker. Install trusted scripts and dependencies.
