# saxby-flow

`sxf` turns a planned GitHub issue into a pull request ready for review.
One command starts a run. Coding agents implement the change, review it against the issue and your coding standards, and fix what they find.

Use `sxf ticket 42` for a single change, such as a bug fix.
If issue 17 has sub-issues, `sxf spec 17` can run independent tickets in parallel and combine their changes in one pull request.

Agents work in a separate Git worktree and push to the run branch.
The default workflows leave your default branch unchanged. You decide whether to merge.
You can watch them in [Herdr](https://herdr.dev), stop a run, and resume it later.

## Install

Releases support Linux on amd64 and macOS on Apple silicon or Intel. Put these tools on your `PATH`.

- Git and the [GitHub CLI](https://cli.github.com/). Sign in with `gh auth login`.
- Herdr's `hc` command.
- At least one coding agent harness. Choose Claude Code (`claude`), Codex (`codex`), or Pi (`pi`).

**The default workflows use both Claude Code and Codex.** If you use only one or prefer Pi, [change the models](docs/workflows.md#choose-a-model) after setup.

Run the installer at the root of your project. You need permission to push branches and open pull requests on the GitHub repository at `origin`.
If you already use `sxf`, the installer [upgrades this checkout](docs/installation.md#upgrade-or-repair-a-checkout) and replaces the shipped skills.

```sh
gh release download -R dothackerman/saxby-flow -p install.sh -O - | sh
```

Review the cache folders that setup proposes. Codex agents can write to any folder you accept.
For scripts, see [Install without prompts](docs/installation.md#install-without-prompts).

If your shell cannot find `sxf`, run `export PATH="$HOME/.local/bin:$PATH"`.
Check that `sxf --version` prints the release in `.sxf/version`.

## First run

Agents run commands unattended. Use only repositories and issues you trust.
For Pi, review the project's settings and extensions first. `sxf` passes `--approve` and adds no sandbox.

1. Check the models in `.sxf/config/ticket.md` and `.sxf/config/spec.md`. If you use Claude Code or Codex, open the project in each one you use and answer the trust prompt.
2. Review [agent access](docs/access.md) and the files listed by setup. Put your test commands in `AGENTS.md` so the agents know what to run.
3. Commit and push the setup files. If you use a pull request for setup, merge it first. New run branches start from the default branch on GitHub.

Choose one open issue that is ready to implement. Replace the example number with its GitHub issue number.

| Work item | GitHub issue | Command |
| --- | --- | --- |
| Ticket | No sub-issues, even if it belongs to a spec | `sxf ticket 42` |
| Spec | One or more sub-issues, including closed ones | `sxf spec 17` |

Run the command in the checkout or a subfolder. If you choose the wrong workflow, `sxf` prints the command to use.

At startup, `sxf` prints the run branch, the run worktree, and the phases.
The [default phases](docs/workflows.md#change-the-phases) are `implement`, `review`, and `pr`.
When the run finishes, follow the pull request link in your terminal.

To stop, press **Ctrl+C** once and wait for `sxf` to finish.
To resume ticket #42, run `sxf ticket 42 --resume` in the same checkout.

## Guides

- [Install, upgrade, or repair a checkout](docs/installation.md)
- [Change phases, models, and skills](docs/workflows.md)
- [Delegate work and report a phase verdict](docs/agent-commands.md)
- [Configure agent access and Herdr](docs/access.md)
- [Resume a run or restart a phase](docs/resume.md)

These guides describe `main`. Check the [changelog](CHANGELOG.md) to see which features your release includes.
See the [glossary](GLOSSARY.md) for project terms.

## Help and contributions

[Report suspected vulnerabilities privately](SECURITY.md). Keep security details out of public issues.

For questions, bug reports, and suggestions, [open a GitHub issue](https://github.com/dothackerman/saxby-flow/issues).
We accept contributions through issues only. We do not accept external pull requests.
See [how to write a useful issue](CONTRIBUTING.md).

## License and credits

saxby-flow is source-available under the [MIT + NO CLAUDE License (MITNC-1.0)](LICENSE).
Section 2 excludes Anthropic and its affiliates. Independent users can choose their own tools, including Claude Code, for their own non-Anthropic purposes.
That choice grants Anthropic no rights to retain the work or use it for training or evaluation.

Third-party material keeps its original license.
The [shipped skills](assets/skills) adapt work by [Matt Pocock](https://github.com/mattpocock/skills).
Each skill's `NOTICE.md` lists its origin and license.
[`sxf-pr`](assets/skills/sxf-pr/CREDITS.md) also credits `show-me` from [humanlayer/skills](https://github.com/humanlayer/skills).
