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

## Prerequisites

- `git`, and the GitHub CLI `gh`, logged in.
- [herdr](https://herdr.dev) with its `hc` command. Agents run in herdr terminals, so you can watch them.
- Both Claude Code and Codex. Open the repo once in each before the first run, so the tool's "trust this folder" question is answered.
- A repo on GitHub, with the work described in GitHub issues.

Version 0.1.0 supports Linux on amd64.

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

- create a branch linked to the issue, and a working copy of it in a folder next to your repo (`<repo>-worktrees/<branch>/`);
- commit and push to that branch, and open a pull request for it;
- never merge the pull request and never push to your default branch.

Each phase names a skill and the models to use. Edit the two files to change models, or to add a phase of your own with a skill from your repo.

### Codex Git approvals

sxf starts Codex with `--approve-for-me` and adds the common Git directory as a writable root. In Codex CLI 0.174.0, the `workspace-write` sandbox still protects the linked worktree's `.git` pointer and the directory it points to. Git keeps the worktree's index in that directory, so staging can fail at `.git/worktrees/<name>/index.lock`. [Codex protected paths](https://learn.chatgpt.com/docs/agent-approvals-security#protected-paths-in-writable-roots)

If a Git write fails on protected worktree metadata, the agent can request escalation for that command. The `--approve-for-me` preset selects `on-request` approvals and the Auto-review reviewer. Auto-review evaluates each eligible request. In two sxf 0.1.1 runs with Codex CLI 0.171.0 and 0.174.0, 30 of 32 Codex sessions hit a read-only Git metadata error. The reviewer allowed all 119 Git write requests from those runs. [Codex Auto-review](https://learn.chatgpt.com/docs/sandboxing/auto-review#how-auto-review-works) · [sxf run observations](https://github.com/dothackerman/saxby-flow/issues/32)

A disposable linked worktree outside `/tmp` reproduced the staging failure on TUXEDO OS 24.04.5 LTS (Linux 7.0.0-114044-tuxedo, x86_64) with Codex CLI 0.174.0 and Git 2.43.0. The standalone Codex sandbox used the linked worktree as its workspace, the common Git directory as an added writable root, the default temporary-directory settings, and network access enabled.

| Command inside the sandbox | Exit | Result |
| --- | ---: | --- |
| `true` | 0 | The sandbox started. |
| `git add f.txt` | 128 | Git reported `Read-only file system` while creating `index.lock`. |
| `git diff --cached --name-only -- f.txt` | 0 | No output. The file stayed unstaged. |

The investigation found no documented staging procedure that preserves this sandbox protection and avoids escalation. Codex upstream owns any change to the protected Git directory behavior. [Investigation results](https://github.com/dothackerman/saxby-flow/issues/32#issuecomment-7482567858) · [Codex issue #14338](https://github.com/openai/codex/issues/14338)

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

A phase can also stop by itself. sxf reports what it saw, whether the agents may still be running, and what to do next.

Use `--resume` to continue with a lead agent that is still open in herdr. Use `--resume <phase>` to restart the phase with a fresh lead agent if its lead exited or never started. If sxf cannot tell, check herdr before choosing a command.

```sh
./sxf ticket 42 --resume
./sxf ticket 42 --resume review
```

The same resume options work with `./sxf spec`.

## Credits

The `sxf-*` skills are copies of skills from [mattpocock/skills](https://github.com/mattpocock/skills) by Matt Pocock, with a few lines changed to fit the workflow. Each skill folder has a `NOTICE.md` that names its origin, lists the changes, and carries the original licence. The `sxf-pr` skill also credits the `show-me` skill from [humanlayer/skills](https://github.com/humanlayer/skills).
