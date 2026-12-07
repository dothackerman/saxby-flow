package main

import (
	"embed"
	"encoding/json"
	"regexp"
	"strings"
	"text/template"
)

type runInfo struct {
	Repo                                                                  githubRepo
	Kind, Issue, Branch, BaseRef, Worktree, Worktrees, GitDir, Executable string
	EnvNames                                                              []string
}

var (
	codexModel = regexp.MustCompile(`^(gpt-|o[0-9])`)
	shellWord  = regexp.MustCompile(`^[a-zA-Z0-9_./:=+-]+$`)
)

//go:embed instructions/*.md
var instructionFiles embed.FS

var instructions = template.Must(template.ParseFS(instructionFiles, "instructions/*.md"))

func (m model) command(gitDir string) []string {
	if codexModel.MatchString(m.Name) {
		roots, _ := json.Marshal([]string{gitDir})
		return []string{"codex", "--no-daemon", "--approve-for-me", "-m", m.Name, "-c", "model_reasoning_effort=" + m.Effort, "-c", "check_for_update_on_startup=false", "-c", "sandbox_workspace_write.network_access=true", "-c", "sandbox_workspace_write.writable_roots=" + string(roots)}
	}
	return []string{"claude", "--permission-mode", "auto", "--model", "claude-" + strings.ReplaceAll(m.Name, ".", "-"), "--effort", m.Effort}
}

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
	sigil := "/"
	if codexModel.MatchString(p.Lead.Name) {
		sigil = "$"
	}
	call := sigil + p.Skill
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
	for _, r := range p.Roles {
		data.Roles = append(data.Roles, roleCommand{r.Name, shellCommand(run.agentCommand(r.Model))})
	}
	seamAdvisor := p.Skill == "sxf-implement" || p.Skill == "sxf-implement-spec"
	if seamAdvisor {
		astra := model{"gpt-6.2-astra", "high"}
		data.Roles = append(data.Roles, roleCommand{"Astra seam advisor", shellCommand(run.agentCommand(astra))})
	}
	names := []string{"every-lead.md"}
	if len(data.Roles) > 0 {
		names = append(names, "roles.md")
	}
	if name := p.Skill + ".md"; instructions.Lookup(name) != nil && name != "every-lead.md" && name != "roles.md" && name != "continue.md" && name != "tdd-seam.md" {
		names = append(names, name)
	}
	if seamAdvisor {
		names = append(names, "tdd-seam.md")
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
