# saxby-flow

Turns a GitHub issue into a pull request that is ready for review, by running coding agents through an ordered list of phases.

## Install

Install the user-wide command on Linux or macOS:

```sh
gh release download -R dothackerman/saxby-flow -p install.sh -O - | sh
sxf --version
```

The installer selects the latest release, verifies its platform checksum, and keeps it alongside earlier releases in `$XDG_DATA_HOME/sxf/releases` (or `~/.local/share/sxf/releases`) on Linux and `~/Library/Application Support/sxf/releases` on macOS. The command at `~/.local/bin/sxf` selects the default release. Earlier installed executables are not replaced. Run `sxf --version` outside a checkout to see the selected default.

If `~/.local/bin` is not on PATH, the installer offers to add it to your shell profile when a terminal is available. To decline, answer no, or download the script and run `sh install.sh --no-modify-path`. Without a terminal it prints the line to add yourself. To inspect the installer before running it, download `install.sh` from the latest release and read it.

Set up each repository separately, from its root:

```sh
sxf install
```

Repository setup finds known dev-tools from files tracked by Git at any depth. Known dev-tools are uv (`uv.lock`), npm (`package-lock.json` or `npm-shrinkwrap.json`), Go (`go.mod`), .NET (`*.sln` or `*.slnx`), pnpm (`pnpm-lock.yaml`), and yarn (`yarn.lock`). The installer asks each installed tool for its cache folders in every folder that holds one of its markers, because project configuration such as `.npmrc` can move a cache; it skips a tool that is missing. An ignored marker does not count. The installer shows each new proposal with its markers, and marks folders it will create. A folder that `access.local` already lists but that no longer exists is proposed again, to be created without a second entry. With a terminal it asks:

```text
uv (uv.lock): ~/.cache/uv (will create)
Add dev-tool folders? [all/choose/none] (default: all):
```

Press Enter to add all, enter `choose` to decide for each dev-tool, or enter `none` to decline all. Declined tools are recorded in `access.local` and are not proposed again. On upgrade, only new or missing folders from tools not declined are proposed; if there are none, no question is asked.

Run `sxf install --yes` to accept the proposed cache folders and create any that are missing. Run `sxf install --no-input` to print proposals without adding them. Both flags also work with `--upgrade`. The question reads from the terminal even when the shared installer is piped into `sh`. For a piped shared install and repository setup in one command, run `gh release download -R dothackerman/saxby-flow -p install.sh -O - | sh -s -- --yes` from the repository root (add `--upgrade` to select the latest release for an existing checkout). Both flags skip the PATH prompt and leave shell profiles unchanged.

Accepted folders are added to Git-ignored `.sxf/config/access.local` under `[folders]`, without changing existing entries or comments. Edit that file to change them; a tool listed under `[declined]` is skipped. After updating the .NET SDK, run `dotnet` once outside the agent sandbox or run the installer again, so the SDK can perform its first-use setup. pip is not a known dev-tool: when its cache is not writable, a cold install disables caching and succeeds without an access folder. Cargo is not a known dev-tool because concurrent builds need locks in its home directory, which also holds credentials and programs. For one agent at a time, a Rust repository can list `~/.cargo/registry` and `~/.cargo/git` by hand (see ADR 0009).

Repository setup writes:

- `.sxf/version`, the release used by this checkout.
- `.sxf/config/spec.md` and `.sxf/config/ticket.md`, the phases of a run.
- `.sxf/config/access`, the shared agent access scope. Install leaves an existing file in place.
- The `sxf-*` skills in `.agents/skills/`, with relative symlinks in `.claude/skills/`.
- `.sxf/.gitignore`, which keeps local state out of git.

Commit and push what repository setup wrote. A run works on a fresh copy of the repo from GitHub and only sees what is there.

## Upgrade

Finish runs started before migrating; they cannot be resumed after this upgrade. Run the shared installer again to select the latest release. In each repository, run `sxf install --upgrade` from the root to update its pin and shipped `sxf-*` skills. `sxf install` repairs using the existing pin. Setup keeps existing phase files and `.sxf/config/access`. To keep your own edits of a shipped skill, apply them again after the upgrade.

The installer converts `.sxf/config/env.md` to `.sxf/config/access` when `access` does not already exist, preserving variable names and notes as comments. Commit the new `access` and the deletion of `env.md`. If both files exist, install leaves them alone; a run uses `access` and warns that it ignores `env.md`. The installer removes the old committed `sxf` launcher and checkout-local executable during migration. Review the changes, including that deletion, then commit and push them. A checkout selects its nearest `.sxf/version` from any subdirectory, including in linked worktrees; missing releases are downloaded and verified automatically. To recover a damaged pin, restore a valid release tag from Git before running `sxf install`.

Commit and push what repository setup wrote before the next run. A run uses the skills that are on GitHub, so a run that starts before you push uses the old skills.

## Prerequisites

- `git`, and the GitHub CLI `gh`, logged in.
- [herdr](https://herdr.dev) with its `hc` command. Agents run in herdr terminals, so you can watch them.
- Both Claude Code and Codex. Open the repo once in each before the first run, so the tool's "trust this folder" question is answered.
- A repo on GitHub, with the work described in GitHub issues.

saxby-flow runs on Linux on amd64 and on macOS, on Apple silicon or Intel.

## First run

Start runs from the checkout or a subdirectory, in any terminal:

```sh
sxf ticket 42     # one issue that stands alone
sxf spec 17       # an issue describing a feature, with tickets attached as sub-issues
```

## What it does on its own

A run goes through the phases listed in `.sxf/config/ticket.md` or `.sxf/config/spec.md`, top to bottom. Out of the box these are:

1. **implement**: an agent builds the work test-first. For a spec, it starts one sub-agent per ticket.
2. **review**: an agent reviews the changes against your `CODING_STANDARDS.md` and the issue, and fixes what it finds.
3. **pr**: an agent writes the pull request and marks it ready for review.

During a run, saxby-flow and its agents:

- create a branch linked to the issue and check it out in `<repo>-worktrees/<issue-number>/<run-branch>/`;
- commit and push to that branch, and open a pull request for it;
- never merge the pull request and never push to your default branch.

Each phase names a skill and the models to use. Edit the two files to change models, or to add a phase of your own with a skill from your repo.

## What a phase does

A lead or first-level sub-agent can run `sxf agent --help` to see its reporting operations and configured roles. Delegate with `sxf agent start --role reviewer "Review the changes"`, or supply both `--model` and `--effort` instead of a role. Add `--name` or `--cwd` to choose a name or working directory. The task may instead come from `--stdin`. Use `--` before a literal message that looks like an option, for example `sxf agent done -- --stdin`. A second-level sub-agent reports to its parent and cannot delegate further. Sub-agents use the same done and blocked commands to report to their immediate parent. Use `sxf agent done` when the phase is complete, or `sxf agent blocked 'reason'` when it cannot continue. Either accepts a single literal message or `--stdin` for multiline text; blocked requires a reason. Messages are limited to 32,768 UTF-8 bytes. Shorten a longer report or refer to a shared artifact. The supervisor still checks the worktree after a done report.

Each parent can follow up with a named direct sub-agent using `sxf agent send NAME 'message'`. A sub-agent can share progress with `sxf agent message 'message'` without completing its task. Both commands also accept `--stdin` for a multiline message. Submission does not establish that the recipient has read or acted on it. Use `sxf agent wait [--timeout SECONDS]` for activity, `sxf agent status` to see direct sub-agents and their reports, and `sxf agent read NAME` to inspect recent activity. Reports retain each agent's findings, and idle, timeout and exit are distinct from an explicit report. Ask your immediate parent to coordinate with agents outside your direct children.

The skill of a phase says what its lead agent does. sxf calls the skill with no argument and adds only the text that every lead agent gets: the issue, the run branch, the base ref, the worktrees folder, delegation through `sxf agent`, and the request for a phase verdict. To change what a phase does, edit its skill or name another one.

Custom skills can delegate through `sxf agent` without configured roles by supplying a model and effort. Remove instructions that construct herdr commands, wait for readiness, pass terminal addresses or teach reporting; sxf handles those steps. Native harness delegation is disabled for agents started by sxf, including revived agents. Other harness sessions keep their own settings.

The shipped skills follow your repository's verification instructions for each phase, such as when to run tests or typechecking. sxf adds no verification rule of its own, so a repository without such instructions gets no test run from sxf. Write the instructions where the agents read them, such as `AGENTS.md`.

A run depends on these things, whatever skills your repo uses. sxf does not check them, and a skill that drops one makes a later phase or a resume fail:

- The issue of the run stays open.
- The pull request of the run branch closes that issue. sxf finds the run branch through it.
- Ticket branches are linked to their tickets and deleted at clean-up.
- Ticket worktrees are outside the run worktree.

## Environment variables

Lead agents and sub-agents start with the same allow list. They receive the values herdr has for these names and prefixes.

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

To pass more variables, add one name per line under `[variables]` in `.sxf/config/access` or `.sxf/config/access.local`:

```text
# Shared variable names
[variables]
GOPRIVATE
GOFLAGS
JAVA_HOME
```

`access` is committed; `access.local` is Git-ignored and holds machine-specific entries. Both accept `[folders]` and `[variables]` sections; `access.local` also accepts `[declined]`. Blank lines and lines starting with `#` after trimming are ignored. Variable names use ASCII letters, digits, and underscores and start with a letter or underscore. Each agent gets the value from its herdr terminal, including an empty value if set. An unset name has no effect.

List one folder per line under `[folders]` to give every Codex agent write access to it. Entries must be absolute paths or start with `~/`, must not contain a `..` path component, and cannot name the home directory or `/`. sxf expands `~/` and stops with the file and line for an invalid entry. It warns and skips a missing folder without creating it; it also warns and skips a folder on `PATH`, a folder containing a `PATH` directory, or a folder containing an installed sxf executable directory. Claude Code receives no folder options.

At the start of a new run, sxf reads both files from the starting checkout and prints the union of variable names and writable folders after the run summary. Both forms of resume keep the original scope, including for later delegated agents. Each new terminal supplies its own variable values. A new run picks up edits. If `access` is missing, sxf reads the legacy `env.md` instead, alongside `access.local`.

Claude Code and Codex use their normal login files. Login variables such as `ANTHROPIC_API_KEY` are filtered out unless listed. Review `access` before starting a run in a cloned repo and review changes to it in pull requests. A name can restore behavior the allow list avoids. For example, `CLAUDE_CODE_DISABLE_TERMINAL_TITLE` prevents Claude Code from reporting status to herdr. sxf checks only the name's syntax.

A missing variable may first show up as an agent failure, such as a build that needs `GOPRIVATE`. Add its name before starting a new run. Editing the files cannot extend an existing run’s access.

## Stop and resume

Press Ctrl-C to stop a run. The agents stop working but stay open in herdr, so you can read what they did.

The stop takes a moment while sxf interrupts the agents. Press Ctrl-C a second time to stop sxf at once; agents that were not yet interrupted keep working, with no sxf watching them.

SIGTERM, and SIGHUP from a closed terminal, stop a run the same way. Repeating either one does not cut the stop short. A run started with `nohup` keeps ignoring SIGHUP.

While herdr keeps running, these signals leave the same interruption marks as Ctrl-C. A reboot stops herdr too, so do not count on the marks: press Ctrl-C and let sxf finish before you restart. In a test with `hc server stop`, marks were missing or left as `interrupted=interrupting` when herdr stopped as the signal arrived. sxf wrote none when herdr stopped first, or when sxf itself ran in a herdr terminal.

A phase can also stop by itself. sxf reports what it saw, whether the agents may still be running, and what to do next.

sxf keeps a local, Git-ignored record in `.sxf/runs/` in the checkout where you started the run. It records the run and phase settings, including role choices and environment variable names, but not environment values or transcripts. Keep this record to resume on this machine. Only one supervisor can run for a work item at a time. If an unfinished run already exists, a plain start asks you to choose how to recover it.

Both resume forms use the run's recorded sxf release, even when the checkout has since been upgraded. sxf reports a different checkout pin and downloads the recorded release with checksum verification if needed. An ordinary resume continues with the saved phase settings and run access scope. Later phases use the workflow read on resume, including any changes to configured roles. A named phase restart uses the current workflow settings and the run's saved access scope. A completed record remains available for a named restart; starting the same work item without `--resume` after completion starts a new run with current settings. If the record is missing or damaged, sxf stops rather than guessing. On another machine with no local agents or record, choose a phase explicitly and follow the branch adoption guidance.

Use `--resume` to continue with a lead agent that is still open in herdr, or that herdr lost in a restart. Use `--resume <phase>` to restart the phase with a fresh lead agent if its lead exited or never started. If sxf cannot tell, check herdr before choosing a command.

```sh
sxf ticket 42 --resume
sxf ticket 42 --resume review
```

The same resume options work with `sxf spec`.

On `--resume`, sxf tries each interrupted sub-agent it can safely continue. If any outcome needs recovery, sxf reports it by terminal address and pauses before sending the lead agent a continue message, supervising the phase, or advancing to the next phase. The lead agent still has to set a `done` phase verdict for the phase to finish.

A successful `hc send` acknowledges the paste and submit operation. The submit key defaults to Enter. The recorded replies can show `started: false` or `started: null` on success. Terminal status and turn numbers describe the agent's activity and cannot identify what caused it. Herdr errors for a blocked, missing, or finished terminal reject the send. A command that cannot start also submits nothing. A lost response, cancellation during a send, or a process exit before sxf records the result can leave submission uncertain.

Sxf records the interruption attempt before sending `hc interrupt` to a sub-agent. If both label writes fail, sxf skips the interrupt and reports the terminal address. After herdr observes the sub-agent stop, sxf marks it `interrupted=ready`. An exit leaves no live agent to continue. If the interruption reply is missing or herdr cannot confirm a stop, sxf asks you to inspect the terminal. The older `interrupted=true` label also requires inspection because it may remain after a previous send.

Before sending, sxf marks the attempt `interrupted=resuming`. After herdr confirms submission, sxf records `interrupted=submitted` before clearing the label. If only the clear fails, the next `--resume` repairs the label without another send. If the send response or submission record is lost, inspect the terminal before retrying.

Open the terminal with `hc attach <address>`. If the sub-agent is already working or needs no continuation, clear the label with `hc label <address> interrupted=`. If you confirm it still needs a continue message in an unfinished phase, set `hc label <address> interrupted=ready` and run `--resume` again. If the phase verdict is already `done`, continue any remaining work in the sub-agent terminal and clear the label once it is underway. Recovery depends on herdr retaining the labels and on one supervisor resuming the phase at a time.

### After a restart

A restart of the machine or of herdr ends every agent terminal. Press Ctrl-C before you restart, then run `--resume` as usual. sxf calls an agent *lost* when herdr gives `stopped_by_restart` or `server_stop` as the reason its terminal ended.

`--resume` revives lost Claude Code and Codex agents from their transcripts, each in a new herdr terminal in the same folder. It revives the lead agent of an unfinished phase, each sub-agent marked `interrupted=ready`, any lost sub-agent with a submitted task and no report or interruption mark, and an idle parent needed to recover a descendant. It restores parent relationships from the lead down, then continues interrupted agents from the deepest level up. Agents keep their names and use `sxf agent` to reach their immediate parent; they do not need terminal addresses. The old terminals stay readable in herdr.

sxf does not revive these agents:

- A lost sub-agent whose label is `interrupting`, `resuming`, `submitted`, or `true`. sxf prints a command that revives it. Run the command, inspect the new terminal, and clear or set its label as described above.
- An agent without a `transcript` label, such as an agent of a run started with an earlier version. The same applies if sxf cannot read its start command. For a lead agent, start the phase again with `--resume <phase>`. For a sub-agent, clear the label with `hc label <address> interrupted=`, then run `--resume` again.
- A lead that reported `done` and has no remaining work below it. If descendants still need to report, sxf restores the lead as their reporting parent and keeps its verdict. The run advances only after outstanding work is resolved and the worktree is clean.

sxf holds back each parent's continue message until its descendants are dealt with, and pauses the lead if any recovery remains unresolved. A missing parent requires human recovery.

A Codex agent gets its `transcript` label after its first prompt, because Codex creates the transcript only then. If no transcript appears within 10 minutes, the agent's terminal shows a warning and the agent gets no label. On macOS, sxf uses `lsof` to find the transcript.

## Credits

The `sxf-*` skills started as copies of skills from [mattpocock/skills](https://github.com/mattpocock/skills) by Matt Pocock, and saxby-flow has modified them. Each skill folder has a `NOTICE.md` that names its origin and carries the original licence. The `sxf-pr` skill also credits the `show-me` skill from [humanlayer/skills](https://github.com/humanlayer/skills).
