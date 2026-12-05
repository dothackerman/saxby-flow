# A run branch with commits needs `--adopt` before its first use

`prepareRun` takes the run branch from GitHub. It is the branch of an open pull request that closes the issue, or a branch linked to the issue. Every person who can push to the repo can make either one. The lead agent starts in the run worktree, follows the skills and instruction files there, and runs commands without a question. A person who can push could thus run commands on the computer of the person who starts the run.

`checkAdopt` stops the run before `sxf` makes the local run branch from `origin/<run branch>`, if that branch has commits that are not in the default branch. The message names the pull request and its author. The run continues only with `--adopt`. `sxf` trusts the default branch with no question, because it is the branch that a repo protects with review.

The local run branch records the decision. When it exists, `sxf` uses it as it is and never moves it to a newer `origin/<run branch>`. One `--adopt` is thus enough for each run branch on each computer.

## Considered Options

- Use the branch only if the author of the pull request is the person who starts the run. A different person can push commits to that branch, so the author says nothing about the commits. Dropped.
- Check the author or the signature of each commit. The author of a commit is free text, and signatures need setup in every repo. Dropped.
- Ask a question on the terminal. A flag also works when a script starts the run. Dropped.
- Never use a branch that exists, and always make a new one. A run then cannot continue work that a person started by hand or on a different computer. Dropped.

## Consequences

`sxf` does not check what an agent pulls. If an agent runs `git pull` in the run worktree, later commits from `origin` arrive with no check.

This decision covers only the content of the run branch. The text of the issue also reaches the lead agent with no check.
