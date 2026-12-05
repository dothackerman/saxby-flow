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

## A branch that already has work

A run stops before an agent starts if both of these are true:

- The issue already has a branch on GitHub with commits that are not in your default branch.
- sxf has not used that branch on this computer.

Agents follow the instructions in the branch, such as its skills, and run commands on your computer without a question. Read the commits first. The message of sxf gives the `git log` command. If you trust the commits, start the run again with `--adopt`:

```sh
./sxf ticket 42 --adopt
```

You need `--adopt` only once for each branch on each computer.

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

## Stop and resume

Press Ctrl-C to stop a run. The agents stop working but stay open in herdr, so you can read what they did.

The stop takes a moment while sxf interrupts the agents. Press Ctrl-C a second time to stop sxf at once; agents that were not yet interrupted keep working, with no sxf watching them.

Continue with the agents that are still open, or name a phase to start it with a fresh lead:

```sh
./sxf ticket 42 --resume
./sxf ticket 42 --resume review
```

The same resume options work with `./sxf spec`.

## Credits

The `sxf-*` skills are copies of skills from [mattpocock/skills](https://github.com/mattpocock/skills) by Matt Pocock, with a few lines changed to fit the workflow. Each skill folder has a `NOTICE.md` that names its origin, lists the changes, and carries the original licence. The `sxf-pr` skill also credits the `show-me` skill from [humanlayer/skills](https://github.com/humanlayer/skills).
