---
name: sxf-implement-spec
description: "Implement the spec of a run, one ticket at a time."
disable-model-invocation: true
---

The issue of the run is a spec. Its tickets are its sub-issues, and they describe how to implement the spec.

The issue tracker is GitHub issues, used through the `gh` CLI. Work closes through pull requests.

As lead agent, you are responsible for getting every ticket's work onto the **run branch**.

Start every sub-agent with a fresh context window. Run implementers in the background where possible so independent tickets can proceed in parallel.

Keep messages brief. Point sub-agents to the spec, tickets, research notes, and previous commits instead of repeating their contents.

Follow the repository's verification instructions for the current phase.

## Steps

1. Read the spec and tickets. Identify each ticket's blockers. A ticket is ready when every blocker in this run has been integrated into the run branch and every blocker outside the run is closed.

2. Optionally, ask an **exploration sub-agent** to research relevant code or documentation. Have it save Markdown notes outside the repo where all implementers can read them.

3. Start a fresh **implementer sub-agent** for each ready ticket, each in its own worktree on its own branch. Create each ticket branch with `gh issue develop <ticket> --base <run branch>`, with the run branch quoted for the shell. Put each ticket worktree in `<worktrees folder>/<ticket branch>/`, where `<worktrees folder>` is the worktrees folder that your prompt names. Give each implementer these instructions.

   - Confirm the ticket branch is based on the run branch before starting. Reset it onto the run branch if necessary.
   - Call the Skill tool with `sxf-tdd`.
   - Merge the run branch tip into the ticket branch before reporting done.

4. When an implementer finishes, decide whether to merge its ticket branch into the run branch yourself or delegate the merge. To delegate, use `sxf agent start` with a suitable configured role or supply `--model` and `--effort` directly. A configured `merger` role is one option. Give the sub-agent the ticket branch, run branch, and run worktree. Coordinate merges one at a time and verify that each ticket's changes are integrated into the run branch.

5. After the first successful merge, push the run branch and open a draft PR that closes the spec and all its tickets. Leave the issues open. The PR closes them.

6. After each merge, check which tickets are now ready. Push any local changes on the run branch before creating new ticket branches from it. Repeat steps 3 and 4 for the remaining tickets as they become ready.

7. Once all tickets are integrated, push any remaining commits on the run branch. Leave the PR as a draft.

8. Remove each ticket worktree and delete each ticket branch locally and on GitHub. Report the run branch.
