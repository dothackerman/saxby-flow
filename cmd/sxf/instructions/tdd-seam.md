Use the Astra seam advisor only for a required test whose seam has no recorded agreement. For each uncovered decision, create a separate detached worktree at the current implementation commit. Start a fresh herdr terminal there with `hc run --bg --parent "$HC_TERMINAL_ID" --cwd "$advisor_worktree" --` followed by the Astra seam advisor command above. Set `advisor_worktree` to the detached worktree path. Wait until the terminal is ready before sending the task.

Give the advisor a read-only decision task. Include the current commit, the ticket reference, the spec reference if there is one, and any context needed to understand the missing agreement. Describe what behavior needs coverage. Limit the task to reading the issue context, inspecting the worktree, and reporting the decision. Ask for a public seam, what it should catch and what it would miss, and why it fits the work. If the advisor cannot choose, ask it to name the exact decision the maintainer needs to make.

Run `printenv HC_TERMINAL_ID` in your own terminal. In the advisor's task, include the following commands with your terminal ID in place of `LEAD_ID`:

- Send the decision as one text argument to `hc send LEAD_ID`, then run `hc send LEAD_ID 'done'`.
- If you cannot choose a seam, run `hc send LEAD_ID 'blocked: <reason>'` with the exact unresolved decision in place of `<reason>`.

Have the advisor state its decision or blocker in its final message, so you can retrieve the result with `hc read` if the send fails. Remove the detached worktree after the advisor finishes and you collect its result.

If Astra cannot start or return a decision, check the terminal and retry recoverable failures with the same role. If Astra still cannot provide a concrete seam, report the affected ticket and the specific unresolved decision or launch failure as the blocked phase verdict for the maintainer.
