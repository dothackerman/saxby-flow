# Changelog

All notable changes to saxby-flow are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## Unreleased

### Added

- macOS support on Apple silicon and Intel. The installer picks the binary for the system and checks it with `shasum` when `sha256sum` is missing.
- Each Claude Code agent carries a `transcript=claude:<id>` label on its herdr terminal and the terminal's name in `claude --resume`.
- Each Codex agent carries a `transcript=codex:<id>` label on its herdr terminal after its first prompt.
- `--resume` after a restart of the machine or of herdr revives lost Claude Code and Codex agents from their transcripts and continues them.

### Changed

- SIGTERM and SIGHUP stop a run the same way as Ctrl-C.
- The instructions for the implement, review and PR phases moved from the program into the shipped skills. Run the installer and push the replaced skills before the next run. A repository that edits or replaces a shipped skill now changes everything its lead agent does.
- The shipped skills no longer run tests on their own schedule. They follow the repository's verification instructions for each phase. A repository without such instructions gets no test run. Write those instructions where the agents read them, such as `AGENTS.md`.
- A skill is now called with no argument. A repository's own skill got `#<issue>` before; it now finds the issue, the base ref and the worktrees folder in the text that every lead agent gets.

## [0.1.1] - 2026-12-06

### Added

- In a terminal, a running phase shows one spinner line with the phase name and the time since the phase started.
- Run preparation reports progress while it reads the issue, checks the default branch, finds the run branch, and prepares the worktree.
- When a phase stops, guidance explains how to inspect or resume the run.
- Code reviewers account for every changed file in their reports.

### Changed

- Claude Code and Codex agents receive a filtered environment. List additional variable names in `.sxf/config/env.md` to pass them through.

### Fixed

- Report a clear error when GitHub returns an empty default branch.

## [0.1.0] - 2026-12-05

First release.

### Added

- A Linux amd64 installer that verifies the binary checksum and installs the launcher, default phase configs, and five skills.
- Ticket and spec runs that take a GitHub issue through implementation, review, and PR preparation using Claude Code and Codex in herdr.
- Ctrl-C interruption and resume with existing agents or a fresh lead for a named phase. A second Ctrl-C stops sxf at once.
- A run stops before it uses a branch with commits that sxf has not seen. It continues only with `--adopt`.
- `sxf --version`, which prints the version of the release.
