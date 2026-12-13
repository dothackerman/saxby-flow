# Filter the environment in each agent terminal

A herdr terminal inherits the environment of the herdr core. A core started from Claude Desktop passed variables that disabled Claude Code transcripts and status reports. Codex also honors environment overrides for its login and config paths.

Every lead agent and sub-agent starts through `sxf agent-env` in its own terminal. The command keeps the built-in names and the names supplied by the repo. It preserves their values, including the terminal's own `HC_*` variables, and replaces itself with the agent program. Both agent programs use the same rules.

The launcher uses the terminal's unfiltered environment to label each agent's transcript (ADR 0006). For Claude Code, the transcript ID is known at launch. For Codex, the launcher starts a helper that writes the label when Codex opens its transcript. A label write failure leaves the agent running.

The process that starts the run reads the variable names of the agent access scope once from its starting checkout, alongside the phase file. ADR 0008 describes the two files that hold the names. Each start command carries those names as arguments. The files hold names so each clone can share the same allow list in Git while values stay in the user's environment.

## Considered options

- Remove a list of known variables or prefixes. New markers would pass until the list caught up. Prefix removal could also strip login variables alongside session markers.
- Filter in the process that calls `hc run`. herdr creates the terminal from the core's environment and adds terminal-specific variables there. Its launch API can add variables and has no way to remove inherited ones.
- Use agent modes such as Claude Code's `--bare` or a separate config folder. These can drop login state, skills, or project instructions, or move transcripts.
- Embed a shell filter in each command. The lead agent needs a one-line role command it can type. A Go command keeps the shared rules directly testable.
- Put values in the committed file. This would put user-specific settings and potentially secrets in Git.
- Read the files in each `agent-env` invocation or use the copy in the run worktree. An edit on the run branch or during a run could then give later agents a different allow list. Passing the names keeps them fixed for the run and lets role commands work from sub-agent worktrees.
