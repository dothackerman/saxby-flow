package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/dothackerman/saxby-flow/assets"
)

func TestDefaultPrompts(t *testing.T) {
	const advisor = "- Astra seam advisor: /repo/.sxf/bin/sxf agent-env -- codex --no-daemon --approve-for-me -m gpt-6.2-astra -c model_reasoning_effort=high -c check_for_update_on_startup=false -c sandbox_workspace_write.network_access=true -c 'sandbox_workspace_write.writable_roots=[\"/repo/.git\"]'"
	const common = "You are the lead agent of the '%s' phase of an unattended delivery run for issue #42. Nobody will answer questions.\nThe current branch 'feature' is the run branch, the integration branch for this work. The base ref is abc123.\nStart every sub-agent the skill calls for as a herdr terminal. Do not use the built-in sub-agent tool of Claude Code or Codex. The command `hc --skill` prints the manual.\nA sub-agent is finished when it reports done or goes idle. Never use `hc kill` and `hc rm` on an agent.\nCommit all your work. Your last command is `hc label \"$HC_TERMINAL_ID\" verdict=done` when the phase is complete, or `hc label \"$HC_TERMINAL_ID\" \"verdict=blocked: <reason>\"` if you cannot complete it. Then say the same in your final message."
	const rolesOpen = "Start every sub-agent the skill calls for with exactly this command for its role:\n"
	const rolesEnd = "\nStart each one without a task, wait until it is ready, then send it its task, so hc tracks the task."
	const review = "Fix what the review finds, run the tests, commit, and push. Post the judgement calls that you declined as one PR comment.\n\n" +
		"Tell each reviewer to end its report, outside the word limit, with a list of every file changed since the base ref marked as reviewed or skipped with a reason; reviewed files may be grouped by folder, and each skipped file is named on its own. " +
		"Compare each list with the files changed since the base ref, personally review on both axes any file a reviewer omits or skips for a reason other than being generated, vendored, binary, or a lock file, handle any findings as usual, and keep the lists to your final message."
	want := map[string][]string{
		"sxf-implement": {
			"/sxf-implement #42",
			rolesOpen + advisor + rolesEnd,
			"Call `sxf-tdd` where test-first development is applicable to the ticket. Follow its unattended seam confirmation. Cite the source of each recorded agreement when writing down the seams. If a required seam lacks a recorded agreement, follow the Astra seam advisor instructions below. Record the returned decision before writing the first test at that seam.",
			"Open a draft PR marked as closing ticket #42. Leave the issue open. The PR closes it.",
		},
		"sxf-implement-spec": {
			"/sxf-implement-spec #42",
			rolesOpen + "- implementer: /repo/.sxf/bin/sxf agent-env -- claude --permission-mode auto --model claude-sonnet-5-5 --effort medium\n- merger: /repo/.sxf/bin/sxf agent-env -- claude --permission-mode auto --model claude-haiku-5-5 --effort high\n" + advisor + rolesEnd,
			"Tell each fresh implementer in its task that it is in an unattended delivery run. Give it the spec and ticket references and your terminal ID. Tell it to follow the unattended seam confirmation in `sxf-tdd`. Have it cite the source of each recorded agreement when writing down the seams.",
			"If a required seam lacks a recorded agreement, have the implementer run `hc send LEAD_ID` with the request as one text argument and your terminal ID in place of `LEAD_ID`. " +
				"Have it include the ticket number, its terminal ID, the exact seam question, the required coverage, and its current commit. Tell it to wait for your reply before writing the test. " +
				"Follow the Astra seam advisor instructions below. Use `hc send` to return the decision or blocker only to the requesting implementer. " +
				"Include the ticket number, requester terminal ID, and seam question in your reply. Have the implementer match the reply to its request. Tell it to record a returned decision before writing the first test at that seam.",
			"Create each ticket branch with `gh issue develop <ticket> --base feature`. Put each ticket worktree in /repo-worktrees/<ticket branch>/. During clean-up, delete each ticket branch locally and on GitHub. Leave the issues open. The PR closes them.",
		},
		"sxf-code-review": {"$sxf-code-review abc123", rolesOpen + "- reviewer: /repo/.sxf/bin/sxf agent-env -- codex --no-daemon --approve-for-me -m gpt-6.2-sol -c model_reasoning_effort=medium -c check_for_update_on_startup=false -c sandbox_workspace_write.network_access=true -c 'sandbox_workspace_write.writable_roots=[\"/repo/.git\"]'" + rolesEnd, review},
		"sxf-pr":          {"/sxf-pr", "Write the body of the draft PR of this branch. End the body with one `Closes #<number>` line for each issue that the PR resolves. Push, then mark the PR ready for review."},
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
				if p.Skill == "sxf-implement" || p.Skill == "sxf-implement-spec" {
					prefix, seam, found := strings.Cut(got, "\n\nUse the Astra seam advisor")
					if !found || !strings.HasPrefix(seam, " only for a required test whose seam has no recorded agreement.") {
						t.Fatalf("missing conditional Astra seam advisor instructions in %q", got)
					}
					for _, instruction := range []string{
						"For each uncovered decision, create a separate detached worktree. For a ticket run, use your current commit. For a spec run, use the commit reported by the requesting implementer.",
						"Include the ticket number, the requester terminal ID, and the exact seam question",
						"For a ticket run, use your own terminal ID as the requester. For a spec run, copy these details from the requesting implementer",
						"Include the current implementation commit and the spec reference if there is one",
						"Ask for a public seam, what it should catch and what it would miss, and why it fits the work",
						"Run `printenv HC_TERMINAL_ID` in your own terminal",
						"`hc send LEAD_ID`, then run `hc send LEAD_ID 'done'`",
						"`hc send LEAD_ID 'blocked: <reason>'`",
						"include the ticket number, requester terminal ID, and seam question in every decision or blocker",
						"Match the result to its request using the ticket number, requester terminal ID, and seam question",
						"report the affected ticket number, requester terminal ID, seam question, and the specific unresolved decision or launch failure as the blocked phase verdict for the maintainer",
					} {
						if !strings.Contains(seam, instruction) {
							t.Errorf("Astra seam advisor lacks instruction %q", instruction)
						}
					}
					got = prefix
				}
				if err != nil || got != expected {
					t.Fatalf("got:\n%s\nerror: %v\nwant:\n%s", got, err, expected)
				}
			})
		}
	}
}

func TestAstraSeamAdvisorInCustomPhase(t *testing.T) {
	run := runInfo{Executable: "/repo with 'quote/.sxf/bin/sxf", GitDir: "/repo with 'quote/.git", EnvNames: []string{"GOPRIVATE"}}
	for _, skill := range []string{"sxf-implement", "sxf-implement-spec", "tdd-seam"} {
		t.Run(skill, func(t *testing.T) {
			phases, err := parseConfig("## custom\nskill: " + skill + "\nlead: opus:medium\nseam-advisor: haiku:low\n")
			if err != nil {
				t.Fatal(err)
			}
			prompt, err := buildPrompt(phases[0], run)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(prompt, "- seam-advisor: ") {
				t.Fatalf("missing configured role in %q", prompt)
			}
			const prefix = "- Astra seam advisor: "
			command := ""
			for line := range strings.SplitSeq(prompt, "\n") {
				if found, ok := strings.CutPrefix(line, prefix); ok {
					command = found
					break
				}
			}
			if skill == "tdd-seam" {
				if command != "" || strings.Contains(prompt, "detached worktree") {
					t.Fatalf("unexpected Astra seam advisor in %q", prompt)
				}
				return
			}
			if command == "" {
				t.Fatalf("missing Astra seam advisor command in %q", prompt)
			}
			want := append([]string{run.Executable, "agent-env", "GOPRIVATE", "--"}, (model{"gpt-6.2-astra", "high"}).command(run.GitDir)...)
			assertShellArgs(t, command, want)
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
			want := append([]string{run.Executable, "agent-env", "JAVA_HOME", "GOPRIVATE", "--"}, tc.sub.command(run.GitDir)...)
			if want[5] != tc.program {
				t.Fatalf("role program = %q, want %q", want[5], tc.program)
			}
			assertShellArgs(t, command, want)
			break
		}
		if strings.Count(prompt, "\n"+prefix) != 1 {
			t.Fatalf("expected one role command in %q", prompt)
		}
	}
}

func assertShellArgs(t *testing.T, command string, want []string) {
	t.Helper()
	script := "set -- " + command + "; printf '%s\\0' \"$@\""
	out, err := exec.CommandContext(t.Context(), "sh", "-c", script).Output()
	if err != nil || string(out) != strings.Join(want, "\x00")+"\x00" {
		t.Fatalf("role command = %q, %v, want %q", out, err, want)
	}
}
