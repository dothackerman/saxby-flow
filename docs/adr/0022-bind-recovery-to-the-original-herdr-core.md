# Bind recovery to the original Herdr core

Proposed for maintainer approval.

Herdr terminal addresses are local to a core. Even with the issue lock (ADR 0018), a supervisor on the wrong core could miss a working lead or interrupt an unrelated terminal. Saxby records the route and verifies the core ID on resume because a socket override can redirect the same session name.

One persistent dedicated core per starting checkout lets operators connect once and inspect overlapping runs independently of their desktop core. If restarting it might disrupt other work, a new run reuses the live core and warns that shell values may be stale.

A named restart with `--refresh-access` explicitly requests fresh shell values on the original dedicated core. An unfinished record alone cannot block it, or two stopped runs with expired credentials would block each other. Saxby must rule out live terminals, competing supervisors, unconfirmed launches and other runs' recoverable agents. On shared cores the flag changes only the agent access scope.

## Consequences

For records without a core ID, Saxby requires a terminal from the recorded phase attempt on the operator's selected core. If Saxby cannot verify the original core, both forms of resume stop.

Even a query can start a core with the wrong environment, so Saxby checks dedicated core ownership first. This depends on Herdr's `core.lock` and `core.json` formats.
