# Agents coordinate through sxf

Today a lead agent has to understand herdr to delegate work and find its sub-agents again after a restart. We will put coordination behind one `sxf agent` interface so that changing the terminal manager leaves the skills and agent instructions intact. The skill still decides what to delegate (ADR 0007).

## Consequences

The supervisor can interrupt and revive only the lead agent and its direct sub-agents. Only the lead can delegate or inspect their work. We will disable native delegation for each harness invocation that sxf starts or revives, leaving the user's other sessions unchanged.

A lead addresses a sub-agent by the same name after a revive, even when its terminal address changes (ADR 0006). A sub-agent reports to its lead. The lead receives the outcome and any findings together. The lead's own report is the phase verdict.

The initial instructions explain how to report and where to find help. Help shows what the caller can do. This keeps instructions for occasional operations out of every prompt.
