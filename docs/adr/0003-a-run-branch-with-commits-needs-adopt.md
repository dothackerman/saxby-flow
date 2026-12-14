# Require `--adopt` before creating a local run branch with work outside the default branch

Anyone who can push to the run branch can change the instructions the lead agent follows while running commands unattended. Saxby assumes the repository protects its default branch through review. Before creating a local run branch from a remote branch with commits outside the default branch's history, Saxby requires `--adopt`.

## Considered options

- Trust the pull request author. Other contributors can push to the same branch.
- Check commit authors or signatures. Authors are self-declared, and signature verification requires setup.
- Ask for confirmation at the terminal. An explicit flag also works in scripts.
- Always start a new branch. That would prevent continuing work started by hand or in another clone.

## Consequences

The rule applies whether Saxby found the branch through an open pull request that closes the issue or through a branch linked to the issue. The adoption message identifies the source and shows how to inspect the commits.

An existing local run branch is sufficient evidence of trust in that clone. Saxby reuses it without advancing it to the latest remote commit. A second clone on the same computer makes its own adoption decision.

The check covers the initial branch contents. It leaves issue text and any commits an agent later pulls outside its scope.
