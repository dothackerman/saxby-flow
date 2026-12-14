# Revive lost agents from transcript labels

When herdr or the machine restarts, herdr retains terminal records and each harness keeps its transcripts. Several agents can start in the same worktree within a second, so the folder and start time cannot reliably identify a transcript. Saxby records the harness and transcript ID on the agent's terminal and uses that label with the recorded launch command to revive the agent.

## Considered options

- Keep a separate index of transcripts in the repository's Git metadata. Saxby would have to keep the index in sync with herdr. The local run record serves a different purpose. It preserves settings that terminal records alone cannot supply (ADR 0018).
- Rebuild the launch command from the current workflow. The settings may have changed, and a sub-agent may have started without a configured role.
- Let herdr restore the original terminal. At the time of the decision, neither Claude Code nor Codex supplied the restart command herdr needed.
- Send new terminal addresses in continue messages, as originally described in ADR 0006. A second restart could leave an agent using a stale address.

## Consequences

Saxby chooses the Claude Code transcript ID before launch. Codex chooses its own ID, so a helper identifies the transcript file that Codex opens. If the label is missing or Saxby cannot interpret the recorded command, it reports the problem and skips automatic revival.

On resume, Saxby revives only the lost agents needed for recovery. An idle parent may be needed so a sub-agent can report. Saxby restores parent relationships from the lead down and sends continue messages to descendants before their parents.

A revived agent gets a new terminal in the same folder. Its identity and parent relationship survive, and Saxby resolves the current terminal address when delivering a report. The old terminal remains readable.
