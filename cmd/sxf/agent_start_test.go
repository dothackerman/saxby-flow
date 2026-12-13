package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func delegationFixture(t *testing.T) (*fakeHC, string) {
	t.Helper()
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: model{"gpt-test", "high"}, Roles: []role{{"reviewer", model{"gpt-test", "high"}}}}, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", cwd: root, labels: map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": root, "sxf-kind": "ticket"}})
	t.Setenv("HC_TERMINAL_ID", "lead")
	return hc, root
}

func TestDelegationRejectsInvalidInputsBeforeLaunch(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"role override", []string{"--role", "reviewer", "--model", "gpt-other", "task"}, "cannot be combined"},
		{"no model", []string{"--effort", "high", "task"}, "both --model and --effort"},
		{"no effort", []string{"--model", "gpt-test", "task"}, "both --model and --effort"},
		{"empty task", []string{"--role", "reviewer"}, "non-empty"},
		{"too long", []string{"--role", "reviewer", strings.Repeat("a", 32769)}, "32,768"},
		{"invalid name", []string{"--role", "reviewer", "--name", "bad name", "task"}, "name"},
		{"unknown option", []string{"--role", "reviewer", "--bad"}, "unknown option"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc, _ := delegationFixture(t)
			_, err := runAgentCommand(append([]string{"agent", "start"}, tc.args...), hc.client(), discardOutput())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if len(hc.runCommands()) != 0 {
				t.Fatal("invalid request launched an agent")
			}
		})
	}
}

func TestDelegationReadinessAndUncertainDelivery(t *testing.T) {
	t.Run("not ready", func(t *testing.T) {
		hc, _ := delegationFixture(t)
		hc.expect(exits("t1"))
		_, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "task"}, hc.client(), discardOutput())
		if err == nil || !strings.Contains(err.Error(), "ready") {
			t.Fatalf("error = %v", err)
		}
		if len(hc.sent("t1")) != 0 {
			t.Fatal("sent to an agent that did not become ready")
		}
	})
	t.Run("uncertain send", func(t *testing.T) {
		hc, _ := delegationFixture(t)
		hc.expect(startsIdle("t1"))
		hc.breaks("hc send", errors.New("lost reply"))
		_, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "task"}, hc.client(), discardOutput())
		if err == nil || !strings.Contains(err.Error(), "uncertain") {
			t.Fatalf("error = %v", err)
		}
		count := 0
		for _, call := range hc.calls() {
			if strings.HasPrefix(call, "hc send ") {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("sent %d times", count)
		}
	})
}

func TestBuiltCLIDelegatesAcrossHarnessesInTicketWorktree(t *testing.T) {
	for _, tc := range []struct {
		name      string
		lead, sub model
		program   string
	}{
		{"codex-to-claude", model{"gpt-lead", "high"}, model{"opus-5.5", "medium"}, "claude"},
		{"claude-to-codex", model{"opus-5.5", "high"}, model{"gpt-review", "medium"}, "codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := realTempDir(t)
			root := filepath.Join(dir, "repository with spaces")
			gitTest(t, dir, "init", "-q", root)
			gitTest(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "base")
			worktrees := filepath.Join(root+"-worktrees", "7")
			runDir, ticketDir := filepath.Join(worktrees, "run"), filepath.Join(worktrees, "ticket with spaces")
			gitTest(t, root, "worktree", "add", "--detach", runDir)
			gitTest(t, root, "worktree", "add", "--detach", ticketDir)
			if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
				t.Fatal(err)
			}
			record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", EnvNames: []string{"ALLOWED"}, WritableFolders: []string{worktrees}, Phase: phase{Name: "review", Skill: "review", Lead: tc.lead, Roles: []role{{"reviewer", tc.sub}}}, Attempt: "fedcba9876543210fedcba9876543210"}
			if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
				t.Fatal(err)
			}
			binary := filepath.Join(dir, "sxf")
			buildSxf(t, binary)
			writeDelegationHC(t, dir, record, root, runDir)
			put(t, filepath.Join(dir, tc.program), "#!/bin/sh\nprintf '%s\\0' \"$ALLOWED\" \"${SECRET-unset}\" \"$@\"\n", 0o755)
			cmd := exec.CommandContext(t.Context(), binary, "agent", "start", "--role", "reviewer", "--cwd", ticketDir, "review changes")
			cmd.Dir = runDir
			cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "HOME=" + dir, "FIXTURES=" + dir, "HC_TERMINAL_ID=t1"}
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("delegate: %s %v", output, err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "run-args"))
			if err != nil {
				t.Fatal(err)
			}
			args := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
			at := slices.Index(args, "--")
			if at < 0 || at+1 >= len(args) {
				t.Fatalf("launch args = %q", args)
			}
			launcher := args[at+1:]
			if launcher[0] != binary {
				t.Fatalf("run executable = %q", launcher[0])
			}
			run := exec.CommandContext(t.Context(), launcher[0], launcher[1:]...)
			run.Dir = ticketDir
			run.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "ALLOWED=value", "SECRET=hidden"}
			output, err = run.CombinedOutput()
			if err != nil {
				t.Fatalf("launcher: %s %v", output, err)
			}
			got := strings.Split(strings.TrimSuffix(string(output), "\x00"), "\x00")
			if len(got) < 3 || got[0] != "value" || got[1] != "unset" {
				t.Fatalf("harness environment = %q", got)
			}
			joined := strings.Join(got[2:], "\x00")
			if tc.program == "codex" {
				ticketGit := strings.TrimSpace(gitTest(t, ticketDir, "rev-parse", "--path-format=absolute", "--git-dir"))
				roots, _ := json.Marshal([]string{filepath.Join(root, ".git"), worktrees, ticketGit})
				if !strings.Contains(joined, "sandbox_workspace_write.writable_roots="+string(roots)) || !strings.Contains(joined, "gpt-review") {
					t.Fatalf("codex args = %q", got)
				}
			} else if !strings.Contains(joined, "claude-opus-5-5") || !strings.Contains(joined, "medium") {
				t.Fatalf("claude args = %q", got)
			}
			sent, err := os.ReadFile(filepath.Join(dir, "send-args"))
			if err != nil || !strings.Contains(string(sent), "review changes") {
				t.Fatalf("task = %q, %v", sent, err)
			}
		})
	}
}

func TestTwoReviewersReportTheirOwnFindings(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.expect(startsIdle("t1"), startsIdle("t2"))
	for _, task := range []string{"review correctness", "review tests"} {
		if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", task}, hc.client(), discardOutput()); err != nil {
			t.Fatal(err)
		}
	}
	if hc.term("t1").name == hc.term("t2").name {
		t.Fatal("reviewers have the same name")
	}
	for i, finding := range []string{"coverage: app.go", "coverage: app_test.go"} {
		t.Setenv("HC_TERMINAL_ID", []string{"t1", "t2"}[i])
		if _, err := runAgentCommand([]string{"agent", "done", finding}, hc.client(), discardOutput()); err != nil {
			t.Fatal(err)
		}
	}
	reports := hc.sent("lead")
	if len(reports) != 2 {
		t.Fatalf("reports = %q", reports)
	}
	for i, name := range []string{hc.term("t1").name, hc.term("t2").name} {
		if !strings.Contains(reports[i], name) || !strings.Contains(reports[i], []string{"coverage: app.go", "coverage: app_test.go"}[i]) {
			t.Fatalf("reports = %q", reports)
		}
	}
	if hc.term("lead").labels[labelVerdict] != "" {
		t.Fatal("a reviewer set the phase verdict")
	}
}

func TestFirstLevelCanDelegateWithAnExplicitModel(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.expect(startsIdle("t1"), startsIdle("t2"))
	if _, err := runAgentCommand([]string{"agent", "start", "--model", "gpt-test", "--effort", "high", "implement"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t1")
	if _, err := runAgentCommand([]string{"agent", "start", "--model", "opus-5.5", "--effort", "medium", "investigate"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if child := hc.term("t2"); child.parent != "t1" || !strings.Contains(strings.Join(child.argv, " "), "claude-opus-5-5") {
		t.Fatalf("child = %+v", child)
	}
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "--effort", "high", "override"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("first-level agent overrode a role")
	}
}
