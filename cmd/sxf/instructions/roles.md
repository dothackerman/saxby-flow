Start every sub-agent the skill calls for with exactly this command for its role:
{{range .Roles}}- {{.Name}}: {{.Command}}
{{end}}Start each one without a task, wait until it is ready, then send it its task, so hc tracks the task.
