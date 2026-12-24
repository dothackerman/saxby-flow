# Keep phase-specific instructions in the skill

Saxby used to add instructions to the lead agent's prompt based on the name of a shipped skill. A repository that substituted its own skill silently lost those instructions. The skill now defines the work of the phase, including what to delegate, and Saxby gives every lead agent the same guidance on how to coordinate that work.

## Considered options

- Keeping extra instructions in Saxby made it easy to update shipped skills from their originals. A warning would have exposed missing instructions, but repositories still could not change them.
- Give each phase a separate prompt file. Repositories could edit it, but they would have to maintain two sources of instructions and depend on the values Saxby supplied to the prompt.

## Consequences

Saxby invokes each skill without arguments. The shared prompt supplies the run context, explains delegation through `sxf agent` and asks the lead to commit its work and report a phase verdict.

Custom skills must preserve the [branch and worktree conventions](../workflows.md#use-a-custom-skill). For example, the issue stays open during the run. The pull request names the issue it will close on merge so Saxby can find the run branch again (ADR 0003).

A run uses the skills in its run worktree. Installing or upgrading Saxby overwrites local edits to shipped skills. To keep a customization across upgrades, give the skill its own name and select it in the workflow.

Phase-specific actions also apply when someone invokes a shipped skill by hand. For example, `sxf-code-review` instructs the agent to commit and push its fixes.
