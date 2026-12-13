package main

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/dothackerman/saxby-flow/assets"
)

func TestDefaultPrompts(t *testing.T) {
	run := runInfo{Issue: "4711", Branch: "run-branch-q7", BaseRef: "base-ref-z3", Worktrees: "/worktrees-w5", GitDir: "/repo/.git", Executable: "/repo/.sxf/bin/sxf"}
	skillCall := map[string]string{
		"sxf-implement":      "/sxf-implement",
		"sxf-implement-spec": "/sxf-implement-spec",
		"sxf-code-review":    "$sxf-code-review",
		"sxf-pr":             "/sxf-pr",
	}
	verdicts := leadVerdictCommands()
	var subAgentRules string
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
				p.Name += "-p9"
				prompt, err := buildPrompt(p, run)
				if err != nil {
					t.Fatal(err)
				}
				first, rest, _ := strings.Cut(prompt, "\n")
				if want := skillCall[p.Skill]; first != want || !strings.HasPrefix(rest, "\n") {
					t.Errorf("prompt does not start with %q and an empty line:\n%s", want, prompt)
				}
				for _, value := range []string{p.Name, run.Issue, run.Branch, run.BaseRef, run.Worktrees, verdicts.Done, verdicts.Blocked} {
					if !strings.Contains(rest, value) {
						t.Errorf("prompt lacks %q:\n%s", value, prompt)
					}
				}
				groups := strings.Split(strings.TrimPrefix(rest, "\n"), "\n\n")
				if want := 3 + min(len(p.Roles), 1); len(groups) != want {
					t.Fatalf("prompt has %d groups, want %d:\n%s", len(groups), want, prompt)
				}
				for _, value := range []string{run.Issue, run.Branch, run.BaseRef, run.Worktrees} {
					if !strings.Contains(groups[0], value) {
						t.Errorf("the first group of the prompt lacks the run value %q:\n%s", value, prompt)
					}
				}
				if subAgentRules == "" {
					subAgentRules = groups[1]
				} else if groups[1] != subAgentRules {
					t.Errorf("the rules for sub-agents differ between phases:\n%s\n\n%s", subAgentRules, groups[1])
				}
				for _, r := range p.Roles {
					if command := shellCommand(run.roleCommand(r.Model)); !strings.Contains(groups[2], command) {
						t.Errorf("the third group of the prompt lacks the command of role %s, %q:\n%s", r.Name, command, prompt)
					}
				}
				last := groups[len(groups)-1]
				if !strings.Contains(last, verdicts.Done) || !strings.Contains(last, verdicts.Blocked) {
					t.Errorf("the last group of the prompt lacks the verdict commands:\n%s", prompt)
				}
				if len(p.Roles) == 0 && strings.Contains(prompt, run.Executable) {
					t.Errorf("prompt of a phase without roles has a role command:\n%s", prompt)
				}
				for _, left := range []string{"{{", "<no value>"} {
					if strings.Contains(prompt, left) {
						t.Errorf("prompt has template text %q left:\n%s", left, prompt)
					}
				}
			})
		}
	}
}

func TestVerdictCommandsSetTheLabelTheSupervisorReads(t *testing.T) {
	verdicts := leadVerdictCommands()
	for command, want := range map[string]string{
		verdicts.Done:    labelVerdict + "=" + doneVerdict,
		verdicts.Blocked: labelVerdict + "=" + blockedVerdict + ": <reason>",
	} {
		script := "hc() { printf '%s\\0' \"$@\"; }; " + command
		cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
		cmd.Env = []string{"HC_TERMINAL_ID=t1"}
		out, err := cmd.Output()
		if got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"); err != nil || !slices.Equal(got, []string{"label", "t1", want}) {
			t.Errorf("%s ran hc with %q, %v, want label t1 %q", command, got, err, want)
		}
	}
}

func TestUnshippedSkillPrompt(t *testing.T) {
	run := runInfo{Issue: "42", Branch: "feature", BaseRef: "abc123", Worktrees: "/repo-worktrees/42", GitDir: "/repo/.git", Executable: "/repo/.sxf/bin/sxf"}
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
		command := shellCommand(run.roleCommand(tc.sub))
		if strings.Count(prompt, command) != 1 {
			t.Fatalf("expected the role command %q once in %q", command, prompt)
		}
		script := "set -- " + command + "; printf '%s\\0' \"$@\""
		out, err := exec.CommandContext(t.Context(), "sh", "-c", script).Output()
		want := append([]string{run.Executable, "agent-env", "JAVA_HOME", "GOPRIVATE", "--writable", run.GitDir, "--"}, tc.sub.command()...)
		if err != nil || want[7] != tc.program || string(out) != strings.Join(want, "\x00")+"\x00" {
			t.Fatalf("role command = %q, %v, want %q", out, err, want)
		}
	}
}
