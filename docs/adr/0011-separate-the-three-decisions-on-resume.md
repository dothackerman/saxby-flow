# Keep run settings locally to resume across upgrades

After a restart, a lead may need a role that no sub-agent has used yet. Once role commands leave the prompt (ADR 0014), recorded start commands alone cannot tell us which model the user chose for that role. We will keep a local run record in the starting checkout, ignored by Git, and leave terminal state and transcript tracking with herdr (ADR 0013).

## Consequences

The program version, workflow settings and agent access scope have different reasons to stay fixed.

- The run keeps the version of sxf that started it. An upgrade can change how sxf interprets a recorded command. When the repository pins a different version, sxf reports the difference and uses the recorded version for that run.
- A continuing phase keeps its skill selection, lead model, thinking effort and configured roles. A fresh phase uses the workflow settings read at the start of the current invocation. Restarting a phase by name therefore lets the user deliberately apply new settings.
- The agent access scope stays with the run (ADR 0008). Otherwise a new sub-agent could gain access that its continuing lead lacks. The scope fixes variable names. Each terminal supplies the values (ADR 0004).

Starting the same work item again while its run is unfinished could leave two leads directing the same work. A lock lets only one supervisor control the run at a time. The record survives the supervisor, so even after a crash a new start must give way to an explicit resume. A completed record remains available for a deliberate phase restart until a new run replaces it.

Plain resume requires the local record. A damaged record, or evidence of local agents whose record is missing, stops recovery. On a different machine, GitHub can identify the pushed branch but a draft pull request cannot tell us which phases finished. The user chooses a phase to start afresh with that checkout's settings and access scope. The adoption rules of ADR 0003 still apply.
