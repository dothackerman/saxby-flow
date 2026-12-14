# Keep run settings locally to resume across upgrades

A lead agent may need a role for the first time after an upgrade. Earlier launch commands cannot tell Saxby which model and thinking effort the user chose for that role. Saxby keeps a Git-ignored run record in the starting checkout and relies on herdr for terminal state and transcript references (ADR 0013).

## Considered options

- Read all settings again on resume. A newer release could interpret recorded commands differently, and a new sub-agent could gain access its lead never had.
- Freeze the entire workflow for the run. Users would have to start a new run to change the settings of a later phase.

## Consequences

With a local run record, both forms of resume keep the original Saxby release (ADR 0015) and agent access scope (ADR 0016). If the checkout pins another release, Saxby reports both versions. The allowed variable names and writable folders stay fixed. Each terminal supplies its own variable values (ADR 0004).

- If the recorded phase is unfinished, `--resume` continues it with its original skill selection, lead model, thinking effort and roles. Later phases use the workflow read at resume.
- `--resume <phase>` starts the named phase with a fresh lead agent and the current workflow settings. This also works after the run completes, until a new run replaces the record.

Within a checkout, a lock allows one supervisor at a time for each workflow kind and issue number. A crash releases the lock but can leave agents working. The unfinished run record prevents a fresh start from putting a second lead in charge of the same work. The user must choose how to resume.

Plain resume requires the record. Saxby stops if the record is damaged or if it is missing while live or lost agents for that work item remain in the checkout.

In a fresh clone, GitHub can identify the run branch but cannot tell Saxby which phases finished. The user chooses a phase to restart with that checkout's release, workflow and access scope. The branch adoption rule still applies (ADR 0003).
