# saxby-flow

Turns a GitHub issue into a pull request that is ready for review, by running coding agents through ordered phases.

## Install

Run the published installer from the root of a Git repository to install or upgrade Saxby on Linux or macOS:

```sh
gh release download -R dothackerman/saxby-flow -p install.sh -O - | sh
```

The installer downloads and verifies the latest release or reuses it from the shared release store. It sets up `~/.local/bin/sxf`, pins the current checkout, installs the shipped skills, and runs repository configuration. Outside a repository the installer sets up only the shared command. Earlier releases stay in the store. On Linux, releases live in `$XDG_DATA_HOME/sxf/releases`, by default `~/.local/share/sxf/releases`. On macOS, they live in `~/Library/Application Support/sxf/releases`. `sxf --version` shows the checkout's pin inside a configured checkout and the shared default outside one.

If `~/.local/bin` is not on `PATH`, the installer offers to add it to your shell profile. Without a terminal, it prints the line to add. To decline, answer no or run `sh install.sh --no-modify-path`. To read the installer first, download `install.sh` from the latest release.

Repository setup finds known dev-tools by marker files that Git tracks, at any depth: uv (`uv.lock`), npm (`package-lock.json` or `npm-shrinkwrap.json`), Go (`go.mod`), .NET (`*.sln` or `*.slnx`), pnpm (`pnpm-lock.yaml`), and yarn (`yarn.lock`). It asks each installed tool for its cache folders once, from an empty folder outside the repository, so that repository files cannot run code or choose writable folders. Setup therefore reports your own settings and the tool defaults. List a folder that a project setting such as `.npmrc` moves by hand. Setup skips a tool that is not installed. It skips folders already available through shared or local settings and lists each new folder with a marker and marks the folders it will create. A listed folder that no longer exists is proposed again and created without a second entry. With a terminal, setup asks:

```text
uv (uv.lock): ~/.cache/uv (will create)
Add dev-tool folders? [all/choose/none] (default: all):
```

Press Enter to add all, enter `choose` to decide per dev-tool, or enter `none` to decline all. Setup records declined tools in `access.local` and skips them later. On upgrade, it asks only about new or missing folders, and asks nothing when there are none.

Setup reads answers from the terminal even when the installer is piped into `sh`. For unattended installation, pass `--yes` to accept proposals and create missing folders, or `--no-input` to print proposals and leave decisions for later:

```sh
gh release download -R dothackerman/saxby-flow -p install.sh -O - | sh -s -- --yes
```

Both options skip the PATH prompt and leave shell profiles unchanged. You can also pass them to `sxf install` when repairing a checkout.

Setup adds accepted folders under `[folders]` in the Git-ignored `.sxf/config/access.local`. After a .NET SDK update, run `dotnet` once outside the agent sandbox, or run `sxf configure` so the SDK finishes its first-use setup. pip is not a known dev-tool, because a cold pip install without a writable cache disables caching and succeeds. Cargo is not one either, because concurrent builds need locks in its home folder, which also holds credentials and programs. For a single agent, a Rust repository can list `~/.cargo/registry` and `~/.cargo/git` by hand. See [ADR 0009](docs/adr/0009-agents-write-the-users-own-tool-caches.md).

Repository setup writes:

- `.sxf/version`, the release used by this checkout.
- `.sxf/config/spec.md` and `.sxf/config/ticket.md`, the phases of a run.
- `.sxf/config/access`, the shared agent access scope. Setup leaves an existing file in place.
- The `sxf-*` skills in `.agents/skills/`, with relative symlinks in `.claude/skills/`.
- `.sxf/.gitignore`, which keeps local state out of Git.

Commit and push what setup wrote. A run works on a fresh copy from GitHub and sees only what is there.

## Upgrade

Run the same published installer again from the repository root to switch that checkout to the latest verified release. The installer keeps other checkout pins and preserves your phase settings, roles, agent access scope and saved dev-tool choices. Each install overwrites edits to shipped skills. If you maintain edits to a shipped skill, reapply them after installation and include them in your commit.

`sxf install` repairs a checkout at its current pin. `sxf install --upgrade` installs the shared default already on this machine. Finish or abandon pre-v0.4.0 runs before migrating. Shared releases cannot resume those runs. A v0.4.0 run keeps its recorded release and agent access scope with both `--resume` and `--resume <phase>`. Fresh runs use the upgraded pin.

For v0.3.0 checkouts, setup removes the old `./sxf` launcher, including versions that check the checkout-local executable's version, and removes `.sxf/bin/sxf`. An unrelated command named `sxf` stays in place. Use the shared `sxf` command for future runs.

Setup keeps custom rules in `.sxf/.gitignore` and adds missing Saxby rules. It converts `.sxf/config/env.md` to `.sxf/config/access` when the shared file is missing, preserving variable names and turning notes into comments. When both files exist, both stay in place and sxf warns that it uses `access`. Local choices in `.sxf/config/access.local` stay on your machine.

Review the setup report for the paths to stage, commit and push. Include the new release pin, updated shipped skills and harness links, any settings setup added or converted, and the deleted tracked launcher or `env.md` when applicable. Push before starting a run so its branch picks up the published skills and pin.

### Retry a failed or interrupted upgrade

If a required checkout change fails, setup restores the previous files. Correct the path or setting named in the error and rerun the published installer from the repository root. For an invalid pin, restore a file containing a valid release tag, for example from Git. A v0.3.0 checkout can start without a pin.

If the installer was interrupted, rerunning it restores the previous checkout before it checks the pin or attempts an upgrade. If recovery reports that it stopped, keep the recovery directory named in the error, correct the reported problem and rerun the installer. Setup keeps a recovery journal in the worktree's Git metadata. When that metadata lives on another filesystem, setup also uses a temporary, Git-ignored `.sxf-install-*` directory in the checkout root. Keep both locations intact until setup removes the recovery files. Wait for any other installer working in that checkout to finish before retrying.

If setup reports that the checkout upgrade completed and a dev-tool needs attention, fix the reported problem and run `sxf configure`.

The shared command uses the nearest `.sxf/version` from any subfolder or linked worktree. It downloads and verifies missing releases.

## Configure dev-tool folders

Run `sxf configure` from the root of a configured checkout after adding a tracked dev-tool marker or to reconsider a previous decline. It uses the setup prompts and saves confirmed choices in `.sxf/config/access.local`. Accepting a previously declined tool removes its decline. To remove an accepted folder, edit `[folders]` in that file.

Setup reports saved choices and explains how to fix tool query errors, invalid folders, creation failures and save errors. Installation and upgrade still succeed, so you can commit and push the checkout changes. After correcting the reported problem, run `sxf configure` to finish setup. Those errors cause `sxf configure` to exit with a nonzero status so scripts can detect incomplete configuration. Failed choices leave existing folders and declines in place.

Use `sxf configure --no-input` to preview proposals or `sxf configure --yes` to accept them all, including proposals for previously declined tools. Without a terminal and without `--yes`, the command previews proposals and saves no choices. A new run or a [phase restart with `--refresh-access`](#refresh-agent-access) reads the updated local access scope.

## Prerequisites

- `git`, and the GitHub CLI `gh`, logged in.
- [herdr](https://herdr.dev) with its `hc` command. Agents run in herdr terminals, so you can watch them.
- At least one of Claude Code (`claude`), Codex (`codex`), or Pi (`pi`) on `PATH`. Install each harness your phases use. Before the first run, open the repository once in each configured Claude Code or Codex harness to answer its trust question. For Pi, sxf passes `--approve` to load the repository’s Pi settings and extensions without prompting. Review those files before running Pi in a repository.
- A repository on GitHub, with the work described in GitHub issues.

saxby-flow runs on Linux amd64 and on macOS with Apple silicon or Intel.

## First run

The shipped workflows use both Claude Code and Codex. If you have only Pi, change the leads and roles in `.sxf/config/ticket.md` and `.sxf/config/spec.md` to [Pi models](#choose-a-model) before your first run.

Start a run from the checkout or a subfolder, in any terminal:

```sh
sxf ticket 42     # an issue with no sub-issues
sxf spec 17       # an issue with one or more sub-issues
```

For a fresh `ticket` or `spec` start, sxf checks that the issue is open and reads its native GitHub parent and sub-issue relationships before it creates or adopts a branch, prepares a run worktree, or starts agents. This includes starts with `--adopt` and named starts with `--resume <phase>` when there is no local run record. The same check applies when you configure your own phases or skills.

- Use `sxf spec` for an issue with any sub-issues, even if all its sub-issues are closed or the issue itself has a parent.
- Use `sxf ticket` for an issue with no sub-issues. If the ticket has a parent, sxf identifies the parent in a warning and runs the ticket individually without prompting.

If the selected workflow does not match the issue, sxf stops and prints the command to use, keeping any `--adopt` and `--resume <phase>` options you supplied. Check that the named phase exists in the suggested workflow. If the relationship lookup fails, sxf stops and reports the error.

## What it does on its own

A run goes through the phases in `.sxf/config/ticket.md` or `.sxf/config/spec.md`, top to bottom. By default these are:

1. **implement**: an agent builds the work test-first. For a spec, the lead starts one sub-agent per ticket and decides whether to merge each ticket into the run branch directly or delegate the merge.
2. **review**: an agent reviews the changes against your `CODING_STANDARDS.md` and the issue, and fixes what it finds.
3. **pr**: an agent writes the pull request and marks it ready for review.

During a run, saxby-flow and its agents:

- create a branch linked to the issue and check it out in `<repo>-worktrees/<issue-number>/<run-branch>/`;
- commit and push to that branch, and open a pull request for it;
- never merge the pull request and never push to your default branch.

Each phase names a skill and the models to use. Edit the two files to change models, or to add a phase with a skill from your repository.

## Choose a model

Use `model:effort` for Claude Code and Codex. Model names starting with `gpt-` or `o` followed by a digit select Codex. Other names select Claude Code.

Use `pi:<provider>:<model>:<effort>` for a Pi lead or sub-agent role. You can mix harnesses in the same phase. Pi receives the provider and model unchanged and uses the effort as its thinking level. Run `pi --list-models` and copy the exact model ID to avoid Pi matching a different model from a partial name. The model ID can contain colons, as in `qwen3:32b`. A Pi value must include the provider, model ID, and effort, with no whitespace. Pi’s thinking levels are `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, and `max`.

```text
lead: pi:github-copilot:claude-opus-5.5:medium
reviewer: pi:github-copilot:gpt-6.2-astra:medium
implementer: pi:github-copilot:gemini-4-neon:medium
merger: pi:github-copilot:mai-code-2:medium
```

Other examples for the lead are `pi:openai-codex:gpt-6.2-astra:medium` for a Codex subscription and `pi:claude-bridge:claude-opus-5-5:medium` with the claude-bridge extension. The run summary shows the full `pi:<provider>:<model>:<effort>` value.

sxf adds no sandbox for Pi. If you use a devcontainer or a Pi sandbox extension, give Pi access to the repository’s Git directory and the herdr socket. In a linked worktree, the Git directory is outside the checkout.

## What a phase does

Run `sxf agent --help` to see the commands available to your agent. Only the lead can see configured roles and use one to start a sub-agent, as in `sxf agent start --role reviewer "Review the changes"`. A role uses its configured harness, provider, model, and effort. A Pi lead can use a role to switch harness or provider.

Without a role, supply both `--model` and `--effort`. When the agent starting the sub-agent runs in Pi, the sub-agent inherits that agent's Pi harness and provider, including after revival. Pass the exact Pi model ID, including any colons, and the desired thinking level. For example, a Pi agent using GitHub Copilot can run `sxf agent start --model mai-code-2-flash --effort medium "Review the changes"`. For Claude Code and Codex callers, sxf selects the harness from the model name using the same rules as [phase configuration](#choose-a-model).

Tasks, reports, follow-ups and messages each accept up to 32,768 UTF-8 bytes. For a launch, `--name` and `--cwd` set the sub-agent's name and working folder. `--stdin` reads the text from standard input. Put `--` before a message that looks like an option, as in `sxf agent done -- --stdin`.

`sxf agent start` prints the allocated name, then confirms terminal creation, readiness and assignment submission separately. If readiness times out, the command exits with an error and leaves the assignment unsubmitted. Use `sxf agent read NAME` to inspect the attempt and `sxf agent status` to check whether herdr recorded a terminal. After a confirmed rejection or an unsubmitted assignment, you can start a replacement with a new name. If submission is uncertain, inspect before retrying to avoid duplicating work.

Use `sxf agent done` when the work is complete or `sxf agent blocked 'reason'` when it cannot continue. A lead's report is the phase verdict. Reports accept a literal message or `--stdin` for multiline text. `blocked` requires a reason. For a longer report, point to a shared artifact.

sxf records a sub-agent's report before notifying its immediate parent. A first-level sub-agent can finish with work outstanding, and its completion report lists unresolved sub-agents for the lead. Second-level reports go to the lead once their parent has reported `done` or sxf has confirmed the parent failed. If the parent is missing, lost or ambiguous and there is no such evidence, sxf keeps the report for inspection. Progress messages still follow the parent relationship, and only the immediate parent can assign follow-up work.

Use `sxf agent status` or `wait` to find current and previous reports in the same phase attempt. If the parent relationship needs recovery, the reporting terminal's labels are available through `hc get TERMINAL --json`. A repeated report with the same outcome and text does not send a second notification after confirmed submission. If submission is uncertain, inspect the recorded findings before acting on them.

When the lead reports `done`, sxf lists outstanding work at both depths, including investigators whose parent is idle, finished, or failed. The phase advances once the run worktree is clean. Remaining agents can still write after that check. Their late reports stay in the original phase attempt, including after a named restart, without sending a notification or changing the verdict. A lead's `blocked` verdict stops the phase with its reason. Resolve the blocker and use `--resume` to continue.

Herdr sends native error and exit notices to the terminal that delegated the work. If that terminal has been replaced, the supervisor checks for confirmed failures and notifies the revived parent. `sxf agent status` shows delivery evidence, confirmed failures and explicit reports. `sxf agent wait [--timeout SECONDS]` shows the same information after waiting for activity. An explicit harness error or a final exit without an explicit report establishes an agent failure. A startup timeout with no reported blocker leaves the cause unknown.

The lead can inspect both depths in the current phase attempt, including investigators whose parents have finished. A first-level sub-agent can inspect its direct sub-agents. `sxf agent read NAME` shows recent activity. Inspection commands show the sub-agent's stable name and parent.

The lead can ask either depth a question with `sxf agent message --to NAME 'question'`. The notification includes the reply command, `sxf agent message --lead 'your reply'`. Use `sxf agent message 'update'` to send progress to your immediate parent. Questions, replies and updates leave assignments and reports intact. Only the immediate parent can give a follow-up assignment through `sxf agent send NAME 'task'`. A sub-agent can receive messages and follow-ups after its original submission is confirmed. A successful send confirms submission. Check activity to see whether the recipient acted on it.

Use `sxf agent stop NAME` to cancel an assignment and its delegated work. The lead can stop either depth, including active investigators under a finished parent. A first-level sub-agent can stop its own sub-agents. Existing reports stay available in `status` and `wait`. If cancellation is pending, inspect activity with `sxf agent read NAME` and retry `stop` for the same target. Resume leaves cancelled work stopped. The immediate parent can give a stopped sub-agent a new assignment with `sxf agent send NAME 'task'`, which can reopen an ended terminal from its transcript.

Use `sxf agent remove NAME` to retire a confirmed failure after its delegated work is resolved. The lead can remove sub-agents at either depth, and first-level sub-agents can remove their own. If an investigator is still working, inspect it with `sxf agent read NAME` or cancel its assignment explicitly with `sxf agent stop NAME`. Use `status` and `wait` to see the removal and its evidence, and `read` to see the terminal history. Removed agents are excluded from assignments and resume. Their names stay reserved until a new phase attempt.

The skill of a phase says what its lead agent does. sxf calls the skill with no argument and adds only the text that every lead agent gets: the issue, the run branch, the base ref, the worktrees folder, delegation through `sxf agent`, and the request for a phase verdict. For Pi, sxf looks for `<name>/SKILL.md` in `.agents/skills` or `.pi/skills` and calls the skill as `/skill:<name>`. To change what a phase does, edit its skill or name another one.

A custom skill can delegate through `sxf agent` without configured roles by giving a model and effort. Remove instructions that build herdr commands, wait for readiness, pass terminal addresses, or teach reporting, because sxf does those steps. sxf disables native delegation for the Claude Code and Codex agents it starts or revives. Other sessions keep their settings.

The shipped skills follow your repository's verification instructions, such as when to run tests or type checks. sxf adds no verification rule, so without such instructions no tests run. Put the instructions where agents read them, such as `AGENTS.md`.

A run depends on the following, whatever skills your repository uses. sxf does not check them, and a skill that breaks one makes a later phase or a resume fail:

- The issue of the run stays open.
- The pull request of the run branch closes that issue. sxf finds the run branch through it.
- Ticket branches are linked to their tickets and deleted at clean-up.
- Ticket worktrees are outside the run worktree.

## Environment variables

Lead agents and sub-agents start with the same allow list. They get the values that herdr has for these names and prefixes:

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

`access` is committed. `access.local` is Git-ignored and holds entries for this machine. Both accept `[folders]` and `[variables]`, and `access.local` also accepts `[declined]`. sxf ignores blank lines and lines that start with `#` after trimming. A variable name uses ASCII letters, digits, and underscores, and does not start with a digit. Each agent gets the value from its herdr terminal, including an empty value. An unset name has no effect.

List one folder per line under `[folders]` to give every Codex agent write access to it. An entry is an absolute path or starts with `~/`, has no `..` part, and is not the home folder or `/`. sxf expands `~/` and stops at an invalid entry, naming the file and line. It warns about a missing folder, skips it, and never creates it. It also warns about and skips a folder on `PATH`, a folder that contains a `PATH` folder, and a folder that contains an installed sxf executable folder. Claude Code gets no folders.

At the start of a new run, sxf reads both files from the starting checkout and prints the union of variable names and folders after the run summary. Both forms of resume keep the saved scope by default, including for agents delegated later. If `access` is missing, sxf reads the legacy `env.md` with `access.local`.

Claude Code, Codex, and Pi use their normal login files. Pi stores its login under its configuration directory in `HOME` by default. To pass a provider API key or `PI_CODING_AGENT_DIR` to Pi, list the variable name under `[variables]` as described above. sxf filters out login variables such as `ANTHROPIC_API_KEY` unless you list them. Review `access` before a run in a cloned repository, and review changes to it in pull requests. A listed name can bring back behavior that the allow list avoids. For example, `CLAUDE_CODE_DISABLE_TERMINAL_TITLE` stops Claude Code from reporting status to herdr. sxf checks only the syntax of a name.

Before starting a GitHub workflow agent, sxf checks GitHub CLI access to the run repository. It uses the agent terminal's filtered environment and does not prompt for credentials. A confirmed authentication failure stops the agent and identifies the tool and target. Fix the credentials, then restart the failed phase by name or start a replacement sub-agent.

The Git check depends on the run worktree's `origin`.

- **HTTPS or HTTP.** sxf checks read access outside the repository so repository-local credential helpers cannot run during the check. If Git reports that the remote rejected a credential, sxf stops startup. A successful read does not establish permission to push.
- **SSH.** sxf checks read access outside the repository. If SSH asks for input, a temporary helper declines the request without saving the prompt or collecting a passphrase. If the read fails, sxf warns in the agent terminal and lets the agent start. A warning about an interaction request can mean that a key needs a passphrase. A public-key denial alone cannot tell sxf whether a key is invalid.

If sxf cannot confirm access, it prints a warning before the harness starts. This can happen when a credential helper needs a prompt, Git uses a custom SSH command, the URL is rewritten, authentication settings differ outside the repository, or the network is unavailable. Check access to `origin` from the agent terminal. For a locked SSH key, check that the terminal can reach the SSH agent that holds the unlocked key.

A missing variable can first show up as an agent failure, such as a build that needs `GOPRIVATE`. Add the name and start a new run or [restart a phase with `--refresh-access`](#refresh-agent-access). The variable must be present in the environment that herdr gives the agent terminal.

### Dedicated Herdr core

To use a separate Herdr core for new ticket and spec runs, add this to `.sxf/config/access.local` in the checkout where you start `sxf`. This requires Herdr 0.1.23 or later.

```ini
[herdr]
core = dedicated
```

Start the run with the usual `sxf ticket` or `sxf spec` command. Runs started from this checkout share one dedicated core. Each other starting checkout can have its own. Omit the setting or use `core = shared` to select your usual Herdr core for new runs. A recorded run keeps the core it started on.

The core stays available between runs. Use the `hc ls` and `hc attach` commands printed at startup to inspect it. They include the session and socket that select the dedicated core from another shell. The dedicated lead opens without a tab in your current Herdr desktop. To connect it to your desktop, use the session and socket from the startup summary with Herdr's custom machine connection. See [Herdr's machine connection options](https://github.com/herdrdev/herdr-core/blob/v0.1.23/docs/machines.md#use-another-way-in).

When Saxby starts or refreshes the core, it passes the exported values permitted by the run's access scope and the environment needed to run Herdr. Herdr assigns each terminal its own identity. An agent still gets only the names allowed by its run. Other terminals and programs on this core can inherit its startup environment, including permitted credentials. Herdr sessions share the permissions of your operating system account.

Before a new run, Saxby refreshes a verified dedicated core when it can rule out live terminals, unfinished runs on that core, and lost terminals that may need recovery. This includes launches interrupted before Herdr created the lead terminal. If the running core is occupied or Saxby cannot establish that it is idle, the new run warns that recent shell changes may not apply and reuses the core's environment. A refresh picks up changed values, preserves explicitly empty values, and drops variables you have unset. Resuming a recorded run keeps its original core. A live agent keeps the environment it started with.

After a core crash, Saxby cannot restore the previous shell values. Starting the core again can give new terminals the current permitted values, even if another run still needs recovery. Saxby warns when a new run encounters this condition.

Saxby uses `hc server restart --fresh` for the refresh. Herdr can write the permitted environment to a private `restart-env.json` in the session's state directory during handoff. Treat that file as sensitive if it remains after an interruption. [Herdr restart command](https://github.com/herdrdev/herdr-core/blob/v0.1.23/docs/commands.md#hc-server-restart)

If Saxby cannot verify the core or confirm the refresh, it stops before starting new work and prints the paths to inspect. After a failed or interrupted refresh, Saxby checks for the handoff marker before allowing another launch. If it cannot confirm the handoff, inspect the core and wait for the earlier restart to settle before moving `.sxf/runs/herdr-refresh.json` aside and retrying. The Saxby marker contains a generated identifier independent of the environment values.

If Saxby reports conflicting state or an occupied socket, inspect the paths in the error before retrying. A startup interrupted before Saxby recorded ownership may also require inspection.

## Stop and resume

Press Ctrl-C to stop a run. The agents stop working but stay open in herdr, so you can read what they did.

The stop takes a moment while sxf interrupts the agents. A second Ctrl-C stops sxf at once, and agents that are not yet interrupted keep working without sxf.

SIGTERM, and SIGHUP from a closed terminal, stop a run the same way. Repeating them does not shorten the stop. A run started with `nohup` still ignores SIGHUP.

While herdr runs, these signals leave the same interruption marks as Ctrl-C. A reboot also stops herdr, so press Ctrl-C and let sxf finish before you restart. In a test with `hc server stop`, marks were missing or stuck at `interrupted=interrupting` when herdr stopped as the signal arrived. No marks were written when herdr stopped first or when sxf ran in a herdr terminal.

A phase can also stop by itself. sxf reports what it saw, whether agents may still run, and what to do next.

sxf keeps a local, Git-ignored record in `.sxf/runs/` of the checkout that started the run. It holds the run and phase settings, including the Herdr core, roles and environment variable names, but no values or transcripts. Keep it and its adjacent `.active` file to resume on this machine. The latter identifies an unfinished run even if the selected core changes. If the record is missing, restore the matching record before retrying. Each starting checkout allows one supervisor per issue number across both `sxf ticket` and `sxf spec`. The lock stays with the supervisor through release selection, worktree preparation and supervision. Independent clones have their own locks.

With a local run record, both `--resume` and `--resume <phase>` keep the recorded workflow even if the issue's GitHub relationships have changed. Both forms also use the run's recorded sxf release, even after the checkout is upgraded. sxf reports a differing checkout pin, and downloads and verifies the recorded release if needed. A plain `--resume` keeps the saved phase settings and access scope. Later phases use the workflow as read at resume, including role changes. A named phase restart uses the current workflow settings and, by default, the saved access scope. A completed record still allows a named restart. After completion, a start without `--resume` begins a new run with current settings.

An unfinished run keeps its workflow after a stop or crash. Use the `ticket` or `spec` command shown in the recovery message. sxf stops if a record is damaged. If records conflict, inspect the named files and their agents in herdr before attempting recovery. If a record is missing and herdr still has live or lost local agents for the issue, inspect the reported terminal and restore the record before resuming. In a checkout with no record and no local agents, name a phase and follow the branch adoption guidance. The fresh-start checks apply to that run.

Start and resume through an updated sxf executable. It keeps the issue lock when handing either form of resume to v0.4.0. Older executables launched directly use their original workflow-specific checks and can allow competing ticket and spec runs.

Use `--resume` to continue a run from its recorded phase. Use `--resume <phase>` to start a fresh attempt of a named phase with a new lead agent.

```sh
sxf ticket 42 --resume
sxf ticket 42 --resume review
```

The same resume options work with `sxf spec`.

Both commands use the recorded Herdr core, even from a shell with different Herdr settings. If an older record lacks a core identity, select the original core in your shell. sxf checks that the core has a terminal from the recorded phase attempt before continuing. If sxf cannot verify the core, inspect the run record and the Herdr paths in its message before retrying.

Plain `--resume` uses a recorded `done` verdict, including after a restart. It checks the run worktree and advances without reviving agents or sending continue messages to collect reports. An outstanding-work notice is shown once per phase attempt.

For an unfinished phase, continue messages remind the lead to report the phase outcome and sub-agents to report to their parent. sxf continues each interrupted sub-agent that it safely can, including investigators whose parent has exited. If a continuation needs inspection, sxf reports the terminal address and holds continue messages to the affected parent and the lead until you resolve it. Independent sub-agents can still resume.

A successful `hc send` confirms the paste and the submit, which uses Enter by default. A successful reply can still show `started: false` or `started: null`. Terminal status and turn numbers show activity, not its cause. herdr rejects a send to a blocked, missing, or finished terminal, and a command that cannot start submits nothing. A lost response, a cancel during a send, or an exit before sxf records the result can leave the submission uncertain.

sxf records an interruption attempt before it sends `hc interrupt` to a sub-agent. If both label writes fail, sxf skips the interrupt and reports the terminal address. When herdr sees the sub-agent stop, sxf marks it `interrupted=ready`. An exit leaves no agent to continue. If the reply is missing or herdr cannot confirm a stop, sxf asks you to inspect the terminal. The older `interrupted=true` label also needs inspection, because it can remain from an earlier send.

Before a send, sxf marks the attempt `interrupted=resuming`. After herdr confirms it, sxf records `interrupted=submitted`. For a sub-agent, sxf then clears the label. If only the clear fails, the next `--resume` repairs the label without sending again. If the send response or the record is lost, inspect the terminal before you retry.

Use the `hc attach` and `hc label` commands printed by sxf to target the original core. If the sub-agent is working or needs no continue message, clear its `interrupted` label. If it needs a continue message in an unfinished phase, set `interrupted=ready` and run `--resume` again. For an uncertain continue message to the lead, set `interrupted=submitted` if the work is underway or no continuation is needed. If the lead still needs the message, set `interrupted=ready` and retry `--resume`. Recovery depends on herdr keeping the labels and on one supervisor resuming a phase at a time.

### Refresh agent access

To rotate a credential for two tickets on one **dedicated core**, use each ticket's actual phase name.

1. Press Ctrl-C in each running sxf command. Once work stops, exit the agents. Check for live terminals with the `hc ls` command sxf printed for that core.
2. In the starting checkout, export the new value and run `sxf ticket 42 --resume implement --refresh-access`. If sxf cannot safely refresh the core, it stops before launch.
3. Once 42 starts, run `sxf ticket 43 --resume implement` in another shell. Both get fresh leads. Plain `--resume` cannot continue a lead you closed.

If allowed variable names or writable folders changed, use `--refresh-access` for **each** affected ticket or spec while the dedicated core is free. On a shared core the flag changes only the access scope.

`--resume <phase> --refresh-access` rereads `.sxf/config/access` and `.sxf/config/access.local`. The run keeps its ID, core and recorded sxf release, which must support the flag. Later phases and delegates inherit the saved scope. Invalid settings or a failed save leave the previous record usable.

### After a restart

A restart of the machine or of herdr ends every agent terminal. Press Ctrl-C before you restart, then run `--resume` as usual. sxf calls an agent *lost* when herdr gives `stopped_by_restart` or `server_stop` as the reason its terminal ended.

`--resume` revives lost Claude Code, Codex, and Pi agents from their transcripts, each in a new herdr terminal in the same folder. It revives the lead of an unfinished phase, each sub-agent marked `interrupted=ready`, each lost sub-agent with a submitted task and no report or mark, and an idle parent that a descendant needs. It restores parent links from the lead down, then continues interrupted agents from the deepest level up. A continuation confirmed for the old lead terminal does not replace the continuation needed by a newly revived lead. Agents keep their names and reach their parent through `sxf agent`. The old terminals stay readable in herdr.

sxf does not revive these agents:

- A lost sub-agent whose label is `interrupting`, `resuming`, `submitted`, or `true`. sxf prints a command that revives it. Run it, inspect the new terminal, and clear or set the label as above.
- An agent without a `transcript` label, such as one from a run of an earlier version, or one whose start command sxf cannot read. For a lead, restart the phase with `--resume <phase>`. For a sub-agent, clear its interruption label with the command sxf prints for the original core and run `--resume` again.
- Agents from a phase where the lead already reported `done`.

sxf holds each parent's continue message until its descendants are handled, and pauses the lead while any recovery is unresolved. A missing parent needs a person to recover it.

A Pi agent gets its `transcript=pi:<id>` label at launch. On revival, Pi uses the same session ID, provider, model, and thinking level.

A Codex agent gets its `transcript` label after its first prompt, when Codex creates the transcript. If none appears within 10 minutes, the terminal shows a warning and the agent gets no label. On macOS, sxf finds the transcript with `lsof`.

## Credits

The `sxf-*` skills started as copies of skills from [mattpocock/skills](https://github.com/mattpocock/skills) by Matt Pocock, modified for saxby-flow. Each skill folder has a `NOTICE.md` with its origin and original licence. The `sxf-pr` skill also credits the `show-me` skill from [humanlayer/skills](https://github.com/humanlayer/skills).
