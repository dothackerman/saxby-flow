# Give each run its own worktrees folder

A lead agent needs write access to the parent folder to create and remove ticket worktrees. Giving it access to `<repo>-worktrees/` would let it change files in other runs. For both harnesses, sxf puts the run worktree and its ticket worktrees under `<repo>-worktrees/<issue-number>/`, using the issue that started the run.

Every Codex lead agent gets write access to this folder. The phase's skill decides whether to create ticket worktrees ([ADR 0007](0007-phase-behaviour-is-written-in-the-skill.md)). This keeps sxf from having to recognise particular phases or skills. Sub-agents do not get the folder grant.

## Why the launcher also asks Git

In [issue #32](https://github.com/dothackerman/saxby-flow/issues/32), Codex left the index of a linked worktree read-only even when the repository's common Git directory was writable. Adding the worktree's own Git directory as a writable root let the agent stage and commit changes without an approval request.

One role command can start sub-agents in different worktrees. Only at launch does `sxf agent-env` know which worktree the herdr terminal uses. It asks Git for both directories with the same filtered environment the agent receives ([ADR 0004](0004-filter-the-environment-in-each-agent-terminal.md)). It adds the worktree's Git directory only when it is inside a common Git directory already granted to Codex. Otherwise the original grants stay in effect. Auto-review stays enabled.

## Consequences

- The lead agent can edit files in every ticket worktree of its run, including the `.git` pointers. All runs still share the common Git directory, including its configuration and hooks.
- Finish active runs before upgrading. Git can refuse to check out a run branch that is still in use at the old path. Moving the worktree alone leaves the old working folder in herdr's terminal record, which sxf uses to find and revive agents ([ADR 0006](0006-revive-lost-agents-from-transcript-labels.md)). sxf does not migrate old runs.
