# Keep foreground commands in the sxf process group

`herdrCommand` runs `hc` and `herdr-app` with `Setpgid`, so a Ctrl-C does not reach them. `command` runs `git`, `gh` and `ssh` in the group of `sxf`.

`phaseSupervisor.start` lets `hc run` finish after a Ctrl-C, because its answer holds the address of the lead agent. `phaseSupervisor.interruptAgents` then runs `hc label` and `hc interrupt`, and a second Ctrl-C must not kill them halfway. These calls never ask a question on the terminal. On cancel, `sxf` kills the whole group, and `waitDelay` bounds the wait.

`git`, `gh` and `ssh` stay in the group of `sxf`, because Linux stops a program outside the foreground group when it uses the terminal. A `git fetch` that asked for an SSH passphrase then stopped, and `sxf` hung with no message. A Ctrl-C that kills them loses nothing, because `sxf` does not need their answer to stop the agents.

## Considered Options

- A separate group for every child. The first version. It caused the hang.
- `Setsid`, or no prompts (`GIT_TERMINAL_PROMPT=0`, ssh `BatchMode`). Git fails at once with a raw message.
- Detect the stopped child and report it. Text the user typed then lands in their shell.

## Consequences

`Setpgid` does not exist on Windows. `GOOS=windows go build ./cmd/sxf` fails, so a Windows port needs its own file for this.

The detached Codex transcript helper in ADR 0006 also uses its own process group. It reads open file descriptors without terminal input and must survive a Ctrl-C sent to the agent while it waits for the transcript.
