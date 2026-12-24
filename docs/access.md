# Configure agent access and Herdr

The agent access scope lists environment variable names and writable folders outside the run worktree.
Review the shared settings before you start a run in a cloned repository and when a pull request changes them.

| File in the starting checkout | Applies to | Sections |
| --- | --- | --- |
| `.sxf/config/access` | Everyone who checks out the file | `[variables]`, `[folders]` |
| `.sxf/config/access.local` | This machine and checkout only. Git ignores the file. | `[variables]`, `[folders]`, `[declined]`, `[herdr]` |

A new run combines both files and prints the variable names and writable folders at startup.
If `access` is missing, `sxf` reads the legacy `env.md` with `access.local`.
Blank lines and lines that start with `#` after trimming have no effect.
A resume keeps the saved scope for all agents unless you [refresh agent access](resume.md#refresh-agent-access).

## Environment variables

Lead agents and sub-agents get the values in their Herdr terminals for these names and prefixes.

```text
HOME USER LOGNAME SHELL PATH
LANG LANGUAGE LC_* TZ TMPDIR
TERM COLORTERM TERM_PROGRAM TERM_PROGRAM_VERSION
XDG_*
SSH_AUTH_SOCK DBUS_SESSION_BUS_ADDRESS
HC_*
GH_TOKEN GH_HOST GH_ENTERPRISE_TOKEN GH_CONFIG_DIR GITHUB_TOKEN
HTTP_PROXY HTTPS_PROXY NO_PROXY http_proxy https_proxy no_proxy
SSL_CERT_FILE SSL_CERT_DIR NODE_EXTRA_CA_CERTS
```

To pass more variables, add one name per line under `[variables]`. Keep values out of both files.

```text
# Shared variable names
[variables]
GOPRIVATE
GOFLAGS
JAVA_HOME
```

Use ASCII letters, digits, and underscores. The first character cannot be a digit.
An empty value stays empty. An unset name has no effect.

Claude Code, Codex, and Pi use their normal login files. Pi keeps its login under its configuration directory in `HOME` by default.
To pass a provider API key or `PI_CODING_AGENT_DIR`, list the name under `[variables]`.
`sxf` filters out variables such as `ANTHROPIC_API_KEY` unless you list them.

`sxf` checks only the syntax of the name. For example, allowing `CLAUDE_CODE_DISABLE_TERMINAL_TITLE` can stop Claude Code from reporting status to Herdr.
If a build needs a missing variable such as `GOPRIVATE`, check that Herdr has the value.
Add the name and start a new run or [restart the phase with `--refresh-access`](resume.md#refresh-agent-access).

## Writable folders

Only Codex receives the folder list. The list does not restrict what Claude Code or Pi can write.
A Codex agent that can write to your tool cache can change files that later builds use.
See [why agents share your caches](adr/0009-agents-write-the-users-own-tool-caches.md).

List one folder per line under `[folders]`. Use an absolute path or start with `~/`.
Exclude `..` segments, your home folder itself, and `/`. For example, you can add a project cache.

```text
[folders]
~/.cache/my-project
```

`sxf` expands `~/` and reports the file and line of any invalid entry.
A run warns and skips missing folders without creating them.
It also skips folders on `PATH`, folders that contain a `PATH` entry, and folders that contain an installed `sxf` executable directory.

## Configure dev-tool folders

Run `sxf configure` at the checkout root after you add a tracked marker file or to reconsider a tool you declined.
To preview proposals, run `sxf configure --no-input`. This is also the default without a terminal.

Setup looks for these tracked files at any depth, including examples and test fixtures.

| Known dev-tool | Marker |
| --- | --- |
| uv | `uv.lock` |
| npm | `package-lock.json` or `npm-shrinkwrap.json` |
| Go | `go.mod` |
| .NET | `*.sln` or `*.slnx` |
| pnpm | `pnpm-lock.yaml` |
| Yarn | `yarn.lock` |

Setup skips tools that are absent. It asks each installed tool for its cache folders once from an empty directory outside the repository.
This keeps repository files from choosing writable folders or running code during discovery.
If project settings such as `.npmrc` move a cache, add its path by hand.

Setup skips existing folders that the access files already list. It shows the marker for each proposal and identifies folders it would create.

```text
uv (uv.lock): ~/.cache/uv (will create)
Add dev-tool folders? [all/choose/none] (default: all):
```

Press **Enter** to accept all, enter `choose` to decide per tool, or enter `none` to decline all.
Setup saves accepted paths under `[folders]` and declined tools under `[declined]` in `access.local`.
Upgrades skip declined tools and ask only about new or missing folders. Setup can recreate a missing folder without duplicating the entry.

`sxf configure --yes` accepts all proposals, including tools you declined before.
Accepting a tool clears its decline. To remove an accepted local folder, delete its entry from `access.local`.

If a tool query, folder check, creation, or save fails, setup reports the problem and preserves existing choices.
Installation or upgrade can still succeed. Fix the problem and run `sxf configure` again.
The command returns a nonzero exit status if configuration remains incomplete.

### Other tools and SDK updates

- After a .NET SDK update, run `dotnet` once outside the agent sandbox or run `sxf configure` to finish first-use setup.
- pip can install without a writable cache. Setup skips pip.
- Cargo needs locks in a home folder that also holds programs and credentials. Setup skips Cargo. For a single agent, you can list `~/.cargo/registry` and `~/.cargo/git` by hand.

## Check GitHub access

Before the harness starts, `sxf` checks GitHub CLI access to the repository in the agent terminal's filtered environment.
The check cannot prompt for credentials. A confirmed authentication failure stops startup and identifies the tool and repository.
Fix the credentials, then [restart the phase by name](resume.md) or start a replacement sub-agent.

The Git check reads the run worktree's `origin` from outside the repository. A successful read does not establish permission to push.

- **HTTPS and HTTP.** Repository-local credential helpers cannot run during the check. If the remote rejects a credential, `sxf` stops startup.
- **SSH.** A temporary helper declines prompts without saving them or collecting a passphrase. A failed read produces a warning and the agent can start. A prompt can indicate a locked key. A public-key denial alone cannot identify the cause.

If access is uncertain, check `origin` from the agent terminal.
Check for a credential helper that needs a prompt, a custom SSH command, a rewritten URL, different authentication settings, or a network outage.
For a locked SSH key, check that the terminal can reach the SSH agent with the unlocked key.

## Dedicated Herdr core

With Herdr 0.1.23 or later, add this setting to `.sxf/config/access.local` in the starting checkout.

```ini
[herdr]
core = dedicated
```

New ticket and spec runs in that checkout share one persistent core. Other checkouts can have their own.
Omit the setting or use `core = shared` to select your usual core for new runs. A recorded run keeps its original core.

Use the `hc ls` and `hc attach` commands printed at startup to inspect the dedicated core.
They include the session and socket you need from another shell. The lead agent opens without a tab in your current Herdr desktop.
To connect the desktop, use the session and socket with [Herdr's custom machine connection](https://github.com/herdrdev/herdr-core/blob/v0.1.23/docs/machines.md#use-another-way-in).

### How the core gets its environment

When `sxf` starts or refreshes the core, it passes allowed exported values and the environment that Herdr needs.
Herdr gives each terminal its own identity. Each agent gets only the names its run allows.
Other terminals and programs on this core can inherit startup values, including credentials.
Herdr sessions share the permissions of your operating system account.

Before a new run, `sxf` refreshes a verified dedicated core if it can rule out live terminals, unfinished runs, and lost terminals that need recovery.
Unfinished runs include launches interrupted before Herdr created a terminal.
If the core may be busy, `sxf` reuses its environment and warns that recent shell changes may have no effect.

A refresh picks up changed values, preserves empty values, and drops unset variables. Live agents keep their original environment.
After a core crash, `sxf` cannot restore the previous shell values. New terminals can get current values even if another run needs recovery.
A new run warns in that case.

### Troubleshoot a refresh

`sxf` uses [`hc server restart --fresh`](https://github.com/herdrdev/herdr-core/blob/v0.1.23/docs/commands.md#hc-server-restart).
Herdr can write permitted values to a private `restart-env.json` in the session's state directory.
Treat that file as sensitive if an interruption leaves it behind.

If `sxf` cannot verify the core or confirm a refresh, it stops before a new launch.
Inspect the paths in the error for conflicting state, an occupied socket, or a startup interrupted before `sxf` recorded ownership.

After a failed or interrupted refresh, `sxf` checks the handoff marker before another launch.
If it cannot confirm the handoff, inspect the core and wait for the earlier restart to settle before moving `.sxf/runs/herdr-refresh.json` aside.
Then retry. The marker contains a generated identifier independent of the environment values.
