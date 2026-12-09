---
name: sxf-implement-spec
description: "Implement the spec of a run, one ticket at a time."
disable-model-invocation: true
---

The issue of the run is a spec. Its tickets are its sub-issues, and they describe how to implement the spec.

The issue tracker is GitHub issues, used through the `gh` CLI. Work closes through pull requests.

The goal is the entire spec implemented on a single **integration branch**, with every ticket resolved the way the issue tracker closes work.

The tickets are not a list of steps. They are a **task graph** with blocking relationships between them. This means there is always a **frontier** of tickets which are ready to be grabbed.

Start every subagent with a fresh context window.

Communication to and from subagents should be sparse. Communicate primarily through **context pointers**: to the spec, tickets, research notes, and previous commits. Don't duplicate information already available via pointers.

**Implementer subagents** should be run in the background where possible for maximum concurrency.

Follow the repository's verification instructions for the current phase.

## Steps

1. Read the spec and tickets to understand the task graph.

2. (optional) Use an **exploration subagent** to conduct any exploration required by the tickets - relevant codebase files or external documentation. Ensure the exploration subagent can save files - it should save its markdown notes in a directory outside the repo, accessible by all future subagents. This lets **implementer subagents** focus on implementation rather than exploration.

3. The run branch is the integration branch. Open a draft PR after the first merge in step 5 (a branch with no commits ahead of main can't open one), marked as closing the spec and tickets. Leave the issues open. The PR closes them.

4. Use a fresh **implementer subagent** for each ticket, each in its own worktree on its own branch. Create each ticket branch with `gh issue develop <ticket> --base <run branch>`, with the run branch quoted for the shell. Put each ticket worktree in `<worktrees folder>/<ticket branch>/`, where `<worktrees folder>` is the worktrees folder that your prompt names. Each implementer subagent:
   - confirms its worktree is based on the integration branch before starting, and resets onto it if not;
   - calls the Skill tool with `sxf-tdd`;
   - merges the integration branch tip into its own branch before reporting done

5. Once an **implementer subagent** completes, merge its work to the integration branch with a **merger subagent**.

6. If this changes the **frontier** of available tickets, kick off more **implementer subagents** to work on the new tickets. This allows for maximum concurrency.

7. Leave the draft PR as a draft, and report the integration branch.

8. Clean up all **implementer subagent** worktrees. During clean-up, delete each ticket branch locally and on GitHub.
