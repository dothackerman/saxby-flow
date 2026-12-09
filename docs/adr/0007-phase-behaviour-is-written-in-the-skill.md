# What a lead agent does in a phase is written in the phase's skill

The prompt of a lead agent had two sources: the skill of the phase, and text compiled into the program. The program chose part of the compiled text by the name of the skill. The shipped skills stayed close to their originals in `mattpocock/skills`, so each instruction that sxf added went into the compiled text. A repository could not change that text. A phase with the repository's own skill got none of it, and nothing reported the loss.

The compiled text now holds only what every lead agent gets, whatever its skill. It names the issue, the run branch, the base ref and the worktrees folder. It gives the rules for herdr terminals and sub-agents, and it asks for the phase verdict. Every other instruction is in the skill. The program calls every skill the same way, with no argument, and decides nothing by the name of a skill.

A repository that edits or replaces a skill thus changes the whole behaviour of the phase. No text that the repository cannot edit contradicts the change. The shipped skills are now saxby-flow's own text and no longer stay close to their originals.

## Considered options

- Keep the instructions for one skill in the program. We did this, and dropped it. It kept each shipped skill a near copy, so a new upstream version cost a few re-applied lines. Issue #12 put the reviewer file lists into the program for that reason. A repository could not adjust any of it.
- Give each phase a prompt file that the repository owns, installed once like `.sxf/config/*.md`. The shipped skills would stay near copies. The behaviour of a phase would still be in two files, and the values that the program fills in would become a contract. Dropped.
- Keep the design, and report in the run output when a skill gets no text of its own. A repository still could not adjust the shipped behaviour. Dropped.

## Consequences

`sxf install` replaces every shipped skill. A repository that edits a shipped skill must keep the edit across an upgrade by its own means.

A run depends on four things that only a skill now says. The issue of the run stays open. The pull request of the run branch closes that issue, because ADR 0003 finds the run branch through it. Ticket branches are linked to their tickets and deleted at clean-up. Ticket worktrees are outside the run worktree. A skill that drops one of these makes a later phase or a resume fail. The README lists them, and the program does not check them.

The program is installed per computer and is not in Git. The skills are committed, and a run uses the skills that are on GitHub. After an upgrade, a run that starts before the replaced skills are pushed uses the old skills. The program does not check for that case.

The shipped skills are written for a run. A person who calls one by hand gets the same behaviour, such as the commit and the push in `sxf-code-review`.

A new version of an original skill can no longer be taken over by a copy.
