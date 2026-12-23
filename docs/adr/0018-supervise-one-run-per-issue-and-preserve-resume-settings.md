# Supervise one run per issue and preserve resume settings

Ticket and spec share the same branch and worktree for an issue. Saxby locks the issue in the starting checkout and keeps the workflow in the run record.

A lead agent may need a role for the first time after an upgrade. Earlier launch commands cannot tell Saxby which model and thinking effort the user chose for that role. Saxby keeps a Git-ignored run record in the starting checkout and relies on herdr for terminal state and transcript references (ADR 0013).

## Considered options

- ADR 0011 locked each workflow separately. That allowed a ticket lead and a spec lead to direct the same worktree at once.
- Read all settings again on resume. A newer release could interpret recorded commands differently, and a new sub-agent could gain access its lead never had.
- Freeze the entire workflow for the run. Users would have to start a new run to change the settings of a later phase.

## Consequences

With a local run record, both forms of resume keep the recorded Saxby release (ADR 0015). If the checkout pins another release, Saxby reports both versions. Both forms also keep the saved agent access scope (ADR 0016) by default. Each terminal supplies its own variable values (ADR 0004).

- If the recorded phase is unfinished, `--resume` continues it with its original skill selection, lead model, thinking effort and roles. Later phases use the workflow read at resume.
- `--resume <phase>` starts the named phase with a fresh lead agent and the current workflow settings. This also works after the run completes, until a new run replaces the record.

`--resume <phase> --refresh-access` explicitly replaces the saved access scope for a fresh phase attempt in ticket and spec (ADR 0021). Saxby rereads the shared and local access settings in the starting checkout. It applies additions and removals to the allowed variable names and external writable folders and preserves required worktree access.

Saxby shows the effective names and folders without exposing values. It saves the new scope with the fresh attempt before launching the lead. Later phases and delegated agents inherit that scope. Invalid settings or a failed save leave the previous record usable and prevent the launch.

The refresh preserves the run ID, recorded Saxby release and original Herdr core. Only a named restart can use the flag, and the recorded release must support it. Upgrading the checkout pin leaves the recorded release in force.

Both forms of resume verify the core in the run record before using terminal state to make recovery decisions. For a legacy record without a core identity, a terminal matching the recorded run and phase attempt on the selected core establishes that this is the original core. The operator can select that core in the shell before resuming. Delegated agents use the socket Herdr gives their terminal, and recovery instructions include the recorded route.

Within a starting checkout, the lock allows one supervising process per issue number across ticket and spec. Both forms of resume can still hand off to v0.4.0, which validates the original workflow lock. The issue uses a POSIX record lock, which survives exec and ends with the supervising process even if an older release passed the file descriptor to a child. Updated executables also take both workflow locks to detect supervisors started directly through v0.4.0. A crash can leave agents working. The unfinished record keeps the workflow bound to the run and tells the user which command to resume.

Plain resume requires the record. Saxby stops on conflicting or damaged records or when a missing record leaves live or lost agents unaccounted for in the same checkout.

In a fresh clone, GitHub can identify the run branch but cannot tell Saxby which phases finished. The user chooses a phase to restart with that checkout's release, workflow and access scope. The branch adoption rule still applies (ADR 0003).
