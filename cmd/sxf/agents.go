package main

import (
	"embed"
	"regexp"
	"strings"
	"text/template"
)

type runInfo struct {
	Repo                                                                  githubRepo
	Kind, Issue, Branch, BaseRef, Worktree, Worktrees, GitDir, Executable string
	EnvNames                                                              []string
}

var shellWord = regexp.MustCompile(`^[a-zA-Z0-9_./:=+-]+$`)

//go:embed instructions/*.md
var instructionFiles embed.FS

var instructions = template.Must(template.ParseFS(instructionFiles, "instructions/*.md"))

func (run runInfo) agentCommand(m model) []string {
	args := []string{run.Executable, "agent-env"}
	args = append(args, run.EnvNames...)
	args = append(args, "--")
	return append(args, m.command(run.GitDir)...)
}

func quoteArg(arg string) string {
	if shellWord.MatchString(arg) {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'"
}

func shellCommand(args []string) string {
	words := make([]string, len(args))
	for i, arg := range args {
		words[i] = quoteArg(arg)
	}
	return strings.Join(words, " ")
}

func buildPrompt(p phase, run runInfo) (string, error) {
	call := p.Lead.skillSigil() + p.Skill
	switch p.Skill {
	case "sxf-pr":
	case "sxf-code-review":
		call += " " + run.BaseRef
	default:
		call += " #" + run.Issue
	}
	type roleCommand struct{ Name, Command string }
	data := struct {
		runInfo
		Phase, QuotedBranch string
		Roles               []roleCommand
	}{runInfo: run, Phase: p.Name, QuotedBranch: quoteArg(run.Branch)}
	names := []string{"every-lead.md"}
	if len(p.Roles) > 0 {
		names = append(names, "roles.md")
		for _, r := range p.Roles {
			data.Roles = append(data.Roles, roleCommand{r.Name, shellCommand(run.agentCommand(r.Model))})
		}
	}
	if name := p.Skill + ".md"; instructions.Lookup(name) != nil && name != "every-lead.md" && name != "roles.md" && name != "continue.md" {
		names = append(names, name)
	}
	parts := []string{call}
	for _, name := range names {
		var b strings.Builder
		if err := instructions.ExecuteTemplate(&b, name, data); err != nil {
			return "", err
		}
		parts = append(parts, strings.TrimSpace(b.String()))
	}
	return strings.Join(parts, "\n\n"), nil
}
