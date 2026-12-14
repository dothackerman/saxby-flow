# Keep interactive commands in the foreground process group

Git, GitHub CLI and SSH share the foreground process group with sxf so they can read from the terminal. Each `hc` call runs in its own process group so sxf can decide which calls must finish when the user presses Ctrl-C.

## Considered options

- Giving every command its own process group caused a silent hang on Linux. During `git fetch`, the system suspended SSH when it tried to read a passphrase from the terminal.
- Keeping every command in the foreground group would let Ctrl-C interrupt `hc run` before sxf learned the lead agent's terminal address. Without that address, sxf could leave the agent running.
- Reporting a suspended prompt and exiting could send the user's typed passphrase to their shell.

## Consequences

If the user presses Ctrl-C while the lead agent is starting, sxf gives `hc run` time to return the terminal address so it can interrupt the agents. A second Ctrl-C exits sxf immediately. Agents that have yet to receive the interruption can keep working.

The Codex transcript helper also runs in its own process group so it can keep looking for the transcript when the user interrupts the agent (ADR 0013).
