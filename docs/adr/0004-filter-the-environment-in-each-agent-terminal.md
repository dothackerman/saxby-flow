# Filter the environment in each agent terminal

A herdr core started from Claude Desktop once passed on settings that disabled Claude Code transcripts and status reports. Inherited settings can also change where Codex looks for login and configuration files. Saxby filters the environment in each agent's terminal before starting either harness.

## Considered options

- Filter the environment of the process that calls `hc run`. The new terminal inherits its environment from the herdr core, which also supplies terminal-specific variables.
- Exclude known session variables. New ones would pass through by default, while excluding entire prefixes could discard login settings.
- Start each harness with a separate configuration. Agents could lose access to the user's login, skills or project instructions.
- Read the access files at each launch. A change on the run branch could then expand access for later sub-agents.

## Consequences

Saxby keeps its built-in set of variables, including each terminal's own `HC_*` values. A new run reads additional variable names from the starting checkout's shared and local access files (ADR 0016). Delegation and resume use the saved names by default. A named restart with `--refresh-access` replaces those names for the fresh phase attempt and subsequent launches (ADR 0018).

Saxby filters the environment that herdr gives each agent terminal using the built-in and saved names. An allowed name passes the terminal's value, including an empty value if the variable is set. An unset variable stays unset even if a refresh adds its name. Repositories can share variable names in Git while keeping user-specific values out of the access files and run record.

The launcher uses the original terminal environment to record transcript identifiers for recovery (ADR 0013). If it cannot write a transcript label, the agent can still run, but Saxby may be unable to revive it.
