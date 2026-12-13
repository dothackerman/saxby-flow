# Share releases and pin each checkout

Proposed for maintainer approval.

Linked worktrees need access to the same executable, and an interrupted run may need an older release after the checkout upgrades. Store verified releases side by side in the user's data directory. Commit the version for new runs in each checkout and retain the selected release in the run record.

## Considered Options

The checkout-local launcher depended on an ignored binary that linked worktrees lacked. Replacing that binary also changed what a recorded launch command would execute. A single global binary would solve discovery but still redirect old commands on upgrade.
