# The folders of known dev-tools are found at install or configure and kept on the machine

Proposed for maintainer approval. Replaces ADR 0008.

A Codex agent can write only in the folders that sxf passes to it. Package managers and build tools keep their caches in the home directory, so an agent that installs a dependency asks for an escalation each time (issue #66). The place of such a cache differs for each system and each user. The build cache of Go is `~/.cache/go-build` on Linux and `~/Library/Caches/go-build` on macOS.

The agent access scope is written in two files in `.sxf/config/`. The file `access` is committed. It holds what is the same in every clone: variable names, and folders that the tooling of the repository itself needs. The file `access.local` is ignored by Git. It holds the folders of the known dev-tools on this machine, and the known dev-tools that the person declined.

The installer and `sxf configure` fill `access.local`. They look for the marker files of known dev-tools, such as `uv.lock` or `go.mod`, among the files that Git tracks. A marker file counts at any depth. They ask each tool they find for its folders, show them, and write them when the person confirms. The installer skips declined tools. `sxf configure` revisits them and removes a saved decline when the person accepts that tool's folders.

A run reads both files once from the checkout where it starts, and passes the union to its agents. A run finds no folders and creates none.

## Considered options

- ADR 0008 limited discovery to installation and only added entries. Reconsidering a decline required a manual edit, and discovering a new tool required reinstalling shipped skills. Explicit configuration now uses the same prompts and removes a decline only after the user accepts that tool.

- Write tool names in a committed file, and ask each tool for its folders at the start of each run. Each run would then execute every tool before the first agent starts. `dotnet nuget locals all --list` takes about one second. The file would also not show the folders that the agents can write. Dropped.
- Write the folders in one committed file. A folder that is right on Linux is wrong on macOS, and a person who moved a cache with `XDG_CACHE_HOME` gets a folder that does not match. Dropped.
- Find the tools at the start of each run and keep no file. Nobody would confirm the folders. `actions/setup-node` found the package manager in this way in version 5, and limited it to npm in version 6 after it broke repositories that use pnpm. Dropped.
- Use TOML, YAML or JSON for the two files. Codex, Claude Code, mise, Flatpak and Firejail each have their own keys, so no shared format exists. The installer must add one line and leave every other byte as it is. No stable Go library does that for TOML or YAML. The files are line lists with `[section]` headers, and sxf needs no dependency to read or extend them.
- Keep the Markdown form of `env.md`. A Markdown renderer joins the entries into one paragraph. The files have no `.md` extension.
- Also find variable names, from `.env.example`. The values of such names are usually in a `.env` file that Git ignores. sxf takes values from the herdr terminal, and a run works on a fresh clone that has no `.env`. Dropped.

## Consequences

Every clone needs its own install, because the program is not in Git. The installer thus asks once in each clone, also in a second clone of the same repository on one machine.

A marker file in a test fixture or in an example also counts. The installer shows the path of the marker file with its proposal, so the person can decline that tool.

The installer does not read folders that Git ignores, so a lock file inside `node_modules` does not count.

No pull request shows the folders of the known dev-tools. The person at the machine confirms them.

An entry stays when the repository stops using the tool, or when the tool moves its cache. The owner of the repository removes old entries. A tool that moves its cache can get the new folder at the next install or configuration.

The installer creates a missing folder only after it showed the folder and the person confirmed. During a run, sxf warns about a missing folder and continues, because the Codex sandbox cannot create it. The agent then asks for an escalation, as it did before.

Without a terminal, the installer adds nothing and still succeeds. It prints what it found and the command that adds it.

The start commands of a run carry the folders. An edit of a file during a run does not reach the agents of that run, and a revived agent gets the folders of its recorded command (ADR 0013).

Only a Codex agent gets the folders. sxf passes no folder list to Claude Code.
