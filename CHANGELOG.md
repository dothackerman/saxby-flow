# Changelog

All notable changes to saxby-flow are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## Unreleased

### Added

- In a terminal, a running phase shows one spinner line with the phase name and the time since the phase started.

## [0.1.0] - 2026-12-05

First release.

### Added

- A Linux amd64 installer that verifies the binary checksum and installs the launcher, default phase configs, and five skills.
- Ticket and spec runs that take a GitHub issue through implementation, review, and PR preparation using Claude Code and Codex in herdr.
- Ctrl-C interruption and resume with existing agents or a fresh lead for a named phase. A second Ctrl-C stops sxf at once.
- A run stops before it uses a branch with commits that sxf has not seen. It continues only with `--adopt`.
- `sxf --version`, which prints the version of the release.
