# Keep assignments with the parent and let the lead agent intervene

An implementer may report `done` while an investigator is still working in the ticket worktree. The lead agent needs to know this before merging the branch or removing the worktree. The lead can inspect, message and stop sub-agents at either depth, while only their parent can give them follow-up assignments.

## Considered options

- Limit contact to direct sub-agents, as in ADR 0014. The lead would depend on an implementer who might already have exited.
- Let the lead assign more work directly to the investigator. Two agents could give it competing assignments and each expect the result.
- Make the investigator decide whom to notify. Its parent could finish between the check and delivery.

## Consequences

The skill decides what to delegate (ADR 0007). Agents coordinate through `sxf agent` so they can work without knowing herdr commands or terminal addresses. Saxby disables native delegation in the harnesses it starts or revives. Limiting delegation to the lead and depth-1 sub-agents lets implementers direct their own investigations while keeping recovery bounded.

A depth-1 sub-agent can inspect, message and stop only its own sub-agents. Siblings cannot message each other. A depth-2 sub-agent can reply directly to the lead without changing who assigns its work.

A sub-agent normally reports to its parent. Saxby records the report separately from notifying the recipient so an uncertain delivery leaves the findings available without a blind retry. When a depth-1 sub-agent reports `done`, Saxby includes any unresolved work below it in the report to the lead.

If the parent has reported `done` or has demonstrably failed, Saxby routes subsequent `done` and `blocked` reports to the lead automatically. The parent relationship survives a change of recipient or a revive (ADR 0013). A missing or ambiguous parent record requires inspection and does not establish failure.

Only the lead's report sets the phase verdict. Once the lead reports `done`, Saxby keeps late reports in the history of the original phase attempt without notifying any agent.

Stopping a sub-agent cancels its assignment and all work it delegated. Its parent can give it a new assignment. The lead or the parent can remove a sub-agent only after a confirmed failure and once its descendants have finished or been stopped. Removal preserves the history and reserves the name for the rest of the phase attempt.
