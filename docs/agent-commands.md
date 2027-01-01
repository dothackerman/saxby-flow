# Agent commands

Run `sxf agent --help` inside an agent terminal to see the commands available at your depth in the phase.
The lead agent is at depth 0. Its sub-agents can delegate once more. Sub-agents at depth 2 cannot delegate.

## Start a sub-agent

Only the lead agent can list and use the [roles configured for the phase](workflows.md#change-the-phases).
A role selects the harness, provider, model, and thinking effort.

```sh
sxf agent start --role reviewer "Review the changes"
```

Without a role, supply both `--model` and `--effort`.
For Claude Code and Codex, the [model name selects the harness](workflows.md#choose-a-model).
For Pi, the sub-agent inherits the parent's harness and provider, even after a revive.
Pass the exact model ID, including any colons, and the thinking level.
For example, a Pi agent that uses GitHub Copilot can run this command.

```sh
sxf agent start --model mai-code-2-flash --effort medium "Review the changes"
```

Use `--name` to choose a sub-agent name and `--cwd` to set the working folder.
Assignments, reports, follow-up assignments, and messages each accept up to 32,768 UTF-8 bytes.
Use `--stdin` for multiline text. Put `--` before text that looks like an option, as in `sxf agent done -- --stdin`.

`sxf agent start` prints the name, then confirms terminal creation, readiness, and assignment submission separately.
If readiness times out, the command fails before it submits the assignment.
If Herdr says the terminal output has not settled and confirms it typed nothing, Saxby waits briefly and retries in the same terminal up to twice.
If the command still reports a rejection or an unsubmitted assignment, start a replacement with a new name.
If submission is uncertain, inspect the attempt before you repeat the work.

## Inspect work

The lead agent can inspect both depths in the current phase attempt, even after a parent finishes.
A sub-agent at depth 1 can inspect its own sub-agents.

| Command | Result |
| --- | --- |
| `sxf agent status` | Names, parents, delivery evidence, confirmed failures, and current and previous reports |
| `sxf agent wait [--timeout SECONDS]` | The same information after activity or a timeout |
| `sxf agent read NAME` | Recent activity for the named sub-agent |
| `hc get TERMINAL --json` | Terminal labels for a parent relationship that needs repair |

Herdr sends error and exit notices to the terminal that delegated the work.
If a new terminal replaces it, the supervisor checks for confirmed failures and notifies the revived parent.
A harness error or a final exit without a report confirms failure. A startup timeout alone leaves the cause unknown.

## Send a message or follow-up assignment

Messages leave assignments and reports intact. Only the immediate parent can give a follow-up assignment.
Wait for confirmation of the original submission before you send a message or follow-up assignment to a sub-agent.

| Command | Who can use it |
| --- | --- |
| `sxf agent message 'update'` | A sub-agent reporting progress to its parent |
| `sxf agent message --to NAME 'question'` | The lead agent asking a sub-agent at either depth |
| `sxf agent message --lead 'your reply'` | A sub-agent replying to the lead agent |
| `sxf agent send NAME 'task'` | The parent assigning more work to its sub-agent |

The question includes the reply command. A successful send confirms submission. Check activity to see whether the recipient acted on it.

## Report a result

Use `sxf agent done` when the work is complete. If you cannot continue, run `sxf agent blocked 'reason'`.
Include the reason for a blocker. For a longer report, link to a shared file.

`sxf` records each sub-agent's report before it notifies the parent.
Repeating the same report after confirmed submission sends no second notification.
If submission is uncertain, check the recorded findings before you act on them.

A depth-1 sub-agent can finish with work outstanding. Its report lists unresolved sub-agents for the lead agent.
Depth-2 reports go to the lead agent once the parent reports `done` or `sxf` confirms the parent failed.
If the parent is missing, lost, or ambiguous without that evidence, `sxf` keeps the report for inspection.
Progress messages still go to the parent.

### Phase verdict

The lead agent's report is the phase verdict. A `blocked` verdict stops the phase with the reported reason.
Resolve the blocker and [resume the run](resume.md).

When the lead agent reports `done`, `sxf` lists outstanding work at both depths.
The run advances once the run worktree is clean. Remaining agents can still write after that check.
Late reports stay in the original phase attempt, even after a named restart. They send no notification and leave the verdict unchanged.

## Stop or remove a sub-agent

The lead agent can stop or remove sub-agents at either depth.
A depth-1 sub-agent can stop or remove its own sub-agents.

- `sxf agent stop NAME` cancels the assignment and any work it delegated. If cancellation is pending, inspect activity with `sxf agent read NAME` and repeat `stop` for the same name. A resume leaves cancelled work stopped. The parent can give a stopped sub-agent a new assignment with `sxf agent send`. This can reopen an ended terminal from its transcript.
- `sxf agent remove NAME` removes a sub-agent after a confirmed failure. First resolve any work it delegated. Inspect active sub-agents or stop their assignments. A removed sub-agent receives no further assignments and takes no part in a resume. Its name stays reserved until the next phase attempt.

Use `status` and `wait` to see existing reports and evidence of removal. Use `read` to inspect terminal history.
