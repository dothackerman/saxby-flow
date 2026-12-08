Continue your interrupted task.
{{- with .LeadNow}} Your lead agent is now terminal {{.}}. Send your reports to {{.}}, not to its old address.{{end}}
{{- if .Moved}} Sub-agents moved to new terminals: {{range $i, $m := .Moved}}{{if $i}}, {{end}}{{$m.Old}} is now {{$m.New}}{{end}}.{{end}}
