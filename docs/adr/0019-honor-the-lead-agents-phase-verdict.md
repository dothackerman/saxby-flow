# Honor the lead agent's phase verdict even when sub-agents have work outstanding

In the pull request phase of spec #94, two sub-agents never reported. Saxby kept waiting after a third collected the evidence and the lead agent reported `done` twice. The lead agent decides whether outstanding work matters, so Saxby honors its verdict during the run and on resume.

## Considered options

- Keep both previous checks. During a run, Saxby waited for outstanding reports. On resume, ADR 0005 required recovery before advancing. These checks helped prevent overlooked work, but a single missing report could stall the phase indefinitely.
- Automatically stop every sub-agent on `done`. This could cancel work the lead intended to leave running.

## Consequences

After `done`, Saxby tells the user about unresolved work at both depths and advances only if the run worktree is clean. Remaining agents can still write after that check. The lead can explicitly stop their assignments before reporting completion (ADR 0020).

Plain resume honors a recorded `done` without reviving agents to collect outstanding reports. Restarting a phase by name starts a fresh attempt (ADR 0018). A `blocked` verdict stops the phase promptly and preserves the option to resume.

When resuming a phase without a `done` verdict, Saxby keeps the safeguard from ADR 0005. Herdr may accept a sub-agent's continue message just before Saxby stops. Saxby records the attempt before sending and the confirmation before clearing the attempt, so it can skip a confirmed send on retry.

If submission is uncertain, Saxby asks the user to inspect the terminal. It continues independent work where safe but waits for that uncertainty to be resolved before sending continue messages to the affected parents or the lead and resuming phase supervision. Deliberately stopped assignments stay stopped.
