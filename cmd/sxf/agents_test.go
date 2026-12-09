package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/dothackerman/saxby-flow/assets"
)

func TestDefaultPrompts(t *testing.T) {
	const common = "You are the lead agent of the '%s' phase of an unattended delivery run for issue #42. Nobody will answer questions.\nThe current branch 'feature' is the run branch, the integration branch for this work. The base ref is abc123. The worktrees folder of the run is /repo-worktrees.\nStart every sub-agent the skill calls for as a herdr terminal. Do not use the built-in sub-agent tool of Claude Code or Codex. The command `hc --skill` prints the manual.\nA sub-agent is finished when it reports done or goes idle. Never use `hc kill` and `hc rm` on an agent.\nCommit all your work. Your last command is `hc label \"$HC_TERMINAL_ID\" verdict=done` when the phase is complete, or `hc label \"$HC_TERMINAL_ID\" \"verdict=blocked: <reason>\"` if you cannot complete it. Then say the same in your final message."
	const rolesOpen = "Start every sub-agent the skill calls for with exactly this command for its role:\n"
	const rolesEnd = "\nStart each one without a task, wait until it is ready, then send it its task, so hc tracks the task.\n" +
		"Before sending a task, run `printenv HC_TERMINAL_ID` in your own terminal to get your terminal ID.\n" +
		"Include both report commands below in every task, with your actual terminal ID in place of `LEAD_ID`.\n" +
		"Tell the sub-agent to run `hc send LEAD_ID 'done'` when the task is complete or `hc send LEAD_ID 'blocked: <reason>'` when it is blocked. Ask it to replace `<reason>` with the reason it is blocked."
	want := map[string][]string{
		"sxf-implement":      {"/sxf-implement"},
		"sxf-implement-spec": {"/sxf-implement-spec", rolesOpen + "- implementer: /repo/.sxf/bin/sxf agent-env -- claude --permission-mode auto --model claude-sonnet-5-5 --effort medium\n- merger: /repo/.sxf/bin/sxf agent-env -- claude --permission-mode auto --model claude-haiku-5-5 --effort high" + rolesEnd},
		"sxf-code-review":    {"$sxf-code-review", rolesOpen + "- reviewer: /repo/.sxf/bin/sxf agent-env -- codex --no-daemon --approve-for-me -m gpt-6.2-sol -c model_reasoning_effort=medium -c check_for_update_on_startup=false -c sandbox_workspace_write.network_access=true -c 'sandbox_workspace_write.writable_roots=[\"/repo/.git\"]'" + rolesEnd},
		"sxf-pr":             {"/sxf-pr"},
	}
	for _, kind := range []string{"ticket", "spec"} {
		b, err := assets.Files.ReadFile("config/" + kind + ".md")
		if err != nil {
			t.Fatal(err)
		}
		phases, err := parseConfig(string(b))
		if err != nil || len(phases) != 3 {
			t.Fatal(phases, err)
		}
		for _, p := range phases {
			t.Run(kind+"/"+p.Name, func(t *testing.T) {
				got, err := buildPrompt(p, runInfo{Issue: "42", Branch: "feature", BaseRef: "abc123", Worktrees: "/repo-worktrees", GitDir: "/repo/.git", Executable: "/repo/.sxf/bin/sxf"})
				parts := want[p.Skill]
				expected := strings.Join(append([]string{parts[0], fmt.Sprintf(common, p.Name)}, parts[1:]...), "\n\n")
				if err != nil || got != expected {
					t.Fatalf("got:\n%s\nerror: %v\nwant:\n%s", got, err, expected)
				}
			})
		}
	}
}

func TestUnshippedSkillPrompt(t *testing.T) {
	run := runInfo{Issue: "42", Branch: "feature", BaseRef: "abc123", Worktrees: "/repo-worktrees", GitDir: "/repo/.git", Executable: "/repo/.sxf/bin/sxf"}
	for _, tc := range []struct {
		shipped string
		lead    model
		roles   []role
	}{
		{"sxf-implement", model{"opus-5.5", "medium"}, nil},
		{"sxf-implement-spec", model{"opus-5.5", "medium"}, []role{{"implementer", model{"sonnet-5.5", "medium"}}}},
		{"sxf-code-review", model{"gpt-6.2-astra", "medium"}, []role{{"reviewer", model{"gpt-6.2-sol", "medium"}}}},
		{"sxf-pr", model{"sonnet-5.5", "medium"}, nil},
	} {
		t.Run(tc.shipped, func(t *testing.T) {
			shipped, err := buildPrompt(phase{Name: "build", Skill: tc.shipped, Lead: tc.lead, Roles: tc.roles}, run)
			if err != nil {
				t.Fatal(err)
			}
			own, err := buildPrompt(phase{Name: "build", Skill: "our-build", Lead: tc.lead, Roles: tc.roles}, run)
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.Replace(shipped, tc.shipped, "our-build", 1); own != want {
				t.Fatalf("got:\n%s\nwant:\n%s", own, want)
			}
		})
	}
}

func TestMixedAgentRoleCommand(t *testing.T) {
	run := runInfo{Executable: "/repo with 'quote/.sxf/bin/sxf", GitDir: "/repo with 'quote/.git", EnvNames: []string{"JAVA_HOME", "GOPRIVATE"}}
	claude := model{"opus-5.5", "medium"}
	codex := model{"gpt-6.2-sol", "high"}
	for _, tc := range []struct {
		lead, sub model
		program   string
	}{
		{claude, codex, "codex"},
		{codex, claude, "claude"},
	} {
		p := phase{Name: "implement", Skill: "sxf-implement", Lead: tc.lead, Roles: []role{{"helper", tc.sub}}}
		prompt, err := buildPrompt(p, run)
		if err != nil {
			t.Fatal(err)
		}
		const prefix = "- helper: "
		for line := range strings.SplitSeq(prompt, "\n") {
			command, ok := strings.CutPrefix(line, prefix)
			if !ok {
				continue
			}
			script := "set -- " + command + "; printf '%s\\0' \"$@\""
			out, err := exec.CommandContext(t.Context(), "sh", "-c", script).Output()
			want := append([]string{run.Executable, "agent-env", "JAVA_HOME", "GOPRIVATE", "--"}, tc.sub.command(run.GitDir)...)
			if err != nil || want[5] != tc.program || string(out) != strings.Join(want, "\x00")+"\x00" {
				t.Fatalf("role command = %q, %v, want %q", out, err, want)
			}
			break
		}
		if strings.Count(prompt, "\n"+prefix) != 1 {
			t.Fatalf("expected one role command in %q", prompt)
		}
	}
}
