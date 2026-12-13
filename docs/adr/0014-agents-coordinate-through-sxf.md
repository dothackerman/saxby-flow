# Agents coordinate through sxf

Proposed for maintainer approval.

Today a lead agent has to understand herdr to delegate work and find its sub-agents again after a restart. We will put coordination behind one `sxf agent` interface so that changing the terminal manager leaves the skills and agent instructions intact. The skill still decides what to delegate (ADR 0007).

## Considered Options

ADR 0010 limited delegation to the lead. That forced the lead to relay investigations for implementers that already knew the ticket context. One more level lets an implementer direct that work while keeping recovery bounded.

## Consequences

An implementer can ask an investigator to check a detail in its own worktree. To support that handoff, the lead at depth 0 and its direct sub-agents at depth 1 can delegate. At depth 2, sxf rejects delegation before starting a terminal. We disable native delegation for each harness invocation that sxf starts or revives, leaving the user's other sessions unchanged.

Each parent can address and inspect only its direct sub-agents. Their names survive a revive even when terminal addresses change (ADR 0013). Each sub-agent reports its outcome and findings to its immediate parent. Only the lead's report sets the phase verdict.

The supervisor tracks both levels, including work under an idle parent. On recovery it restores parent links from the lead down and resolves interrupted work from the deepest agents up. A missing parent requires operator intervention.
