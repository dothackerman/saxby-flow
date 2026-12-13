---
name: sxf-implement-spec
description: "Implement the spec of a run, one ticket at a time."
disable-model-invocation: true
---

The issue of the run is a spec. Its tickets are its sub-issues, and they describe how to implement the spec.

The issue tracker is GitHub issues, used through the `gh` CLI. Work closes through pull requests.

The **run branch** is the integration branch for the entire spec. The lead agent is responsible for getting each ticket's work onto it.

The tickets are not a list of steps. They are a **task graph** with blocking relationships between them. This means there is always a **frontier** of tickets which are ready to be grabbed.

Start every subagent with a fresh context window.

Communication to and from subagents should be sparse. Communicate primarily through **context pointers**: to the spec, tickets, research notes, and previous commits. Don't duplicate information already available via pointers.

**Implementer subagents** should be run in the background where possible for maximum concurrency.

Follow the repository's verification instructions for the current phase.

## Steps

1. Read the spec and tickets to understand the task graph.

2. (optional) Use an **exploration subagent** to conduct any exploration required by the tickets - relevant codebase files or external documentation. Ensure the exploration subagent can save files - it should save its markdown notes in a directory outside the repo, accessible by all future subagents. This lets **implementer subagents** focus on implementation rather than exploration.

3. Use a fresh **implementer subagent** for each unblocked ticket, each in its own worktree on its own branch. Create each ticket branch with `gh issue develop <ticket> --base <run branch>`, with the run branch quoted for the shell. Put each ticket worktree in `<worktrees folder>/<ticket branch>/`, where `<worktrees folder>` is the worktrees folder that your prompt names. Each implementer subagent:
   - confirms its worktree is based on the integration branch before starting, and resets onto it if not;
   - calls the Skill tool with `sxf-tdd`;
   - merges the integration branch tip into its own branch before reporting done

4. Once an **implementer subagent** completes, decide whether to merge its ticket branch into the run branch yourself or delegate the merge. To delegate, use `sxf agent start` with a suitable configured role if one is available, or supply `--model` and `--effort` directly. A configured `merger` role is one option. Give the delegate the ticket branch, run branch, and run worktree. Coordinate merges one at a time and verify that each ticket's changes are integrated into the run branch. Push that branch so new ticket branches can start from its current tip.

5. After the first successful merge, open a draft PR from the run branch, marked as closing the spec and its tickets. Leave the issues open. The PR closes them.

6. A ticket from this run unblocks its dependents only once its changes are integrated into the run branch. Start more **implementer subagents** as tickets become unblocked.

7. Leave the draft PR as a draft, and report the integration branch.

8. Once the tickets are integrated, clean up all **implementer subagent** worktrees. During clean-up, delete each ticket branch locally and on GitHub.
