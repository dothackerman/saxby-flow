# Changelog

All notable changes to saxby-flow are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## Unreleased

## [0.4.4] - 2027-01-01

### Fixed

- `sxf agent start` retries the initial assignment in the same terminal when Herdr reports that output has not settled and confirms it typed nothing. Saxby never retries an uncertain submission. ([#134](https://github.com/dothackerman/saxby-flow/issues/134))

## [0.4.3] - 2026-12-24

**Upgrading with an interrupted run?** Keep `.sxf/runs/` in the starting checkout. Both forms of resume use the recorded release. For older records without a core ID, select the original Herdr core in your shell and check `hc ls --all` for a terminal from the recorded phase attempt. If you cannot identify the core, finish manually or restart a phase from a fresh checkout using the pushed branch.

### Added

- With Herdr 0.1.23 or later, set `core = dedicated` under `[herdr]` in `.sxf/config/access.local` for new ticket and spec runs only. They share one persistent core per starting checkout. ([#124](https://github.com/dothackerman/saxby-flow/issues/124))
- New runs refresh an idle dedicated core with permitted shell values. If it may be busy, Saxby reuses its environment with a warning. After a crash, new terminals may receive current values. ([#126](https://github.com/dothackerman/saxby-flow/issues/126))
- Use [`--resume <phase> --refresh-access`](docs/resume.md#refresh-agent-access) to reread access settings. The recorded release must support the flag. On a dedicated core this also refreshes permitted shell values or stops if Saxby cannot confirm the core is free. For a token rotation, exit the stopped runs' agents and refresh once. Restart the other phases by name. ([#120](https://github.com/dothackerman/saxby-flow/issues/120))

### Changed

- saxby-flow now uses the [MIT + NO CLAUDE License (MITNC-1.0)](LICENSE). Section 2 excludes Anthropic and its affiliates. Earlier MIT releases and third-party material keep their original terms.

### Fixed

- Agents stop before model work begins if the GitHub CLI reports an authentication failure or a Git remote rejects credentials over HTTPS or HTTP. The agent terminal warns and startup continues when access is uncertain, including when SSH needs a passphrase. ([#127](https://github.com/dothackerman/saxby-flow/issues/127))
- Delegation, reporting, interruption, revival and printed recovery commands use the original Herdr core even when you resume from another shell. ([#125](https://github.com/dothackerman/saxby-flow/issues/125))
- Pi agents that delegate with `--model` and `--effort` pass the requested model ID and thinking level to Pi using their own provider, including after revival. ([#119](https://github.com/dothackerman/saxby-flow/issues/119))
- Continue messages tell leads to report the phase outcome and sub-agents to report to their parent. ([#115](https://github.com/dothackerman/saxby-flow/issues/115))

## [0.4.2] - 2026-12-18

### Added

- Use `pi:<provider>:<model>:<effort>` to run phase leads and sub-agents in Pi. `--resume` revives lost Pi agents from their transcripts. The installer requires `hc` and at least one of Claude Code, Codex, or Pi. ([#116](https://github.com/dothackerman/saxby-flow/issues/116))

## [0.4.1] - 2026-12-14

### Added

- Sub-agent reports are recorded before notification. A first-level completion tells the lead which investigations are unresolved. Second-level reports reach the lead after their parent reports `done` or has a confirmed failure. Reports arriving after the lead's `done` stay in the original attempt without sending a notification, and uncertain submissions are available for inspection without a repeat send. ([#106](https://github.com/dothackerman/saxby-flow/issues/106))
- The lead and immediate parent can use `sxf agent remove NAME` after a confirmed sub-agent failure and once delegated work is resolved. Removal preserves activity and reports, reserves the name for the phase attempt, and prevents future assignments and revival. ([#108](https://github.com/dothackerman/saxby-flow/issues/108))
- The lead can use `sxf agent stop NAME` at either depth, and first-level sub-agents can stop their own sub-agents. Cancellation includes delegated assignments, preserves reports, and survives resume. The immediate parent can reuse a stopped sub-agent with a new assignment. ([#107](https://github.com/dothackerman/saxby-flow/issues/107))
- The lead can use `sxf agent status`, `wait` and `read` to inspect both levels of sub-agents in the current phase attempt, including investigators under a finished parent. Use `sxf agent message --to NAME` for questions and `sxf agent message --lead` for replies. Only the immediate parent can assign follow-up work with `sxf agent send NAME`. ([#105](https://github.com/dothackerman/saxby-flow/issues/105))
- `sxf configure` discovers dev-tool folders and revisits declined tools using the setup prompts. Confirmed choices stay in the Git-ignored `.sxf/config/access.local` and apply to new runs. Recorded runs keep their original access scope.

### Changed

- `sxf agent --help` lists the available commands at each agent depth. The lead alone can list and use configured roles. In first-level sub-agent launches, replace `--role` with both `--model` and `--effort`. Both levels of sub-agents receive the same reporting instructions. ([#101](https://github.com/dothackerman/saxby-flow/issues/101))
- Fresh `sxf ticket` and `sxf spec` starts check native GitHub relationships before preparing a run. Use `spec` for any issue with sub-issues, including closed sub-issues, and `ticket` for an issue with none. sxf prints the correct command if the workflow does not match. A ticket with a parent runs individually after a warning. Both forms of resume keep the recorded workflow when a local record exists. ([#92](https://github.com/dothackerman/saxby-flow/issues/92))
- Run the published installer from a Git repository root to install or upgrade that checkout in one command. It selects the latest verified release, sets up the shared `sxf` command, updates the pin and shipped skills, and runs repository configuration. Existing phase settings, roles, access settings, saved tool choices and other checkout pins are preserved. Shipped skill edits are overwritten. Outside a repository, the installer sets up the shared command.

### Fixed

- A lead's `done` verdict now advances live and resumed runs once the run worktree is clean. sxf lists unresolved sub-agents at both depths once per phase attempt and leaves their terminals in place. A lead's `blocked` verdict stops the phase with its reason and allows resume. ([#104](https://github.com/dothackerman/saxby-flow/issues/104))
- `sxf agent start` prints the sub-agent's name immediately and waits for positive readiness before submitting the assignment. Follow-ups and messages to a starting sub-agent are rejected. Startup errors distinguish unsubmitted, rejected and uncertain assignments. Both `sxf agent status` and `sxf agent wait` show delivery evidence and confirmed agent failures alongside explicit reports. ([#103](https://github.com/dothackerman/saxby-flow/issues/103))
- sxf now allows one supervisor per issue in the same starting checkout across ticket and spec commands. An unfinished run must resume with its original workflow. sxf checks both workflows for local run records and checks herdr for live or lost agents when records are missing. Both resume forms keep the recorded release, including v0.4.0. Older executables invoked directly still use their original checks.
- Setup preserves custom `.sxf/.gitignore` rules and checks workflow file locations before applying required checkout changes together. Setup supports Git metadata on a separate filesystem, restores the previous checkout after a failed migration and recovers interrupted work on the next installer invocation. Correct any reported setting or filesystem problem before retrying.
- Repository setup now removes v0.3.0 launchers that check the checkout-local executable's version as well as the stock launcher. It preserves unrelated commands named `sxf`. Finish or abandon pre-v0.4.0 runs before migrating, then use the shared `sxf` command. Setup reports the selected pin, refreshed skills and harness links, legacy removals, any environment conversion, and the Git changes to commit and push.
- Dev-tool query, cache folder and local settings errors leave installation and upgrade usable. Setup reports saved choices, explains how to address remaining problems and points to `sxf configure` to retry.
- On macOS, agent launches keep using their selected release when a later upgrade changes the shared command.

## [0.4.0] - 2026-12-13

### Added

- List writable folders for Codex under `[folders]` in `.sxf/config/access` or `.sxf/config/access.local`. Runs print the folders at startup and keep them for every phase, delegation and resume. Claude Code receives no extra folders.
- Repository setup finds tracked markers for uv, npm, Go, .NET, pnpm, and yarn and asks before adding their caches to the Git-ignored `access.local`. Press Enter to accept all, choose per tool, or decline all. Setup remembers declines. Setup asks each tool from an empty folder outside the repository, so repository files cannot run code or choose the folders, and offers to recreate a listed folder that was deleted. In scripts, `--yes` accepts proposals and creates missing folders. With `--no-input` or no terminal and no explicit acceptance, setup prints proposals without recording a choice. Both flags leave shell profiles unchanged.
- Leads and first-level sub-agents can delegate with `sxf agent start`, using a configured role or an explicit model and effort. Sub-agents report findings or blockers to their immediate parent; second-level agents cannot delegate.
- Parents can send follow-ups to direct sub-agents and wait for, list, or read their activity. Sub-agents can send progress updates without reporting completion. Reports retain findings separately for each sub-agent, and submission does not imply the recipient acted on a message.
- Lead agents can discover configured roles with `sxf agent --help` and report phase verdicts with `sxf agent done` or `sxf agent blocked`. Reports accept a literal message or explicit `--stdin`, up to 32,768 UTF-8 bytes.
- Install a shared `sxf` command in `~/.local/bin` with verified releases kept side by side in user application data. Run `sxf --version` outside a checkout to check the default. Run `sxf install` in each repository to pin the release and install its skills.
- Runs keep a local, Git-ignored record of their identity, phase settings and access scope. An exclusive work-item lock prevents simultaneous supervisors, and unfinished runs require an explicit resume or phase restart. Completed records remain available for a phase restart.
- Resuming or restarting a phase uses the run's recorded release, even after the checkout is upgraded. A missing release is restored with checksum verification, and a differing checkout pin is reported.

### Changed

- Agent variable names now come from `[variables]` in committed `.sxf/config/access` and Git-ignored `.sxf/config/access.local`. Install converts a legacy `env.md` when `access` is absent.
- **Breaking change.** Finish old runs before upgrading. Their recorded commands lack the settings needed for safe revival. Repository setup removes the legacy launcher and local executable. Commit and push the deletion, pin, and shipped skills. If `env.md` was converted, also commit `.sxf/config/access` and the deletion of `.sxf/config/env.md`. `sxf install` repairs the pinned version. `sxf install --upgrade` deliberately selects the shared default and refreshes the skills. Different checkouts can use different verified releases.
- sxf disables native harness delegation for its agents on launch and revival, without changing harness settings for other sessions. Use `sxf agent` for coordination in custom skills.
- Spec leads can merge each ticket into the run branch themselves or delegate the merge. Fresh installs omit the `merger` role. Reinstalling or upgrading keeps existing roles in `.sxf/config/spec.md`. Keep the `merger` entry if you want it available for delegation, or delete it from the `implement` phase to remove the role.

### Fixed

- Interruption and transcript recovery now include both levels of sub-agents, preserving names and immediate parent relationships as terminals move. Continue messages no longer ask agents to track terminal addresses.
- New and revived lead agents open in the herdr space running sxf without taking focus. Previously, each lead opened in whichever space you were using and selected its tab.
- When herdr reports no space for the terminal running sxf, for example when sxf runs outside herdr, the lead agent no longer gets a tab. Use the printed `hc attach` command to open it.

## [0.3.0] - 2026-12-12

### Changed

- **Breaking change.** Finish active runs before upgrading. The worktrees of each run now live under `<repo>-worktrees/<issue-number>/`. sxf cannot resume runs that use the old paths. The upgrade leaves existing worktrees in place.
- Every Codex lead agent can now write to its run's worktrees folder to create and remove ticket worktrees. This also lets the lead agent edit files in those worktrees, including their `.git` pointers.

### Fixed

- Codex agents now get explicit write access to their own worktree's Git directory. This avoids read-only errors on `git add`, `commit`, `merge` and `fetch` ([#32](https://github.com/dothackerman/saxby-flow/issues/32)).

## [0.2.1] - 2026-12-09

### Changed

- The shipped `sxf-tdd` skill no longer requires test seams to be confirmed before tests are written. Run the installer to update the skill.
- The text that sxf adds to the prompt of every lead agent is grouped by topic: the run, the rules for sub-agents, the commands of the phase's roles, and the end of the phase. Each rule appears once, and the text no longer names the harnesses. A lead agent of a phase without roles, such as the PR phase, now also gets the rules for sub-agents.

## [0.2.0] - 2026-12-09

### Added

- macOS support on Apple silicon and Intel. The installer picks the binary for the system and checks it with `shasum` when `sha256sum` is missing.
- Each Claude Code agent carries a `transcript=claude:<id>` label on its herdr terminal and the terminal's name in `claude --resume`.
- Each Codex agent carries a `transcript=codex:<id>` label on its herdr terminal after its first prompt.
- `--resume` after a restart of the machine or of herdr revives lost Claude Code and Codex agents from their transcripts and continues them.
- `--resume` recovers each interrupted sub-agent on its own. It sends the continue message once, clears the interruption label of a sub-agent that already received it, and asks you to inspect a sub-agent whose delivery is uncertain. A retry after a failed label write no longer sends a second message. Before you roll back to a version that predates this change, resolve any active interruption labels.

### Changed

- SIGTERM and SIGHUP stop a run the same way as Ctrl-C.
- The instructions for the implement, review and PR phases moved from the program into the shipped skills. Run the installer and push the replaced skills before the next run. A repository that edits or replaces a shipped skill now changes everything its lead agent does.
- The shipped skills no longer run tests on their own schedule. They follow the repository's verification instructions for each phase. A repository without such instructions gets no test run. Write those instructions where the agents read them, such as `AGENTS.md`.
- The implement skills call `sxf-tdd` and no longer qualify the call. `sxf-tdd` holds the rule for confirming the test seam: ask you in an interactive run, use the agreement in the ticket or spec in an unattended run. Run the installer to get the updated skills.
- A skill is now called with no argument. A repository's own skill got `#<issue>` before; it now finds the issue, the base ref and the worktrees folder in the text that every lead agent gets.

### Fixed

- `--resume` continues from the newest surviving live lead agent. A lead that disappears between listing and reading no longer aborts the resume, and a finished lead no longer wins over a live one. When no lead survives, sxf gives its guidance for starting a fresh lead.
- Lead agents tell their sub-agents the `hc send` command to report back, so a finished or blocked sub-agent reaches the lead.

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
