package main

import (
	"embed"
	"fmt"
	"regexp"
	"strings"
	"text/template"
)

type runInfo struct {
	RefreshAccess, DedicatedCore                                          bool
	Repo                                                                  githubRepo
	Kind, Issue, Branch, BaseRef, Worktree, Worktrees, GitDir, Executable string
	EnvNames, AccessFolders                                               []string
	RunID, Attempt, RecordedPhase                                         string
	HerdrCore                                                             *checkoutCore
}

var shellWord = regexp.MustCompile(`^[a-zA-Z0-9_./:=+-]+$`)

//go:embed instructions/*.md
var instructionFiles embed.FS

var instructions = template.Must(template.ParseFS(instructionFiles, "instructions/*.md"))

func (run runInfo) agentCommand(m model, roots []string) []string {
	args := []string{run.Executable, "agent-env"}
	args = append(args, run.EnvNames...)
	args = append(args, (githubPreflight{repo: run.Repo.URL, worktree: run.Worktree}).args()...)
	for _, root := range append(roots, run.AccessFolders...) {
		args = append(args, "--writable", root)
	}
	args = append(args, "--")
	return append(args, harnesses[m.Harness].command(m)...)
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
	data := struct {
		runInfo
		Phase   string
		Verdict verdictCommands
	}{runInfo: run, Phase: p.Name, Verdict: leadVerdictCommands()}
	var b strings.Builder
	if err := instructions.ExecuteTemplate(&b, "every-lead.md", data); err != nil {
		return "", err
	}
	return fmt.Sprintf(harnesses[p.Lead.Harness].skillCall, p.Skill) + "\n\n" + strings.TrimSpace(b.String()), nil
}
