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
	RunID, Attempt                                                        string
}

var shellWord = regexp.MustCompile(`^[a-zA-Z0-9_./:=+-]+$`)

//go:embed instructions/*.md
var instructionFiles embed.FS

var instructions = template.Must(template.ParseFS(instructionFiles, "instructions/*.md"))

func (run runInfo) agentCommand(m model, roots []string) []string {
	args := []string{run.Executable, "agent-env"}
	args = append(args, run.EnvNames...)
	for _, root := range roots {
		args = append(args, "--writable", root)
	}
	args = append(args, "--")
	return append(args, m.command()...)
}

func (run runInfo) roleCommand(m model) []string {
	return run.agentCommand(m, []string{run.GitDir})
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
	type roleCommand struct{ Name, Command string }
	data := struct {
		runInfo
		Phase   string
		Roles   []roleCommand
		Verdict verdictCommands
	}{runInfo: run, Phase: p.Name, Verdict: leadVerdictCommands()}
	for _, r := range p.Roles {
		data.Roles = append(data.Roles, roleCommand{r.Name, shellCommand(run.roleCommand(r.Model))})
	}
	var b strings.Builder
	if err := instructions.ExecuteTemplate(&b, "every-lead.md", data); err != nil {
		return "", err
	}
	return p.Lead.skillSigil() + p.Skill + "\n\n" + strings.TrimSpace(b.String()), nil
}
