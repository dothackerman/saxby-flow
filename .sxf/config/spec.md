# Spec phases

A phase is a `## name` heading. Phases run top to bottom. Add, delete, or move a phase to change the run. Under a heading, write one setting per line:

    skill: sxf-code-review
    lead: gpt-6.2-astra:medium
    reviewer: gpt-6.2-sol:medium

`skill` is the skill of the lead agent. `lead` is its model, written `model:effort`. Any other key names a sub-agent role and its model. A line that starts with four spaces is a note.

## implement
skill: sxf-implement-spec
lead: gpt-6.3-astra:medium
implementer: gpt-6.2-sol:high
merger: gpt-6-luna:high

## review
skill: sxf-code-review
lead: gpt-6.3-astra:medium
reviewer: gpt-6.2-sol:high

## pr
skill: sxf-pr
lead: gpt-6.1-terra:high