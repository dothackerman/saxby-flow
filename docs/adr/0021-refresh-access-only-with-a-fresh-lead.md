# Refresh access only with a fresh lead

A run can stop because its agents lack a variable or writable folder. A running lead keeps the environment and write permissions it received at launch. Changing access for its next delegate would give two agents in the same attempt different permissions.

Saxby therefore accepts an explicit access change only when a named restart creates a fresh lead. Saving the new scope and attempt together gives that lead, its delegates and later phases the same access settings, even after a supervisor restart. This exception leaves the supervision and release rules in ADR 0018 in place.

## Considered options

- ADR 0018 originally froze access for the entire run. Correcting a missing permission required a new run even when the operator was ready to restart the phase.
- Reading access files on every named restart could grant permissions from an unrelated checkout edit. Requiring an explicit flag keeps the existing default.
