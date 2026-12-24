# Stop and resume a run

Press **Ctrl+C** once. Wait for `sxf` to interrupt the agents. Their terminals stay open in Herdr for inspection.
A second **Ctrl+C** exits `sxf` at once. Agents that have yet to receive the interrupt can keep working.

If a phase stops on its own, read the message. It says what stopped, whether agents may still be working, and what to do next.

## Resume or restart a phase

Use the checkout that started the run. Choose one command. The same options work with `sxf spec`.

| Goal | Example | Settings |
| --- | --- | --- |
| Continue where the run stopped | `sxf ticket 42 --resume` | Saved settings for the unfinished phase |
| Start a named phase with a new lead agent | `sxf ticket 42 --resume review` | Current workflow settings |
| Also reread the access files | `sxf ticket 42 --resume review --refresh-access` | Current workflow settings and [updated access](#refresh-agent-access) |

With a local run record, each command keeps the recorded release, workflow choice, and Herdr core.
This applies even if the checkout pin, issue relationships, or shell settings change.
`sxf` reports a different pin and downloads and verifies the recorded release if needed.
Both forms of resume keep the saved agent access scope by default. Later phases use the workflow settings read at resume.

If the lead agent already reported `done`, plain `--resume` checks the run worktree and advances without reviving agents to collect reports.
`sxf` lists outstanding work once per phase attempt. You can restart a named phase even after completion.
After completion, a start without `--resume` begins a new run with current settings.

## Keep the run record

Keep the Git-ignored record in `.sxf/runs/` and its adjacent `.active` file in the starting checkout.
The record includes phase settings, roles, the Herdr core, and environment variable names. It contains no values or transcripts.
The `.active` file identifies an unfinished run even if the selected core changes.

One supervisor at a time can run a given issue number in a checkout, across both `ticket` and `spec`.
The lock covers release selection, worktree preparation, and supervision. Independent clones have separate locks.
Start and resume through the updated `sxf` command. It keeps the lock when it hands a resume to v0.4.0.
Older executables launched directly can allow competing runs.

Use the workflow in the recovery message. If a record is damaged, `sxf` stops.
If records conflict, inspect the named files and agents in Herdr.
If a record is missing but Herdr still has live or lost agents, inspect the reported terminal and restore the matching record.

For an older record without a core identity, select the original core in your shell.
`sxf` checks for a terminal from the recorded phase attempt. If that check fails, inspect the record and the Herdr paths in the message.

## Start from a fresh checkout

Without a local record or local agents, GitHub can identify the run branch but cannot tell `sxf` which phases finished.
Name a phase to start with a fresh lead agent. For example, use `sxf ticket 42 --resume review`.

For any fresh start, `sxf` checks that the issue is open and reads GitHub's parent and sub-issue relationships before preparing the run branch.
The check also applies to `--adopt`, named starts without a record, and custom workflows.
If the lookup fails, `sxf` stops. If a ticket belongs to a spec, `sxf` warns and runs only the ticket.

If you choose the wrong workflow, `sxf` prints the [correct command](../README.md#first-run) with your `--adopt` and `--resume <phase>` options.
Check that the suggested workflow has the named phase.

### Adopt an existing run branch

Agents follow instructions on the run branch. If the remote branch contains commits outside the default branch's history, inspect them first.
Use the `git log` command that `sxf` prints. Only if you trust the changes, add `--adopt` before `--resume`.

```sh
sxf ticket 42 --adopt --resume review
```

This check applies when `sxf` creates the local branch. It reuses an existing local run branch without advancing it to the remote tip.
The run worktree lives at `<repo>-worktrees/<issue-number>/<run-branch>/`.

## Refresh agent access

Use `--resume <phase> --refresh-access` to reread `.sxf/config/access` and `.sxf/config/access.local`.
The recorded release must support the flag. The run keeps its ID, core, and release.
Later phases and sub-agents inherit the saved scope. Invalid settings or a failed save leave the previous record usable.

On a shared core, the flag changes only the agent access scope.
On a [dedicated core](access.md#dedicated-herdr-core), the flag also refreshes permitted shell values.
If `sxf` cannot confirm the core is free, it stops before launch.

For example, to rotate one credential for two tickets on the same dedicated core, use each ticket's actual phase name.

1. Press **Ctrl+C** in each running `sxf` command. Wait for work to stop, then exit the agents. Check for live terminals with the `hc ls` command that `sxf` printed for that core.
2. In the starting checkout, export the new value. Run `sxf ticket 42 --resume implement --refresh-access`.
3. Once ticket 42 starts, run `sxf ticket 43 --resume implement` in another shell. Both runs get new lead agents. Plain `--resume` cannot continue a lead agent you closed.

If variable names or writable folders changed, refresh access for **each** affected ticket or spec while the dedicated core is free.

## Inspect an interrupted agent

`SIGTERM` and `SIGHUP` stop a run the same way as **Ctrl+C**. Repeating either signal does not shorten the stop.
A run started with `nohup` still ignores `SIGHUP`.
Before a reboot, let `sxf` finish the stop. If Herdr stops first or at the same time, interruption labels can be missing or incomplete.

For an unfinished phase, `sxf` sends continue messages to interrupted agents.
The messages remind the lead agent to report a phase verdict and sub-agents to report to their parent.
If a continuation needs inspection, `sxf` identifies the terminal and holds messages to the affected parent and lead agent.
Independent sub-agents can still continue.

Use the `hc attach` and `hc label` commands that `sxf` prints for the original core.
Inspect the terminal before you retry a message. A successful `hc send` confirms the paste and submission, even with `started: false` or `started: null`.
Terminal status and turn numbers show activity without identifying its cause.
Herdr rejects a send to a blocked, missing, or finished terminal. A command that cannot start submits nothing.
A lost reply, a cancellation, or an exit before `sxf` records the result can leave submission uncertain.

| Interruption label | What happened |
| --- | --- |
| `interrupting` | `sxf` recorded an attempt before `hc interrupt`. If both label writes fail, it skips the interrupt and reports the terminal. |
| `ready` | Herdr confirmed the sub-agent stopped. An exit leaves no agent to continue. |
| `resuming` | `sxf` marked the attempt before sending the continue message. |
| `submitted` | Herdr confirmed submission. If clearing a sub-agent's label failed, the next resume clears it without sending again. |
| `true` | An older attempt left a label that needs inspection. |

If `sxf` asks for inspection, use the terminal activity to decide which label to set.

- If a sub-agent is working or needs no message, clear its `interrupted` label.
- If the lead agent is working or needs no message, set `interrupted=submitted`.
- If an agent still needs a message in an unfinished phase, set `interrupted=ready` and run `--resume` again.

## After a restart

When Herdr or the machine restarts, agent terminals end.
`sxf` calls an agent lost if Herdr reports `stopped_by_restart` or `server_stop`.

Plain `--resume` revives lost Claude Code, Codex, and Pi agents from their transcripts in new terminals in the same folders.
For an unfinished phase, this includes the lead agent, sub-agents marked `interrupted=ready`, and lost sub-agents with a submitted assignment but no report or mark.
It also includes idle parents that descendants need.

`sxf` restores parent links from the lead agent down. It continues interrupted agents from the deepest level up, even if a parent has exited.
A revived lead agent needs its own continue message even if the previous terminal received one.
Agents keep their names and reach their parent through `sxf agent`. The old terminals remain readable in Herdr.

These cases require special handling.

- For a lost sub-agent marked `interrupting`, `resuming`, `submitted`, or `true`, run the revive command that `sxf` prints. Inspect the new terminal and [update the label](#inspect-an-interrupted-agent).
- If an agent lacks a `transcript` label or `sxf` cannot read its start command, automatic revival fails. For a lead agent, use `--resume <phase>`. For a sub-agent, clear the interruption label with the printed command and run `--resume` again.
- If the lead agent already reported `done`, `sxf` skips revival for that phase.

A missing parent requires manual recovery. `sxf` holds each parent's continue message until its descendants are ready and pauses the lead agent until recovery finishes.

Pi gets a `transcript=pi:<id>` label at launch. A revived Pi agent keeps the same session ID, provider, model, and thinking level.
Codex creates its transcript after the first prompt. On macOS, `sxf` finds it with `lsof`.
If no transcript appears within 10 minutes, the terminal shows a warning and the agent gets no label.
