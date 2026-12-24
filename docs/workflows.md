# Configure a workflow

A workflow defines the phases for a work item. A run carries out that workflow for one ticket or spec.
Edit `.sxf/config/ticket.md` or `.sxf/config/spec.md` in the checkout where you start the run.
See the shipped [ticket workflow](../assets/config/ticket.md) and [spec workflow](../assets/config/spec.md).

## Choose a model

Check every `lead` and role in the workflow. The defaults use Claude Code for implementation and the pull request, and Codex for review.
If you have one harness, change every model that needs another harness. Leave the `skill` lines unchanged.

| Harness | Command on `PATH` | Example setting |
| --- | --- | --- |
| Claude Code | `claude` | `lead: opus-5.5:medium` |
| Codex | `codex` | `lead: gpt-6.2-astra:medium` |
| Pi | `pi` | `lead: pi:github-copilot:claude-opus-5.5:medium` |

Use a model your account can access. For Claude Code and Codex, write `model:effort`.
Names that start with `gpt-` or `o` followed by a digit select Codex. Other names select Claude Code.

For example, to run the review phase with Claude Code alone, replace its settings with this block.

```text
## review
skill: sxf-code-review
lead: opus-5.5:medium
reviewer: sonnet-5.5:medium
```

### Use Pi

Run `pi --list-models`. Copy the exact model ID to avoid a partial match.
Use `pi:<provider>:<model>:<effort>` without spaces. The model ID can contain colons, as in `qwen3:32b`.
Pi receives the provider and model unchanged. Its thinking levels are `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, and `max`.

You can mix providers and harnesses in one phase. These settings illustrate a lead agent and several roles.

```text
lead: pi:github-copilot:claude-opus-5.5:medium
reviewer: pi:github-copilot:gpt-6.2-astra:medium
implementer: pi:github-copilot:gemini-4-neon:medium
merger: pi:github-copilot:mai-code-2:medium
```

Other examples include `pi:openai-codex:gpt-6.2-astra:medium` for a Codex subscription and `pi:claude-bridge:claude-opus-5-5:medium` with the claude-bridge extension.
The run summary shows the full setting.

`sxf` passes `--approve` to Pi. Review the repository's Pi settings and extensions before a run.
`sxf` adds no sandbox for Pi. If you use a devcontainer or sandbox extension, allow access to the Git directory and the Herdr socket.
In a linked worktree, the Git directory is outside the checkout.

## Change the phases

`sxf` reads phases from top to bottom. Add, move, or remove a `## name` heading and its settings to change the order.
Give each phase a unique name of up to 16 lowercase letters, digits, or hyphens.
Write one setting per line. Indent notes with four spaces.

| Setting | Meaning |
| --- | --- |
| `skill` | The skill that tells the lead agent what to do |
| `lead` | The model and thinking effort for the lead agent |
| Any other key | A role that fixes the model and thinking effort for a sub-agent |

The default phases use the following skills.

1. **Implement.** For a [ticket](../assets/skills/sxf-implement/SKILL.md), the lead agent works test-first and opens a draft pull request. For a [spec](../assets/skills/sxf-implement-spec/SKILL.md), the lead agent starts a sub-agent for each ready ticket. Independent tickets can proceed in parallel. The lead agent coordinates merges into the run branch one at a time.
2. **Review.** [Reviewers](../assets/skills/sxf-code-review/SKILL.md) compare changes since the base ref with the issue and your coding standards. The lead agent fixes findings and pushes the changes.
3. **Pull request.** The [lead agent](../assets/skills/sxf-pr/SKILL.md) writes the pull request description and marks the pull request ready for review.

Put test commands and other verification instructions in `AGENTS.md`. The shipped skills follow your repository's instructions.
`sxf` runs no separate verification command.

## Use a custom skill

1. Give the skill its own name. Every install replaces the shipped skills.
2. Set `skill` to that name in the phase. Commit and push the skill so the run worktree contains it.
3. Use [`sxf agent`](agent-commands.md) for delegation and reports. Remove any instructions to create Herdr terminals, wait for readiness, or pass terminal addresses.

`sxf` calls the skill without arguments. The lead agent receives the issue, run branch, base ref, worktrees folder, and instructions to delegate and report a phase verdict.
For Pi, `sxf` looks for `<name>/SKILL.md` in `.agents/skills` or `.pi/skills` and calls `/skill:<name>`.
`sxf` disables native delegation for Claude Code and Codex agents that it starts or revives. Other sessions keep their settings.

Keep these conventions so later phases and [resume](resume.md) can find the work.

- Leave the issue open during the run.
- Make the pull request close the issue on merge. `sxf` uses that link to find the run branch.
- For a spec, link each ticket branch to its ticket. Delete ticket branches during cleanup.
- Keep ticket worktrees outside the run worktree.
