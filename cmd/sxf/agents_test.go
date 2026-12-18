package main

import (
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
				for _, value := range []string{"sxf agent start", "sxf agent --help"} {
					if !strings.Contains(prompt, value) {
						t.Errorf("prompt lacks %q: %s", value, prompt)
					}
				}
				for _, old := range []string{"hc run", "hc send", "HC_TERMINAL_ID", run.Executable} {
					if strings.Contains(prompt, old) {
						t.Errorf("prompt exposes %q: %s", old, prompt)
					}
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

func TestUnshippedSkillPrompt(t *testing.T) {
	run := runInfo{Issue: "42", Branch: "feature", BaseRef: "abc123", Worktrees: "/repo-worktrees/42", GitDir: "/repo/.git", Executable: "/repo/.sxf/bin/sxf"}
	for _, tc := range []struct {
		shipped string
		lead    model
		roles   []role
	}{
		{"sxf-implement", legacyModel("opus-5.5", "medium"), nil},
		{"sxf-implement-spec", legacyModel("opus-5.5", "medium"), []role{{"implementer", legacyModel("sonnet-5.5", "medium")}}},
		{"sxf-code-review", legacyModel("gpt-6.2-astra", "medium"), []role{{"reviewer", legacyModel("gpt-6.2-sol", "medium")}}},
		{"sxf-pr", legacyModel("sonnet-5.5", "medium"), nil},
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
