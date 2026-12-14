# Share releases and pin each checkout

Linked worktrees need access to Saxby without a separate installation in each worktree, and an interrupted run may need an older release after an upgrade. Saxby verifies each download and stores releases side by side in the user's data directory. Each checkout pins the release for new runs in a tracked `.sxf/version` file, while an existing run keeps its recorded release on resume (ADR 0018).

## Considered options

- Keep the launcher in each checkout. It depended on a Git-ignored executable that linked worktrees lacked. Replacing that executable also changed what a recorded launch command would run.
- Replace a single shared executable on upgrade. Every worktree could find it, but an upgrade in one checkout would redirect recorded commands in all of them.
