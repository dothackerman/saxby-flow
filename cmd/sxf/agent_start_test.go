package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func delegationFixture(t *testing.T) (*fakeHC, string) {
	t.Helper()
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: legacyModel("gpt-test", "high"), Roles: []role{{"reviewer", legacyModel("gpt-test", "high")}}}, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", cwd: root, labels: map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": root, "sxf-kind": "ticket"}})
	t.Setenv("HC_TERMINAL_ID", "lead")
	return hc, root
}

func TestBuiltCLIPiLeadDelegatesWithItsProvider(t *testing.T) {
	hc, _ := delegationFixture(t)
	lead := hc.term("lead")
	lead.argv = []string{"/repo/sxf", "agent-env", "--", "pi", "--provider", "github-copilot", "--model", "lead-model", "--thinking", "xhigh", "/skill:review"}
	hc.remove("lead")
	hc.add(lead)
	hc.expect(startsIdle("t1"), startsIdle("t2"), startsIdle("t3"), startsIdle("t4"))
	cli := coordinationCLI(t, hc)
	for _, tc := range []struct{ address, model, effort string }{
		{"t1", "mai-code-2-flash", "medium"},
		{"t2", "gpt-6.2", "high"},
		{"t3", "qwen3:32b", "max"},
	} {
		out, err := cli("lead", "start", "--model", tc.model, "--effort", tc.effort, "review changes")
		requireCoordinationOutput(t, out, err, "Assignment submitted")
		requirePiDelegation(t, hc.term(tc.address), "github-copilot", tc.model, tc.effort)
	}
	out, err := cli("lead", "start", "--role", "reviewer", "review with Codex")
	requireCoordinationOutput(t, out, err, "Assignment submitted")
	requireDelegationCommand(t, hc.term("t4"), "codex", map[string]string{
		"-m": "gpt-test", "-c": "model_reasoning_effort=high",
	})

	parent := hc.term("t1")
	parent.argv = nil
	delete(parent.labels, labelTranscript)
	hc.remove("t1")
	hc.add(parent)
	t.Setenv("HC_TERMINAL_ID", "t1")
	if err := checkRejectedStart(hc, "cannot identify the parent harness", "--model", "mai-code-2-flash", "--effort", "medium", "investigate"); err != nil {
		t.Error(err)
	}
}

func requirePiDelegation(t *testing.T, child fakeTerm, provider, name, effort string) {
	t.Helper()
	requireDelegationCommand(t, child, "pi", map[string]string{
		"--provider": provider, "--model": name, "--thinking": effort,
	})
}

func requireDelegationCommand(t *testing.T, child fakeTerm, harness string, options map[string]string) {
	t.Helper()
	separator := slices.Index(child.argv, "--")
	command := child.argv[separator+1:]
	if separator < 0 || len(command) == 0 || command[0] != harness {
		t.Fatalf("launch = %q, want %s after --", child.argv, harness)
	}
	for flag, want := range options {
		found := false
		for i := 1; i+1 < len(command); i++ {
			if command[i] == flag && command[i+1] == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("launch = %q, want %s %q", command, flag, want)
		}
	}
}

func TestPiDelegationRequiresValidModelAndEffort(t *testing.T) {
	hc, _ := delegationFixture(t)
	lead := hc.term("lead")
	lead.argv = []string{"/repo/sxf", "agent-env", "--", "pi", "--provider=ollama"}
	hc.remove("lead")
	hc.add(lead)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--effort", "high"}, "both --model and --effort"},
		{[]string{"--model", "qwen3:32b"}, "both --model and --effort"},
		{[]string{"--model", "qwen3::32b", "--effort", "high"}, "valid Pi model ID"},
		{[]string{"--model", "qwen3", "--effort", "32b:high"}, "valid Pi model ID"},
	} {
		if err := checkRejectedStart(hc, tc.want, append(tc.args, "review changes")...); err != nil {
			t.Errorf("%q: %v", tc.args, err)
		}
	}
}

func TestDelegationRejectsMissingOrAmbiguousPiLaunch(t *testing.T) {
	for _, tc := range []struct {
		name, transcript, want string
		command                []string
		configuredPi           bool
	}{
		{name: "Pi label without launch", transcript: "pi:session", want: "recorded Pi launch"},
		{name: "Pi lead without launch", configuredPi: true, want: "recorded Pi launch"},
		{name: "direct Pi executable without wrapper", command: []string{"/usr/bin/pi", "--provider", "ollama"}, want: "recorded Pi launch"},
		{name: "Pi label with another harness", transcript: "pi:session", command: []string{"claude"}, want: "recorded Pi launch"},
		{name: "Pi launch with another transcript", transcript: leadTranscript, command: []string{"pi", "--provider", "ollama"}, want: "recorded Pi launch"},
		{name: "missing provider", command: []string{"pi", "--model", "lead", "task mentions --provider ollama"}, want: "exactly one valid --provider"},
		{name: "duplicate provider", command: []string{"pi", "--provider=ollama", "--provider=github-copilot"}, want: "exactly one valid --provider"},
		{name: "empty provider", command: []string{"pi", "--provider="}, want: "exactly one valid --provider"},
		{name: "flag instead of provider", command: []string{"pi", "--provider", "--approve"}, want: "exactly one valid --provider"},
		{name: "provider flag in place of a model ID", command: []string{"pi", "--provider", "ollama", "--model", "--provider", "github-copilot"}, want: "exactly one valid --provider"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc, root := delegationFixture(t)
			lead := hc.term("lead")
			lead.labels[labelTranscript] = tc.transcript
			lead.argv = tc.command
			if len(tc.command) > 0 && !filepath.IsAbs(tc.command[0]) {
				lead.argv = append([]string{"/repo/sxf", "agent-env", "--"}, tc.command...)
			}
			hc.remove("lead")
			hc.add(lead)
			if tc.configuredPi {
				inv := invocation{Kind: "ticket", Issue: "7"}
				record, err := loadRunRecord(root, inv)
				if err != nil {
					t.Fatal(err)
				}
				record.Phase.Lead = model{Harness: "pi", Provider: "ollama", Name: "lead", Effort: "high"}
				if err := saveRunRecord(root, inv, record); err != nil {
					t.Fatal(err)
				}
			}
			if err := checkRejectedStart(hc, tc.want, "--model", "gpt-test", "--effort", "high", "review changes"); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestDelegationRejectsInvalidInputsBeforeLaunch(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"role override", []string{"--role", "reviewer", "--model", "gpt-other", "task"}, "cannot be combined"},
		{"role with equals", []string{"--role=reviewer", "task"}, "unknown option --role=reviewer"},
		{"missing model value", []string{"--model", "--stdin", "--effort", "high", "task"}, "--model requires a value"},
		{"no model", []string{"--effort", "high", "task"}, "both --model and --effort"},
		{"no effort", []string{"--model", "gpt-test", "task"}, "both --model and --effort"},
		{"empty task", []string{"--role", "reviewer"}, "non-empty"},
		{"too long", []string{"--role", "reviewer", strings.Repeat("a", 32769)}, "32,768"},
		{"invalid name", []string{"--role", "reviewer", "--name", "bad name", "task"}, "name"},
		{"unknown option", []string{"--role", "reviewer", "--bad"}, "unknown option"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc, _ := delegationFixture(t)
			if err := checkRejectedStart(hc, tc.want, tc.args...); err != nil {
				t.Error(err)
			}
		})
	}
}

func checkRejectedStart(hc *fakeHC, want string, args ...string) error {
	before := len(hc.calls())
	_, err := runAgentCommand(append([]string{"agent", "start"}, args...), hc.client(), discardOutput())
	if err == nil || !strings.Contains(err.Error(), want) {
		return fmt.Errorf("start error = %v, want %q", err, want)
	}
	for _, call := range hc.calls()[before:] {
		if strings.HasPrefix(call, "hc run ") || strings.HasPrefix(call, "hc send ") {
			return fmt.Errorf("rejected start called %q", call)
		}
	}
	return nil
}

func checkTaskStatus(t *testing.T, hc *fakeHC, want string) {
	t.Helper()
	t.Setenv("HC_TERMINAL_ID", "lead")
	var status bytes.Buffer
	if _, err := runAgentCommand([]string{"agent", "status"}, hc.client(), newOutput(&status, &status, time.Now)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status.String(), want) {
		t.Fatalf("agent status = %q, want %q", status.String(), want)
	}
}

func TestDelegationReadinessAndUncertainDelivery(t *testing.T) {
	t.Run("not ready", func(t *testing.T) {
		hc, _ := delegationFixture(t)
		hc.expect(exits("t1"))
		_, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "task"}, hc.client(), discardOutput())
		if err == nil || !strings.Contains(err.Error(), "before a report") {
			t.Fatalf("error = %v, want before a report", err)
		}
		if len(hc.sent("t1")) != 0 {
			t.Fatal("sent to an agent that did not become ready")
		}
		checkTaskStatus(t, hc, "assignment was not submitted")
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
		checkTaskStatus(t, hc, "task sending")
	})
}

type delegationResult struct {
	args                                 []string
	gitDir, cache, ticketGit, transcript string
}

func delegateInTicketWorktree(t *testing.T, lead, sub, program string) delegationResult {
	t.Helper()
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
	cache := filepath.Join(dir, "tool-cache")
	phases, err := parseConfig("## review\nskill: review\nlead: " + lead + "\nreviewer: " + sub + "\n")
	if err != nil {
		t.Fatal(err)
	}
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", EnvNames: []string{"ALLOWED"}, WritableFolders: []string{worktrees, cache}, Phase: phases[0], Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	hc, socket := serveAgentCLI(t, dir, record, runDir)
	hc.add(fakeTerm{address: "other", name: "reviewer"})
	hc.expect(startsIdle("t1"))
	put(t, filepath.Join(dir, program), "#!/bin/sh\nprintf '%s\\0' \"$ALLOWED\" \"${SECRET-unset}\" \"$@\"\n", 0o755)
	callArgs := []string{"agent", "start", "--role", "reviewer", "--cwd", ticketDir}
	task := "review changes"
	if program == "codex" {
		callArgs = append(callArgs, "--stdin")
		task += "\nwith coverage"
	} else {
		callArgs = append(callArgs, task)
	}
	cmd := exec.CommandContext(t.Context(), binary, callArgs...)
	if program == "codex" {
		cmd.Stdin = strings.NewReader(task)
	}
	cmd.Dir = runDir
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "HOME=" + dir, "SXF_TEST_HC_SOCKET=" + socket, "GORACE=atexit_sleep_ms=0", "HC_TERMINAL_ID=lead"}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("delegate: %s %v", output, err)
	}
	commands := hc.runCommands()
	if len(commands) != 1 || len(commands[0]) == 0 {
		t.Fatalf("launches = %q", commands)
	}
	launcher := commands[0]
	if launcher[0] != binary {
		t.Fatalf("run executable = %q", launcher[0])
	}
	separator := slices.Index(launcher, "--")
	if separator < 0 || separator+1 >= len(launcher) || launcher[separator+1] != program {
		t.Fatalf("expected %s through the launcher, got %q", program, launcher)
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
	if sent := hc.sent("t1"); len(sent) != 1 || !strings.HasPrefix(sent[0], task+"\n\n") {
		t.Fatalf("task = %q", sent)
	}
	return delegationResult{
		args: got[2:], gitDir: filepath.Join(root, ".git"), cache: cache,
		ticketGit:  strings.TrimSpace(gitTest(t, ticketDir, "rev-parse", "--path-format=absolute", "--git-dir")),
		transcript: hc.term("t1").labels["transcript"],
	}
}

func TestBuiltCLIDelegatesAcrossHarnessesInTicketWorktree(t *testing.T) {
	t.Run("codex-to-claude", func(t *testing.T) {
		result := delegateInTicketWorktree(t, "gpt-lead:high", "opus-5.5:medium", "claude")
		joined := strings.Join(result.args, "\x00")

		if strings.Contains(joined, result.cache) || strings.Contains(joined, "writable_roots") || !strings.Contains(joined, "claude-opus-5-5") || !strings.Contains(joined, "medium") || !strings.Contains(joined, "--disallowedTools\x00Agent,Task,Workflow") {
			t.Fatalf("claude args = %q", result.args)
		}
	})
	t.Run("claude-to-codex", func(t *testing.T) {
		result := delegateInTicketWorktree(t, "opus-5.5:high", "gpt-review:medium", "codex")
		joined := strings.Join(result.args, "\x00")

		if !strings.Contains(joined, "features.multi_agent=false") || !strings.Contains(joined, "features.multi_agent_v2=false") || !strings.Contains(joined, "agents.enabled=false") {
			t.Fatalf("native Codex delegation remains enabled: %q", result.args)
		}

		roots, _ := json.Marshal([]string{result.gitDir, result.cache, result.ticketGit})
		if !strings.Contains(joined, "sandbox_workspace_write.writable_roots="+string(roots)) || !strings.Contains(joined, "gpt-review") {
			t.Fatalf("codex args = %q", result.args)
		}
	})
	t.Run("codex-to-pi", func(t *testing.T) {
		result := delegateInTicketWorktree(t, "gpt-lead:high", "pi:github-copilot:gemini-4-neon:medium", "pi")

		id, labelled := strings.CutPrefix(result.transcript, "pi:")
		want := []string{"--provider", "github-copilot", "--model", "gemini-4-neon", "--thinking", "medium", "--approve", "--session-id", id, "-n", "reviewer-2"}
		if !labelled || id == "" || !slices.Equal(result.args, want) {
			t.Fatalf("Pi args = %q, transcript = %q", result.args, result.transcript)
		}
	})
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
	cwd := t.TempDir()
	if _, err := runAgentCommand([]string{"agent", "start", "--model", "opus-5.5", "--effort", "medium", "--name", "investigator", "--cwd", cwd, "--", "--role=reviewer"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if child := hc.term("t2"); child.parent != "t1" || child.name != "investigator" || child.cwd != cwd || !strings.Contains(strings.Join(child.argv, " "), "claude-opus-5-5") {
		t.Fatalf("child = %+v", child)
	}
	if sent := hc.sent("t2"); len(sent) != 1 || !strings.HasPrefix(sent[0], "--role=reviewer\n\n") {
		t.Errorf("literal task = %q, want --role=reviewer before the instructions", sent)
	}
}

func TestSubAgentsReceiveIdenticalReportingInstructions(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	var instructions string
	for _, delivery := range []struct{ address, task string }{{address: "t1", task: "implement"}, {address: "t2", task: "investigate"}} {
		sent := hc.sent(delivery.address)
		if len(sent) != 1 {
			t.Fatalf("tasks delivered to %s = %q", delivery.address, sent)
		}
		guidance, ok := strings.CutPrefix(sent[0], delivery.task+"\n\n")
		if !ok {
			t.Fatalf("task changed for %s: %q", delivery.address, sent[0])
		}
		if instructions != "" && guidance != instructions {
			t.Errorf("instructions differ by depth: %q and %q", instructions, guidance)
		}
		instructions = guidance
		for _, command := range []string{"sxf agent done", "sxf agent blocked", "sxf agent --help"} {
			if !strings.Contains(guidance, command) {
				t.Errorf("missing %q in %q", command, guidance)
			}
		}
		if strings.Contains(guidance, "sxf agent start") || strings.Contains(strings.ToLower(guidance), "delegat") {
			t.Errorf("instructions suggest delegation: %q", guidance)
		}
	}
}

func TestFirstLevelRequiresExplicitModelAndEffort(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.expect(startsIdle("t1"))
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "implement"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t1")
	const roleError = "only the lead can use --role. Supply both --model and --effort"
	const selectionError = "supply both --model and --effort"
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"configured role", []string{"--role", "reviewer", "task"}, roleError},
		{"role with equals", []string{"--role=reviewer", "task"}, roleError},
		{"unknown role", []string{"--role", "unknown", "task"}, roleError},
		{"role with explicit selection", []string{"--role", "reviewer", "--model", "gpt-test", "--effort", "high", "task"}, roleError},
		{"role without a value", []string{"--role"}, roleError},
		{"role after missing model", []string{"--model", "--role", "--effort", "high", "task"}, roleError},
		{"role after missing effort", []string{"--model", "gpt-test", "--effort", "--role=reviewer", "task"}, roleError},
		{"no selection", []string{"task"}, selectionError},
		{"no effort", []string{"--model", "gpt-test", "task"}, selectionError},
		{"no model", []string{"--effort", "high", "task"}, selectionError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkRejectedStart(hc, tc.want, tc.args...); err != nil {
				t.Error(err)
			}
		})
	}
}

func nestedDelegationFixture(t *testing.T) (*fakeHC, string) {
	t.Helper()
	hc, root := delegationFixture(t)
	hc.expect(startsIdle("t1"), startsIdle("t2"))
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "implement"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t1")
	if _, err := runAgentCommand([]string{"agent", "start", "--model", "gpt-test", "--effort", "high", "investigate"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	return hc, root
}

func TestSecondLevelCannotDelegate(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	t.Setenv("HC_TERMINAL_ID", "t2")
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"explicit selection", []string{"--model", "gpt-test", "--effort", "high", "task"}},
		{"configured role", []string{"--role", "reviewer", "task"}},
		{"no arguments", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkRejectedStart(hc, "delegation is disabled for this agent", tc.args...); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestTaskTrackingFollowsDeliveryAndReport(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.expect(startsIdle("t1"))
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "review"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	checkTaskStatus(t, hc, "task submitted")
	t.Setenv("HC_TERMINAL_ID", "t1")
	if _, err := runAgentCommand([]string{"agent", "done", "coverage: all files"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	checkTaskStatus(t, hc, "task reported")
}

func TestDelegationRejectsPhaseRestartDuringPreparation(t *testing.T) {
	hc, root := delegationFixture(t)
	hc.onCall(func(call string) {
		if !strings.HasPrefix(call, "hc ls --all") {
			return
		}
		record, err := loadRunRecord(root, invocation{Kind: "ticket", Issue: "7"})
		if err != nil {
			t.Fatal(err)
		}
		record.Attempt = "00000000000000000000000000000000"
		if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
			t.Fatal(err)
		}
	})
	_, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "review"}, hc.client(), discardOutput())
	if err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("error = %v", err)
	}
	if len(hc.runCommands()) != 0 {
		t.Fatal("started after the phase restarted")
	}
}

func TestRejectedDeliveryIsRecordedAsFailed(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.expect(startsIdle("t1"))
	hc.breaks("hc send", hc.exitErr(9))
	_, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "review"}, hc.client(), discardOutput())
	if err == nil || !strings.Contains(err.Error(), "rejected before submission") {
		t.Fatalf("error = %v, want rejected before submission", err)
	}
	checkTaskStatus(t, hc, "task failed")
}

func TestReportFindsTheCurrentImmediateParent(t *testing.T) {
	hc, root := delegationFixture(t)
	parentLabels := maps.Clone(hc.term("lead").labels)
	delete(parentLabels, labelLead)
	parentLabels["sxf-agent-id"] = "11111111111111111111111111111111"
	parentLabels["sxf-parent-id"] = "lead"
	parentLabels["sxf-name"] = "implementer"
	parentLabels[labelTask] = taskSubmitted
	hc.add(fakeTerm{address: "old-parent", name: "implementer", cwd: root, parent: "lead", state: "finished", reason: "stopped_by_restart", labels: parentLabels})
	hc.add(fakeTerm{address: "new-parent", name: "implementer-2", cwd: root, parent: "lead", status: "idle", labels: parentLabels})
	childLabels := maps.Clone(parentLabels)
	childLabels["sxf-agent-id"] = "22222222222222222222222222222222"
	childLabels["sxf-parent-id"] = parentLabels["sxf-agent-id"]
	childLabels["sxf-name"] = "investigator"
	hc.add(fakeTerm{address: "child", name: "investigator", cwd: root, parent: "old-parent", labels: childLabels})
	t.Setenv("HC_TERMINAL_ID", "child")
	if _, err := runAgentCommand([]string{"agent", "done", "finding"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if messages := hc.sent("new-parent"); len(messages) != 1 || !strings.Contains(messages[0], "finding") {
		t.Fatalf("current parent messages = %q", messages)
	}
	if len(hc.sent("lead")) != 0 {
		t.Fatal("report skipped the immediate parent")
	}
}

func TestPhaseWithoutRolesAcceptsAnExplicitModel(t *testing.T) {
	hc, root := delegationFixture(t)
	record, err := loadRunRecord(root, invocation{Kind: "ticket", Issue: "7"})
	if err != nil {
		t.Fatal(err)
	}
	record.Phase.Roles = nil
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	if _, err := runAgentCommand([]string{"agent", "start", "task"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("accepted task with no model or effort")
	}
	hc.expect(startsIdle("t1"))
	if _, err := runAgentCommand([]string{"agent", "start", "--model", "gpt-test", "--effort", "high", "task"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
}

func TestBlockedReportGoesOnlyToImmediateParent(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.expect(startsIdle("t1"), startsIdle("t2"))
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "one"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t1")
	if _, err := runAgentCommand([]string{"agent", "start", "--model", "gpt-test", "--effort", "high", "two"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t2")
	if _, err := runAgentCommand([]string{"agent", "blocked"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("accepted an empty blocker")
	}
	if _, err := runAgentCommand([]string{"agent", "blocked", "need a decision"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	messages := hc.sent("t1")
	if len(messages) != 2 || !strings.Contains(messages[1], "blocked") || !strings.Contains(messages[1], "need a decision") {
		t.Fatalf("messages = %q", messages)
	}
	if len(hc.sent("lead")) != 0 || hc.term("lead").labels[labelVerdict] != "" {
		t.Fatal("grandchild changed lead verdict")
	}
}

func TestTwoRolesCanShareAModel(t *testing.T) {
	hc, root := delegationFixture(t)
	record, err := loadRunRecord(root, invocation{Kind: "ticket", Issue: "7"})
	if err != nil {
		t.Fatal(err)
	}
	record.Phase.Roles = append(record.Phase.Roles, role{"auditor", legacyModel("gpt-test", "high")})
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	hc.expect(startsIdle("t1"), startsIdle("t2"))
	for _, roleName := range []string{"reviewer", "auditor"} {
		if _, err := runAgentCommand([]string{"agent", "start", "--role", roleName, "inspect"}, hc.client(), discardOutput()); err != nil {
			t.Fatal(err)
		}
	}
	if hc.term("t1").name != "reviewer" || hc.term("t2").name != "auditor" {
		t.Fatalf("names = %q, %q", hc.term("t1").name, hc.term("t2").name)
	}
}

func TestReportDoesNotFallBackWhenParentIsMissing(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.expect(startsIdle("t1"), startsIdle("t2"))
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "one"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t1")
	if _, err := runAgentCommand([]string{"agent", "start", "--model", "gpt-test", "--effort", "high", "two"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	hc.remove("t1")
	t.Setenv("HC_TERMINAL_ID", "t2")
	if _, err := runAgentCommand([]string{"agent", "done", "finding"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("accepted report with a missing parent")
	}
	if len(hc.sent("lead")) != 0 {
		t.Fatal("report was rerouted to the lead")
	}
}

func TestDelegationUsesParentsCurrentDirectory(t *testing.T) {
	hc, root := delegationFixture(t)
	current := filepath.Join(root, "nested worktree")
	if err := os.Mkdir(current, 0o755); err != nil {
		t.Fatal(err)
	}
	hc.setForegroundDir("lead", current)
	hc.expect(startsIdle("t1"))
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "inspect"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if got := hc.term("t1").cwd; got != current {
		t.Fatalf("cwd = %q, want %q", got, current)
	}
}

func TestReportFindsARevivedLeadAfterOldLabelsAreCleared(t *testing.T) {
	hc, root := delegationFixture(t)
	oldLabels := maps.Clone(hc.term("lead").labels)
	delete(oldLabels, labelLead)
	delete(oldLabels, labelPhase)
	oldLabels["sxf-agent-id"] = "lead"
	hc.add(fakeTerm{address: "old-lead", cwd: root, state: "finished", reason: "stopped_by_restart", labels: oldLabels})
	childLabels := maps.Clone(hc.term("lead").labels)
	delete(childLabels, labelLead)
	childLabels["sxf-agent-id"] = "11111111111111111111111111111111"
	childLabels["sxf-parent-id"] = "lead"
	childLabels["sxf-name"] = "reviewer"
	hc.add(fakeTerm{address: "child", cwd: root, parent: "old-lead", labels: childLabels})
	t.Setenv("HC_TERMINAL_ID", "child")
	if _, err := runAgentCommand([]string{"agent", "done", "finding"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if messages := hc.sent("lead"); len(messages) != 1 || !strings.Contains(messages[0], "finding") {
		t.Fatalf("lead messages = %q", messages)
	}
}

func TestAgentNameIsLocalToPhaseAttempt(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.add(fakeTerm{address: "other", name: "reviewer", labels: map[string]string{labelRunID: "another"}})
	hc.expect(startsIdle("t1"))
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "--name", "reviewer", "review"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t1")
	if _, err := runAgentCommand([]string{"agent", "done"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if got := hc.sent("lead"); len(got) != 1 || !strings.Contains(got[0], "reviewer: done") {
		t.Fatalf("expected report under requested name, got %q", got)
	}
}
