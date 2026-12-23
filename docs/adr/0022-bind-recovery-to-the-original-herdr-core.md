# Bind recovery to the original Herdr core

Proposed for maintainer approval.

Two Herdr cores can both have a terminal called `t1`. The current shell can also select an empty core while the old lead is still working. To preserve the single supervisor rule in ADR 0018 across shell and configuration changes, Saxby records the session, absolute socket, state directory root and core ID with the run.

## Considered options

- Rely on the session name alone. A socket override can route the same name to a different core.
- Query Herdr first and trust the answer. A query can start a core with the wrong environment. For a dedicated core, Saxby checks the checkout registration and Herdr state before explicit startup, then compares the answering ID with the identity on disk.
- Save the shell environment for recovery. This would leave a second copy of credentials on disk. After a crash the restarted core can instead receive current permitted values. A live core with dependent work keeps its environment.

## Consequences

Recovery depends on Herdr's `core.lock` and `core.json` formats. A change to those formats needs an interoperability check before an upgrade. When ownership is uncertain Saxby stops and gives the operator the paths to inspect.

Before launching a lead on a recorded core, Saxby writes the run ID to an adjacent `.active` file. It removes that file on completion. A missing or replaced run record can then be detected even when the selected core has no terminals for the issue. The marker contains no access settings or credentials.
