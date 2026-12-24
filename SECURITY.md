# Security policy

## Report a vulnerability privately

Open [saxby-flow security advisories](https://github.com/dothackerman/saxby-flow/security/advisories) and select **Report a vulnerability**.
Keep the details out of public issues, comments, and pull requests.

Include the following information if available.

- The output of `sxf --version` in the affected checkout, your operating system, and the versions of Herdr and the harness.
- The command, workflow, and phase where the problem occurred.
- The smallest example that reproduces the problem with dummy credentials and a test repository.
- What you expected, what happened, and which files, credentials, or repositories someone could access.

Remove secrets and private repository content. Share relevant excerpts instead of full transcripts or environment dumps.
If you are unsure whether a problem affects security, report it privately first.

## Supported versions

We provide security fixes for the [latest stable release](https://github.com/dothackerman/saxby-flow/releases/latest).
If you found a problem in an older release, include that version in your report.

An [upgrade](docs/installation.md#upgrade-or-repair-a-checkout) changes the release for new runs.
Resuming a run uses its recorded release, even when you restart a phase by name.
If a security fix affects a stopped run, check the advisory before you resume.

## What agents can access

Agents run commands unattended. Review the issue, run branch, and skills before you start a run.
Anyone who can change those instructions can influence what the agents do.

- A separate run worktree shares Git metadata with your checkout. Agents can commit and push changes with your credentials.
- The [agent access scope](docs/access.md) controls which environment variable names pass through to agents and which extra folders Codex can write to.
  Harnesses can also use their normal login files. A writable cache can affect later builds.
- Claude Code and Pi do not use the Codex folder list. `sxf` adds no sandbox for Pi and passes `--approve` to load project settings and extensions.

Report unexpected access privately. Examples include a filtered variable reaching an agent or a resume sending instructions to an unrelated Herdr terminal.
