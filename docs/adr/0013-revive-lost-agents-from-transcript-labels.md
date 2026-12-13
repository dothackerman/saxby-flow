# Revive lost agents from transcript labels

Proposed for maintainer approval.

A restart of the machine or of herdr ends every agent terminal of a run. herdr keeps the finished terminals with their labels, parent links and start command, but not the agent programs. Claude Code and Codex keep each agent's transcript on disk.

Each agent terminal carries a `transcript=<harness>:<id>` label that points at its transcript. The agent launcher writes it, because every lead agent and sub-agent starts through the launcher, also the sub-agents that a lead agent starts. sxf chooses the Claude Code ID before the start. Codex chooses its own ID, so a short helper reads it from the transcript file that the Codex process opens. On `--resume`, sxf revives each lost agent in a new terminal from the start command in herdr's record, with the harness's resume arguments. Then it sends the continue messages as before.

## Considered Options

- ADR 0006 sent address changes in continuation messages. An agent could keep using a stale address after a second restart. Resolving the immediate parent at delivery time keeps the reporting relationship intact.

- Keep a run file in the Git folder. sxf would have to keep it in step with herdr and delete it after the run. The labels already sit on the terminals that `--resume` reads, and go away with them.
- Search the harness transcript folders by folder and start time. In spec 204, 17 transcripts shared the run worktree, and parallel Codex reviewers can start in the same second.
- Let herdr restore agents in place. herdr restarts a kept terminal with the command that its program announces through OSC 7577. Claude Code and Codex do not announce one, and herdr does not document the format. With in-place restore, addresses would stay the same and the new terminals would not be needed.
- Rebuild the agent command from `.sxf/config`. sxf cannot tell which role a sub-agent had. A continued lead agent also keeps its original command today.

## Consequences

A revived agent has a new address. sxf retains its logical identity and parent relationship and resolves current addresses internally. Continue messages need no address mapping. The run labels move to the new terminal, and the old terminal stays readable. The launcher of ADR 0004 now also writes this label.
