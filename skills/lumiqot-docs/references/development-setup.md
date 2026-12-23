# Development environment setup

Help the user choose a development style before configuring repositories. This is an interactive consultation, not a mandatory installation checklist. Prefer a simple setup that preserves autonomous Issue-driven development and respects the user's existing environment and team rules.

## Understand the environment

Inspect existing repositories, remotes, working-tree status, CLI authentication (`gh auth status`), and Worker configuration before asking questions. Do not expose credentials. Consult [Worker](worker.md) for the actual repository discovery, authorization, branch, and issue submission rules.

Ask only what remains unclear: whether development is personal or collaborative, whether a repository already exists, where changes should be published, and whether review or organizational restrictions apply. Explain the proposed repository layout and obtain agreement before creating repositories, changing settings or permissions, or publishing code. Do not assume that company code may be copied to a personal account, local artifact store, or external AI provider.

## Personal development

Prefer a repository owned by the user (or Managed Gitea when appropriate). Reuse existing repositories where possible. For a new project, agree on the host, visibility, name, and initial branch; initialize and publish it, then register it with Worker according to the current configuration. Check issue support, authorization, and exactly one matching Profile label (`lumiqot profile list`). Use ordinary Issue-driven development with Worker integrating and pushing changes directly to the agreed branch. Use `/ai branch` for experiments according to the current Worker manual; prepare branches explicitly when a particular starting commit is required.

## Team development

Follow the team's repository and review policy. When permitted, recommend a personal fork as the autonomous development repository rather than requiring a PR for each Worker issue. Worker can integrate successive issues into the fork while the team reviews a separate submission branch. This keeps Worker completion and `/ai needs` independent of upstream review latency.

If the organization prohibits forks, use an explicitly approved writable development branch or repository instead, with the team's agreed PR process. Do not bypass branch protection or approval requirements. If no safe writable destination is available, explain the limitation rather than enabling automatic publication to the team repository.

### Set up a GitHub fork

The following examples use `example-org/project` as the team repository and `example-user/project` as the authorized fork. Replace all example names and branch names with actual values. Check that the organization allows the fork, its visibility and destination, and the intended AI processing. Reuse an existing fork if suitable.

```sh
gh repo fork example-org/project --clone
```

Inspect `git remote -v` and ensure `origin` points to the fork and `upstream` to the team repository; configure missing remotes only after checking the actual URLs. Enable Issues on the fork if necessary and authorized (`gh repo edit example-user/project --enable-issues`). Register the fork, not the upstream repository, with Worker using its configured discovery or explicit registration method. Check the label and author authorization. For multi-repository work, verify that every writable destination is approved; do not implicitly connect upstream repositories as writable. Check whether +local storage is permitted for the team's data.

### Develop and submit changes independently

Use the fork's agreed integration branch (main in these examples) for ordinary Worker issues. Once a coherent change is ready for review, inspect the diff against upstream, choose the intended commit, and publish a dedicated submission branch. Do not submit the moving integration branch directly unless the user explicitly wants subsequent commits included.

```sh
git fetch origin
git fetch upstream
git log --oneline upstream/main..origin/main
git diff upstream/main...origin/main
git push origin origin/main:refs/heads/submit/feature-a
gh pr create --repo example-org/project --base main \
  --head example-user:submit/feature-a --title 'Feature A' --body-file pr.md
```

Prepare `pr.md` with the actual scope, tests, and limitations. The example submits all changes in the selected snapshot; if it contains unrelated work, prepare a clean branch from the appropriate upstream base and select only the intended changes. Verify the diff before publishing and obtain authorization for the PR. Do not overwrite an existing submission branch accidentally.

Worker may continue integrating changes into the fork while review proceeds. For review feedback, discuss the changes with the user, create authorized follow-up issues targeting the submission branch when appropriate, and integrate accepted fixes back into the fork's development branch without losing later work. Review and PR submission are interactive-agent responsibilities, not a new Worker execution mode.

### Synchronize with upstream

Inspect divergence before synchronization. For ordinary merge-based upstream integration, coordinate with Worker and use a clean checkout:

```sh
git fetch origin
git fetch upstream
git switch main
git merge --ff-only origin/main
git merge upstream/main
git push origin main
```

Resolve conflicts deliberately; do not force-push or rewrite a shared development branch while Worker may be using it. Squash or rebase merges upstream may leave equivalent changes with different commit identities. Inspect the actual history and diffs before choosing how to reconcile or prepare the next PR. Do not blindly reset the fork to upstream or discard unpublished changes. If necessary, coordinate a pause and agree on a reconciliation plan with the user.

## Finish setup

Confirm the chosen repository and branch, Worker access, issue submission route, and publication destination. Explain how the user can ask the AI to propose improvements, submit issues, inspect results, and (for teams) prepare a PR. Offer a small, authorized first task to verify the setup. Report any missing permissions or configuration rather than claiming the environment is ready without evidence.
