Use exactly this command to start a sub-agent of each role:
{{- range .Roles}}
- {{.Name}}: {{.Command}}
{{- end -}}
