# Recover checkout updates from a worktree journal

An installer can stop while replacing shipped skills, harness links and the checkout's release pin (ADR 0015). The pin itself may be missing, so each installer takes a per-worktree installation lock and recovers any interrupted update before reading the pin. Before replacing files, Saxby records the affected paths in a journal in that worktree's Git metadata.

## Considered options

- Keep the originals in memory. This would allow rollback after a write error, but the originals would disappear if the installer exited.
- Use a fixed backup directory in the checkout. It could collide with project files or end up in a commit. Git gives each worktree its own place for recovery files outside the index.
- Copy files between filesystems and delete the originals. An interruption could leave a partial copy. When Git metadata lives on another filesystem, Saxby uses a randomly named staging directory under the checkout root. It records the directory in the journal and tells Git to ignore its contents before moving files there. This keeps each rename on one filesystem.

## Consequences

After all replacements succeed, Saxby commits the update by renaming the journal from pending to cleanup. If the installer stops after replacing the last file but before that rename, the next installer restores the previous checkout. If it stops after the rename, the next installer finishes cleanup and keeps the update.

A newer release may be the first to read a journal left by an older installer. Changes to the journal format must preserve recovery of pending updates from earlier releases.
