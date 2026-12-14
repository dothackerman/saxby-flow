# Recover checkout updates from a worktree journal

Proposed for maintainer approval.

An upgrade replaces skills, harness links and the pin in several directories. A process can stop between any two replacements. Before the first replacement, setup records the affected paths in the worktree's Git metadata. Each installer takes the same worktree lock and restores pending changes before it reads the pin. Renaming the journal to its cleanup location marks completion so an interruption during cleanup cannot undo a successful upgrade.

## Considered options

- Saving originals in memory would handle ordinary write failures but lose the originals on process exit.
- A fixed backup directory inside the checkout could collide with project files or appear in a commit. Git metadata keeps recovery files out of the index and gives each linked worktree its own journal.
- Moving files across filesystems requires a copy and a separate deletion. When Git metadata lives on another filesystem, setup records a randomly named staging directory under the checkout root and ignores its contents before moving any files into it. This keeps each replacement on one filesystem so a rename can complete atomically.

## Consequences

A later installer may be the first process to read an interrupted upgrade's journal. Changes to the journal format must account for pending migrations from earlier releases.
