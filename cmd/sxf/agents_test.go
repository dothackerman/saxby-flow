package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/dothackerman/saxby-flow/assets"
)

func TestDefaultPrompts(t *testing.T) {
	const common = "You are the lead agent of the '%s' phase of an unattended delivery run for issue #42. Nobody will answer questions.\nThe current branch 'feature' is the run branch, the integration branch for this work. The base ref is abc123.\nStart every sub-agent the skill calls for as a herdr terminal. Do not use the built-in sub-agent tool of Claude Code or Codex. The command `hc --skill` prints the manual.\nA sub-agent is finished when it reports done or goes idle. Never use `hc kill` and `hc rm` on an agent.\nCommit all your work. Your last command is `hc label \"$HC_TERMINAL_ID\" verdict=done` when the phase is complete, or `hc label \"$HC_TERMINAL_ID\" \"verdict=blocked: <reason>\"` if you cannot complete it. Then say the same in your final message."
	const rolesOpen = "Start every sub-agent the skill calls for with exactly this command for its role:\n"
	const rolesEnd = "\nStart each one without a task, wait until it is ready, then send it its task, so hc tracks the task."
	const review = "Fix what the review finds, run the tests, commit, and push. Post the judgement calls that you declined as one PR comment.\n\n" +
		"Tell each reviewer to end its report, outside the word limit, with a list of every file changed since the base ref marked as reviewed or skipped with a reason; reviewed files may be grouped by folder, and each skipped file is named on its own. " +
		"Compare each list with the files changed since the base ref, personally review on both axes any file a reviewer omits or skips for a reason other than being generated, vendored, binary, or a lock file, handle any findings as usual, and keep the lists to your final message."
	want := map[string][]string{
		"sxf-implement":      {"/sxf-implement #42", "Open a draft PR marked as closing ticket #42. Leave the issue open. The PR closes it."},
		"sxf-implement-spec": {"/sxf-implement-spec #42", rolesOpen + "- implementer: claude --permission-mode auto --model claude-sonnet-5-5 --effort medium\n- merger: claude --permission-mode auto --model claude-haiku-5-5 --effort high" + rolesEnd, "Create each ticket branch with `gh issue develop <ticket> --base feature`. Put each ticket worktree in /repo-worktrees/<ticket branch>/. During clean-up, delete each ticket branch locally and on GitHub. Leave the issues open. The PR closes them."},
		"sxf-code-review":    {"$sxf-code-review abc123", rolesOpen + "- reviewer: codex --no-daemon --approve-for-me -m gpt-6.2-sol -c model_reasoning_effort=medium -c check_for_update_on_startup=false -c sandbox_workspace_write.network_access=true -c 'sandbox_workspace_write.writable_roots=[\"/repo/.git\"]'" + rolesEnd, review},
		"sxf-pr":             {"/sxf-pr", "Write the body of the draft PR of this branch. End the body with one `Closes #<number>` line for each issue that the PR resolves. Push, then mark the PR ready for review."},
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
				got, err := buildPrompt(p, runInfo{Issue: "42", Branch: "feature", BaseRef: "abc123", Worktrees: "/repo-worktrees", GitDir: "/repo/.git"})
				parts := want[p.Skill]
				expected := strings.Join(append([]string{parts[0], fmt.Sprintf(common, p.Name)}, parts[1:]...), "\n\n")
				if err != nil || got != expected {
					t.Fatalf("got:\n%s\nerror: %v\nwant:\n%s", got, err, expected)
				}
			})
		}
	}
}

func TestRoleCommandPreservesArguments(t *testing.T) {
	args := model{"o3", "high"}.command("/space and 'quote/.git")
	script := "set -- " + shellCommand(args) + "; printf '%s\\0' \"$@\""
	out, err := exec.Command("sh", "-c", script).Output()
	if err != nil || string(out) != strings.Join(args, "\x00")+"\x00" {
		t.Fatalf("shell changed arguments: %q %v", out, err)
	}
}
