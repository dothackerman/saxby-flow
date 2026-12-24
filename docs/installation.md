# Install and upgrade saxby-flow

For a new repository, start with [Install](../README.md#install). The published installer sets up `~/.local/bin/sxf`.
It downloads the latest release and verifies the binary's checksum, or reuses the local copy.
Only the repository root triggers checkout setup. Elsewhere, the installer sets up the shared command alone.

## Install without prompts

To install the checkout and leave folder choices for later, run the installer with `--no-input`.

```sh
gh release download -R dothackerman/saxby-flow -p install.sh -O - | sh -s -- --no-input
```

To accept all proposed writable folders and create missing ones, use `--yes` instead.

```sh
gh release download -R dothackerman/saxby-flow -p install.sh -O - | sh -s -- --yes
```

Both options skip the `PATH` prompt and leave shell profiles unchanged.
You can also use either option with `sxf install` and [`sxf configure`](access.md#configure-dev-tool-folders).

Without either option, setup reads answers from the terminal even when you pipe the installer into `sh`.
If `~/.local/bin` is missing from `PATH`, the installer offers to update your shell profile.
Without a terminal, it prints the line to add.
To review the script first, download `install.sh` from the [latest release](https://github.com/dothackerman/saxby-flow/releases/latest).
Run `sh install.sh --no-modify-path` to skip the profile prompt.

## Check the installation

From the checkout, compare the output of these commands. Both should show the same release tag.

```sh
sxf --version
cat .sxf/version
```

Setup lists the files to commit and push.

| Path | Purpose |
| --- | --- |
| `.sxf/version` | Release for new runs in this checkout |
| `.sxf/config/ticket.md` and `.sxf/config/spec.md` | [Workflows](workflows.md) |
| `.sxf/config/access` | Shared [agent access scope](access.md) |
| `.agents/skills/sxf-*` | Shipped skills |
| `.claude/skills/sxf-*` | Relative symlinks to the shipped skills |
| `.sxf/.gitignore` | Rules that keep local settings and run records out of Git |

Keep each shipped skill's `LICENSE` and `NOTICE.md` when you commit it.
The [saxby-flow license](../LICENSE) covers saxby-flow's changes to the skill.
The original material keeps the terms in `NOTICE.md`.

`sxf` uses the nearest `.sxf/version`, including in subfolders and linked worktrees.
Outside a configured checkout, `sxf --version` shows the shared default.
The shared command downloads and verifies missing releases. It keeps older releases alongside newer ones.

| System | Release folder |
| --- | --- |
| Linux | `$XDG_DATA_HOME/sxf/releases`, by default `~/.local/share/sxf/releases` |
| macOS | `~/Library/Application Support/sxf/releases` |

## Upgrade or repair a checkout

Finish or abandon runs from before v0.4.0 before you upgrade. Shared releases cannot resume those runs.
For later runs, keep [the local run record](resume.md#keep-the-run-record). A resume uses the recorded release.

Every install replaces shipped skills. To keep a custom skill, [give it a separate name](workflows.md#use-a-custom-skill).
Setup preserves your workflow settings, roles, agent access scope, and saved folder choices. Other checkouts keep their pins.

1. Choose the command for the release you want. Run it at the repository root.
2. Review the paths in the setup report. Include the pin, skills, symlinks, and any changes to settings or tracked files.
3. Commit and push the changes before you start a new run.

| Goal | Command |
| --- | --- |
| Upgrade to the latest published release | [Run the published installer again](../README.md#install) |
| Upgrade to the shared default already on this machine | `sxf install --upgrade` |
| Repair the checkout at its current pin | `sxf install` |

### Migrate older files

For v0.3.0 checkouts, setup removes the old `./sxf` launcher and `.sxf/bin/sxf`.
It leaves unrelated commands named `sxf` in place. Use the shared `sxf` command after migration.

Setup preserves custom rules in `.sxf/.gitignore` and adds any missing rules.
If `.sxf/config/access` is missing, setup converts `.sxf/config/env.md` to `access`.
It keeps variable names and turns notes into comments. If both files exist, setup keeps both and warns that `sxf` uses `access`.
Include any deletions of the tracked launcher or `env.md` in your commit.

## Retry a failed or interrupted upgrade

If a required change fails, setup restores the previous files.
Fix the path or setting in the error. For an invalid pin, restore a published release tag in `.sxf/version`.
A v0.3.0 checkout can start without a pin.

Wait for any other installer in this checkout to finish. Rerun the published installer at the repository root.
After an interruption, setup restores the previous checkout before it checks the pin.

If recovery stops, keep the directory in the error message. Fix the reported problem and rerun the installer.
Setup keeps a journal in the worktree's Git metadata.
If the metadata lives on another filesystem, setup also uses a Git-ignored `.sxf-install-*` directory in the checkout root.
Leave both locations intact until setup removes the recovery files.

If installation succeeded but a dev-tool needs attention, fix the reported problem and run `sxf configure`.
