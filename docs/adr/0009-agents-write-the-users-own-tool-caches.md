# Let Codex agents share the user's dev-tool caches

Saxby proposes selected folders that the user's dev-tools are configured to use for caches and related state. The user can include them in the agent access scope so Codex agents can reuse downloads and build results across repositories. This also means an agent can change files that a later build or install uses.

## Considered options

- Give agents a separate cache managed by Saxby. This would isolate agent writes from the user's cache, but Saxby would have to redirect each tool, store another copy of dependencies and manage cleanup.
- Give each repository its own cache. This would isolate projects from one another at the cost of repeated downloads and extra disk space.

## Consequences

In the original experiments, uv, Go, Cargo and .NET each used a modified cache file without reporting an error. We accept that risk for the folders the user approves. Saxby passes the writable folders to Codex. Claude Code receives no folder list.

Saxby keeps proposals narrow. For example, it proposes npm's cache and log subfolders. Saxby rejects the user's home directory and the filesystem root. A run warns and skips a folder on `PATH` or one that contains a `PATH` entry.

Cargo illustrates the limit of this approach. Its home directory contains both lock files and credentials. With only the registry and Git folders writable, Cargo 1.93.1 ran without the lock. In ten rounds of six concurrent cold builds, two to five builds failed in every round. Saxby therefore leaves Cargo out of the known dev-tools.
