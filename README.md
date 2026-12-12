# saxby-flow

Turns a GitHub issue into a pull request that is ready for review, by running coding agents through an ordered list of phases.

## Install

Run this in the root of the repo you want to use it in:

```sh
gh release download -R dothackerman/saxby-flow -p install.sh -O - | sh
```

The script downloads the `sxf` program for your system from this repo's GitHub releases, checks it against the published checksum, and runs its install. To see what it does first, download `install.sh` from the latest release and read it before running it.

The install writes into your repo:

- `sxf`, a small launcher in the repo root.
- `.sxf/config/spec.md` and `.sxf/config/ticket.md`, the phases of a run.
- `.sxf/config/env.md`, the extra environment variable names to pass to agents. Install leaves an existing file in place.
- The `sxf-*` skills in `.agents/skills/`, with relative symlinks in `.claude/skills/`.
- `.sxf/bin/`, the program itself, and `.sxf/.gitignore`, which keeps it out of git.

Commit and push what it wrote. A run works on a fresh copy of the repo from GitHub and only sees what is there.

## Upgrade

An upgrade is a new run of the installer. The installer replaces the shipped `sxf-*` skills and leaves existing config files in `.sxf/config/` in place. To keep your own edits of a shipped skill, apply them again after the upgrade.

Commit and push what the installer wrote before the next run. A run uses the skills that are on GitHub, so a run that starts before you push uses the old skills.

## Prerequisites

- `git`, and the GitHub CLI `gh`, logged in.
- [herdr](https://herdr.dev) with its `hc` command. Agents run in herdr terminals, so you can watch them.
- Both Claude Code and Codex. Open the repo once in each before the first run, so the tool's "trust this folder" question is answered.
- A repo on GitHub, with the work described in GitHub issues.

saxby-flow runs on Linux on amd64 and on macOS, on Apple silicon or Intel.

## First run

Start runs from the repo root, in any terminal:

```sh
./sxf ticket 42     # one issue that stands alone
./sxf spec 17       # an issue describing a feature, with tickets attached as sub-issues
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

Each run has its own worktrees folder. For example, `./sxf spec 100` puts the run worktree and the ticket worktrees side by side under `<repo>-worktrees/100/`. The command `./sxf ticket 101` uses `<repo>-worktrees/101/`.

Each phase names a skill and the models to use. Edit the two files to change models, or to add a phase of your own with a skill from your repo.

## What a phase does

The skill of a phase says what its lead agent does. sxf calls the skill with no argument and adds only the text that every lead agent gets: the issue, the run branch, the base ref, the worktrees folder, the rules for herdr terminals and sub-agents, the sub-agent commands of the phase's roles, and the request for a phase verdict. To change what a phase does, edit its skill or name another one.

The shipped skills follow your repository's verification instructions for each phase, such as when to run tests or typechecking. sxf adds no verification rule of its own, so a repository without such instructions gets no test run from sxf. Write the instructions where the agents read them, such as `AGENTS.md`.

A run depends on these things, whatever skills your repo uses. sxf does not check them, and a skill that drops one makes a later phase or a resume fail:

- The issue of the run stays open.
- The pull request of the run branch closes that issue. sxf finds the run branch through it.
- Ticket branches are linked to their tickets and deleted at clean-up.
- Ticket worktrees are outside the run worktree.

## Codex permissions

sxf starts Codex with `--approve-for-me` and network access. At launch, sxf asks Git for the repository's common Git directory and the Git directory of the agent's own worktree. It gives Codex write access to both. This lets the agent update its index and `HEAD` when it stages, commits or merges changes. The common directory also contains shared configuration and hooks. If sxf cannot verify that the agent is in a linked worktree of the repository, it starts Codex with the original writable roots. Git writes may then need Auto-review.

Every Codex lead agent also gets write access to the run's worktrees folder. It can create and remove ticket worktrees there. This includes write access to files inside ticket worktrees, even their `.git` pointer files. Sub-agents do not get this additional permission. All runs still share the common Git directory.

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

To pass more variables, add one name per line to `.sxf/config/env.md`.

```text
# Environment

GOPRIVATE
GOFLAGS
JAVA_HOME
```

Use ASCII letters, digits, and underscores. Start each name with a letter or underscore. Blank lines, lines indented by four spaces, and lines starting with `#` after trimming are ignored. Each clone shares the file through Git. The file holds only names. Each agent gets the value from its herdr terminal, including an empty value if set. An unset name has no effect.

sxf reads the file once at startup from the checkout where you start the run. When the file lists names, sxf prints them after the run summary. An existing lead agent continued with `--resume` keeps the role commands from its original prompt.

Claude Code and Codex use their normal login files. Login variables such as `ANTHROPIC_API_KEY` are filtered out unless `env.md` lists them.

Read `env.md` before starting a run in a cloned repo. Review each change to the file in a pull request, including changes an agent wrote. A name can restore behavior the allow list avoids. For example, `CLAUDE_CODE_DISABLE_TERMINAL_TITLE` prevents Claude Code from reporting status to herdr. sxf checks only the name's syntax.

A missing variable may first show up as an agent failure, such as a build that needs `GOPRIVATE`. Add the name to `env.md` and start sxf again.

## Stop and resume

Press Ctrl-C to stop a run. The agents stop working but stay open in herdr, so you can read what they did.

The stop takes a moment while sxf interrupts the agents. Press Ctrl-C a second time to stop sxf at once; agents that were not yet interrupted keep working, with no sxf watching them.

SIGTERM, and SIGHUP from a closed terminal, stop a run the same way. Repeating either one does not cut the stop short. A run started with `nohup` keeps ignoring SIGHUP.

While herdr keeps running, these signals leave the same interruption marks as Ctrl-C. A reboot stops herdr too, so do not count on the marks: press Ctrl-C and let sxf finish before you restart. In a test with `hc server stop`, marks were missing or left as `interrupted=interrupting` when herdr stopped as the signal arrived. sxf wrote none when herdr stopped first, or when sxf itself ran in a herdr terminal.

A phase can also stop by itself. sxf reports what it saw, whether the agents may still be running, and what to do next.

Use `--resume` to continue with a lead agent that is still open in herdr, or that herdr lost in a restart. Use `--resume <phase>` to restart the phase with a fresh lead agent if its lead exited or never started. If sxf cannot tell, check herdr before choosing a command.

```sh
./sxf ticket 42 --resume
./sxf ticket 42 --resume review
```

The same resume options work with `./sxf spec`.

On `--resume`, sxf tries each interrupted sub-agent it can safely continue. If any outcome needs recovery, sxf reports it by terminal address and pauses before sending the lead agent a continue message, supervising the phase, or advancing to the next phase. The lead agent still has to set a `done` phase verdict for the phase to finish.

A successful `hc send` acknowledges the paste and submit operation. The submit key defaults to Enter. The recorded replies can show `started: false` or `started: null` on success. Terminal status and turn numbers describe the agent's activity and cannot identify what caused it. Herdr errors for a blocked, missing, or finished terminal reject the send. A command that cannot start also submits nothing. A lost response, cancellation during a send, or a process exit before sxf records the result can leave submission uncertain.

Sxf records the interruption attempt before sending `hc interrupt` to a sub-agent. If both label writes fail, sxf skips the interrupt and reports the terminal address. After herdr observes the sub-agent stop, sxf marks it `interrupted=ready`. An exit leaves no live agent to continue. If the interruption reply is missing or herdr cannot confirm a stop, sxf asks you to inspect the terminal. The older `interrupted=true` label also requires inspection because it may remain after a previous send.

Before sending, sxf marks the attempt `interrupted=resuming`. After herdr confirms submission, sxf records `interrupted=submitted` before clearing the label. If only the clear fails, the next `--resume` repairs the label without another send. If the send response or submission record is lost, inspect the terminal before retrying.

Open the terminal with `hc attach <address>`. If the sub-agent is already working or needs no continuation, clear the label with `hc label <address> interrupted=`. If you confirm it still needs a continue message in an unfinished phase, set `hc label <address> interrupted=ready` and run `--resume` again. If the phase verdict is already `done`, continue any remaining work in the sub-agent terminal and clear the label once it is underway. Recovery depends on herdr retaining the labels and on one supervisor resuming the phase at a time.

### After a restart

A restart of the machine or of herdr ends every agent terminal. Press Ctrl-C before you restart, then run `--resume` as usual. sxf calls an agent *lost* when herdr gives `stopped_by_restart` or `server_stop` as the reason its terminal ended.

`--resume` revives lost Claude Code and Codex agents from their transcripts, each in a new herdr terminal in the same folder. It revives the lead agent of an unfinished phase and each sub-agent marked `interrupted=ready`. Then it sends the continue messages, which name the new terminal addresses: sub-agents first, lead agent last. The old terminals stay readable in herdr.

sxf does not revive these agents:

- A lost sub-agent whose label is `interrupting`, `resuming`, `submitted`, or `true`. sxf prints a command that revives it. Run the command, inspect the new terminal, and clear or set its label as described above.
- An agent without a `transcript` label, such as an agent of a run started with an earlier version. The same applies if sxf cannot read its start command. For a lead agent, start the phase again with `--resume <phase>`. For a sub-agent, clear the label with `hc label <address> interrupted=`, then run `--resume` again.
- The lead agent of a phase whose verdict is `done`. The run moves on. If a lost sub-agent is still marked, sxf prints a command that revives it, and pauses until you clear the label.

sxf holds back the lead agent's continue message until every marked sub-agent is dealt with.

A Codex agent gets its `transcript` label after its first prompt, because Codex creates the transcript only then. If no transcript appears within 10 minutes, the agent's terminal shows a warning and the agent gets no label. On macOS, sxf uses `lsof` to find the transcript.

## Credits

The `sxf-*` skills started as copies of skills from [mattpocock/skills](https://github.com/mattpocock/skills) by Matt Pocock, and saxby-flow has modified them. Each skill folder has a `NOTICE.md` that names its origin and carries the original licence. The `sxf-pr` skill also credits the `show-me` skill from [humanlayer/skills](https://github.com/humanlayer/skills).
