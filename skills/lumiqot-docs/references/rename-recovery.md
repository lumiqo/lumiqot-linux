# Repository rename recovery

Use this procedure when a source repository was renamed/transferred, persistent-local storage still has its old name, or reuse of an old source name causes a companion collision. It supports investigation and authorized manual repair; it does not authorize a source rename, job replay, new issue comment, or unrelated deployment. Carry out repairs already requested by the user without asking again for the same authorization.

Discover the actual deployment using [inspection.md](inspection.md). Derive paths, provider names, ports and service commands from that deployment. Check its implementation/schema before applying these instructions: name handling and cache paths can change between versions.

## Establish which problem needs repair

There are three distinct operations:

| Operation | Expected behavior in current Worker implementations; verify the installed version |
| --- | --- |
| Source rename | Job/conversation identity uses the numerical repository ID, for GitHub as well as Gitea. Worker records the current name per ID in `<state_dir>/repository-names.json`. After a rename within the same owner it moves the bare cache, the human clone and saved job references by itself once no job is running; until then the repository is listed as blocked with a pending rename. Older versions derive GitHub identity from `owner/repo#issue` and have no such file; there, new-name intake can create a separate job for an existing issue. |
| Source transfer to another owner | Not followed. The repository stays blocked until its state is moved manually. |
| Reuse the existing persistent local from the new source name | The registry key uses provider, source instance and numerical repository ID. The same source ID should reuse its companion and update registry `source`; keeping the old companion name is normally functional. A different ID means another repository, even if its name matches. |
| Rename the internal persistent-local repository | Optional for naming consistency, or useful to free a derived name for another source. This requires coordinated changes to Gitea, the registry and Git configuration. `gt repo rename` leaves the Worker registry unchanged. |

First determine whether the new source already works and the companion is reused. Do not perform an internal rename solely because its name differs when the user only requested diagnosis. Do not rename the source again as a side effect of fixing its companion.

## Inspect identities and references

Record the following before proposing or executing changes:

- Source provider, old/new full names and immutable repository ID. For Gitea also record the instance ID. API redirects or matching names alone are insufficient evidence of continuity. Confirm current installation, execution eligibility, ownership/access and branch settings; a transfer can change them.
- The effective `gitea.data_dir` and its `persistent-local.json`. Find the entry by source identity, then record its `source`, internal `name`, repository `id` and `instance`. Verify the remote companion's ID, instance, ownership, private status and description marker against the registry. Keep credentials and marker values out of reports.
- Destination availability both in Gitea and in the registry/cache. An occupied target must not be overwritten, adopted or merged by name. An old name reused by a different source must retain its distinct ID and data.
- Managed bare caches, standalone human clones and linked worktrees for both names. Inspect `origin` fetch/push URLs, LFS endpoint/storage configuration, identity marker, all refs and relevant heads, worktree registrations, and uncommitted/local-only work. Human `source+local` paths can already use the new source name while the internal repository still uses the old name; both old and new clones can coexist.
- References to both source names and companion names in saved jobs/workspaces/publications, conversations, inbox/outbox, claims/blocks and active manifests/configuration. Search structured fields, not just the primary job's repo column: another repo's job may include the affected repo as a workspace member. Summarize affected IDs and phases without dumping issue/comment bodies.

Source fields may already have been updated by normal synchronization. A stale clone or an old completed job is not proof that migration failed. Preserve historical records and retained recovery work unless they actually need changing for the authorized repair.

## Choose the repair scope

The straightforward companion rename applies when its identity is verified, the destination is free, no execution or unresolved publication uses it, and no durable job/workspace/delivery/claim record needs its old name. Recheck these conditions after stopping Worker. Old completed source-only records can remain historical; they do not require renaming the companion's saved references when there are none.

If there are active worktrees, uncertain processes, reservations, undelivered output or partial publication, inspect the retained candidates and their actual remote state first. Complete the supported finalization/cleanup or develop a repair plan specific to those records. Do not force that case through the simple companion rename, clear claims/blocks, or change phases to make it runnable.

For source job/conversation migration, inspect how the installed version derives `Issue.ID()`, turn IDs, conversation/inbox/outbox keys, authorization bindings and scheduler ownership. Changing only `issue.repo` or recomputing job IDs can orphan state or duplicate execution/delivery. Check for intake under both names and reconcile preserved work before allowing further execution. Avoid global string replacements in SQLite, archives, patches or session context. A verified companion rename does not establish source job continuity.

If identity, destination ownership or the outcome of a remote change remains unresolved, stop further mutations and report the concrete conflict. A network timeout is not proof that a rename failed. Inspect by immutable ID before retrying or rolling back. Do not delete/recreate a repository to obtain the desired name.

## Perform a coordinated companion rename

1. Record the intended service state. Drain Worker through the deployed lifecycle/control interface, wait for active operations to finish, stop the service, and verify that its process has exited. Admission also covers polling/synchronization, so an empty running-job query alone is insufficient. A drain timeout does not authorize killing work. Other services may remain running if using Worker-specific maintenance; bundled lifecycle commands affect the whole application.
2. Recheck affected state and worktree registrations. Take a consistent SQLite backup with the backup API, save the registry and Git configs, and preserve the affected bare repository's refs/objects/LFS data and identity marker. Record old/new names, URLs, paths and pre-change heads/refs in a maintenance manifest outside active repo/workspace directories. Keep backups private. Acquire the maintenance locks used by the installed deployment where applicable.
3. Confirm the managed Gitea connection and supported flags with `gt repo rename --help`. Run it as the Worker user from an accessible directory; inherited root working directories can cause `stat .: permission denied`. Use the explicit internal Gitea slug, not the source GitHub name. A typical command is:

   ```sh
   gt repo rename "$new_internal_repo_name" --host "$gitea_url" --user lumiqo --repo "$old_internal_slug" --no-input --yes
   ```

   These variables must come from the inspected plan. Avoid flags that change privacy, branch or other settings. Read the renamed repository back and confirm its numerical ID, instance, private status and marker have not changed. Persist the confirmed step in the maintenance manifest.
4. Move the companion bare cache to the path expected for its new internal name, preserving refs, objects, LFS data and identity marker. For the simple procedure there must be no linked worktree to repair. Do not move the ordinary source cache as an incidental part of this step. Preserve old source caches and historical recovery refs.
5. Update the specific registry entry's internal `name`, retaining the source identity key, numerical IDs and marker. Ensure `source` is the verified current source full name. Write atomically with the original ownership and private permissions. Do not change the ID/marker to bypass an identity mismatch.
6. Update the companion bare cache and each affected standalone clone's explicit Git config: `remote.origin.url`, any explicit push URLs, `lfs.url`, `lfs.pushurl`, `remote.origin.lfsurl`, `remote.origin.lfspushurl`, and `lfs.storage` when its directory moved. Change only values belonging to the affected repository. Keep human-clone LFS storage pointing at that clone's own storage. Inspect hooks or other configuration containing moved absolute paths. Preserve dirty files, local commits and existing clone directories; do not reset, clean or delete them. Update retained old-name companion clones' connection settings too if they are still intended to work.
7. Verify the postconditions below before resuming work. Record which steps completed so recovery can distinguish a failed request from an already applied rename.

Order these changes according to the installed implementation while Worker is stopped; they are not one atomic transaction across Gitea, files and SQLite. If a failure occurs, inspect the actual remote identity and completed steps, then either finish the plan or reverse the confirmed changes while maintenance remains in effect. Restore files/configs and the remote name consistently; restoring only the registry is insufficient. If consistency cannot be established, keep Worker stopped and report the retained backup and remaining steps. Once consistent, restore its intended service state, including clearing/resuming any drain marker through the supported interface. Do not start a service that was intentionally stopped before maintenance unless requested.

## Verify and report

- New-name source discovery and access are valid. For the companion, the source registry key, Gitea ID/instance/marker and private status still match; the new name and origin URL agree across the remote, registry and affected caches/clones.
- All saved refs and relevant heads match the pre-change snapshot. Check remote `main` with authenticated read-only Git access and compare against its own pre-change value; local main may intentionally differ. Verify LFS endpoint/storage paths and object preservation. Renaming does not justify pushing local-only commits to make heads equal.
- Clones retain their pre-change HEADs and worktree changes. No new companion or duplicate job was created as a side effect. Required live references resolve; preserved historical names are identified as historical.
- Restarted Worker reaches `ready` with draining cleared and the intended service health restored. Wait for initial synchronization; process `active` alone is insufficient. Recheck the registry and logs after synchronization to ensure no mapping was recreated/reverted. When using the test deployment, finish with its `--check` mode. Do not launch an extra `once`/`poll` or post an issue comment just to test a rename.

Report the repaired deployment, source/internal names, identity and data-preservation checks, backup location, service state, and any intentionally retained historical references or unresolved job migration. Distinguish verified read access and healthy synchronization from an untested future job/publication; do not claim execution continuity from service health alone.
