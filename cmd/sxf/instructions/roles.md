Start every sub-agent the skill calls for with exactly this command for its role:
{{range .Roles}}- {{.Name}}: {{.Command}}
{{end}}Start each one without a task, wait until it is ready, then send it its task, so hc tracks the task.
Before sending a task, run `printenv HC_TERMINAL_ID` in your own terminal to get your terminal ID.
Include both report commands below in every task, with your actual terminal ID in place of `LEAD_ID`.
Tell the sub-agent to run `hc send LEAD_ID 'done'` when the task is complete or `hc send LEAD_ID 'blocked: <reason>'` when it is blocked. Ask it to replace `<reason>` with the reason it is blocked.
