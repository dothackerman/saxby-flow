package main

import (
	"bytes"
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func coordinationCLI(t *testing.T, hc *fakeHC) func(string, ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	socket := hc.serveCLI(t, dir)
	return func(caller string, args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), binary, append([]string{"agent"}, args...)...)
		cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "SXF_TEST_HC_SOCKET=" + socket, "GORACE=atexit_sleep_ms=0", "HC_TERMINAL_ID=" + caller}
		output, err := cmd.CombinedOutput()
		return string(output), err
	}
}

func requireCoordinationOutput(t *testing.T, output string, err error, parts ...string) {
	t.Helper()
	if err != nil {
		t.Fatalf("agent command: %v\n%s", err, output)
	}
	for _, part := range parts {
		if !strings.Contains(output, part) {
			t.Errorf("agent output missing %q:\n%s", part, output)
		}
	}
}

func TestAgentReportRejectsConflictingMessageSources(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "sxf")
	buildSxf(t, binary)
	cmd := exec.CommandContext(t.Context(), binary, "agent", "done", "--stdin", "inline")
	cmd.Stdin = strings.NewReader("stream")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "cannot combine") {
		t.Fatalf("report = %q, %v; want conflict error", out, err)
	}
}

func TestAgentHelpListsAvailableCommandsByDepth(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	parentDescriptions := map[string]string{}
	directCommands := map[string]string{
		"start":  "start",
		"send":   "follow-up",
		"wait":   "activity",
		"status": "report",
		"read":   "recent",
		"stop":   "cancel",
		"remove": "confirmed failures",
	}
	reportsToParent := map[string]string{
		"done":    "complet",
		"blocked": "block",
		"message": "progress",
	}
	for _, tc := range []struct {
		caller        string
		reports       map[string]string
		canDelegate   bool
		wantRolesLine string
	}{
		{"lead", map[string]string{"done": "done", "blocked": "block", "message": "--to name"}, true, "Configured roles: reviewer"},
		{"t1", reportsToParent, true, ""},
		{"t2", reportsToParent, false, ""},
	} {
		t.Run(tc.caller, func(t *testing.T) {
			t.Setenv("HC_TERMINAL_ID", tc.caller)
			help := agentHelpText(t, hc, "--help")
			if !strings.HasPrefix(help, "usage: sxf agent <command> [options]\n") {
				t.Errorf("missing usage line in %q", help)
			}
			_, commands, ok := strings.Cut(help, "Available commands:\n")
			if !ok {
				t.Fatalf("missing command list in %q", help)
			}
			commands, _, _ = strings.Cut(commands, "\n\n")
			want := maps.Clone(tc.reports)
			if tc.canDelegate {
				maps.Copy(want, directCommands)
			}
			for line := range strings.SplitSeq(commands, "\n") {
				name, description, _ := strings.Cut(strings.TrimSpace(line), " ")
				target := "phase"
				if tc.caller == "lead" && (name == "wait" || name == "status" || name == "read" || name == "stop" || name == "remove" || name == "message") {
					target = "either depth"
				} else if _, direct := directCommands[name]; direct {
					target = "direct sub-agent"
				} else if tc.caller != "lead" {
					target = "parent"
					if previous, ok := parentDescriptions[name]; ok && previous != description {
						t.Errorf("%s descriptions differ by depth: %q and %q", name, previous, description)
					}
					parentDescriptions[name] = description
				}
				lower := strings.ToLower(description)
				keyword, found := want[name]
				if !found {
					t.Errorf("unexpected or repeated command %q in %q", name, commands)
				} else if !strings.Contains(lower, keyword) || !strings.Contains(lower, target) {
					t.Errorf("command line %q should mention %q and %q", line, keyword, target)
				}
				delete(want, name)
			}
			if len(want) != 0 {
				t.Errorf("missing commands %v", want)
			}
			if !strings.Contains(help, "sxf agent <command> --help") {
				t.Errorf("missing sxf agent <command> --help hint in %q", help)
			}
			if tc.wantRolesLine != "" {
				if !strings.Contains(help, tc.wantRolesLine) {
					t.Errorf("missing %q in %q", tc.wantRolesLine, help)
				}
			} else if strings.Contains(strings.ToLower(help), "role") || strings.Contains(help, "reviewer") {
				t.Errorf("help exposes configured roles: %q", help)
			}
			if !tc.canDelegate {
				for _, forbidden := range []string{"delegat", "sub-agent"} {
					if strings.Contains(strings.ToLower(help), forbidden) {
						t.Errorf("second-level help mentions %q: %q", forbidden, help)
					}
				}
			}
		})
	}
}

func TestAgentHelpAliases(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	for _, caller := range []string{"lead", "t1", "t2"} {
		t.Setenv("HC_TERMINAL_ID", caller)
		help := agentHelpText(t, hc, "--help")
		for _, alias := range [][]string{nil, {"help"}, {"-h"}} {
			if got := agentHelpText(t, hc, alias...); got != help {
				t.Errorf("%s: help form %v = %q, want %q", caller, alias, got, help)
			}
		}
	}
}

func TestAgentContactAndInspectionHelpByDepth(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	for _, tc := range []struct {
		caller, inspect, message, forbidden string
	}{
		{"lead", "either depth", "message --to NAME", "message --lead"},
		{"t1", "direct sub-agents", "message --lead", "message --to NAME"},
		{"t2", "no sub-agents to inspect", "message --lead", "message --to NAME"},
	} {
		t.Run(tc.caller, func(t *testing.T) {
			t.Setenv("HC_TERMINAL_ID", tc.caller)
			for _, command := range []string{"status", "wait", "read"} {
				help := agentHelpText(t, hc, command, "--help")
				if !strings.Contains(help, tc.inspect) {
					t.Errorf("%s help missing %q: %s", command, tc.inspect, help)
				}
			}
			stopScope := tc.inspect
			if tc.caller == "t2" {
				stopScope = "no sub-agents to stop"
			}
			if help := agentHelpText(t, hc, "stop", "--help"); !strings.Contains(help, stopScope) {
				t.Errorf("stop help missing %q: %s", stopScope, help)
			}
			removeScope := tc.inspect
			if tc.caller == "t2" {
				removeScope = "no sub-agents to remove"
			}
			if help := agentHelpText(t, hc, "remove", "--help"); !strings.Contains(help, removeScope) {
				t.Errorf("remove help missing %q: %s", removeScope, help)
			}
			help := agentHelpText(t, hc, "message", "--help")
			if !strings.Contains(help, tc.message) || strings.Contains(help, tc.forbidden) {
				t.Errorf("message help missing %q or includes %q: %s", tc.message, tc.forbidden, help)
			}
		})
	}
}

func TestAgentHelpWithoutConfiguredRoles(t *testing.T) {
	hc, root := delegationFixture(t)
	inv := invocation{Kind: "ticket", Issue: "7"}
	record, err := loadRunRecord(root, inv)
	if err != nil {
		t.Fatal(err)
	}
	record.Phase.Roles = nil
	if err := saveRunRecord(root, inv, record); err != nil {
		t.Fatal(err)
	}
	if help := agentHelpText(t, hc, "--help"); !strings.Contains(help, "Configured roles: none") {
		t.Errorf("missing empty role list in %q", help)
	}
}

func TestAgentStartHelpOutsideAgentTerminal(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	hc := newFakeHC(t)
	help := agentHelpText(t, hc, "start", "--help")
	if !strings.Contains(help, "usage: sxf agent start --model MODEL --effort EFFORT") || strings.Contains(help, "--role") {
		t.Errorf("start help outside an agent terminal = %q", help)
	}
}

func TestAgentStartHelpMatchesDelegationAtEachDepth(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	for _, tc := range []struct {
		caller    string
		showsRole bool
	}{
		{"lead", true},
		{"t1", false},
		{"t2", false},
	} {
		t.Setenv("HC_TERMINAL_ID", tc.caller)
		help := agentHelpText(t, hc, "start", "--help")
		if got := agentHelpText(t, hc, "start", "-h"); got != help {
			t.Errorf("%s: start -h differs from --help: %q", tc.caller, got)
		}
		if tc.caller == "t2" {
			if !strings.Contains(strings.ToLower(help), "delegation is disabled for this agent") || strings.Contains(help, "--model") || strings.Contains(help, "--role") {
				t.Errorf("second-level start help = %q", help)
			}
			break
		}
		for _, want := range []string{"usage: sxf agent start", "--model MODEL --effort EFFORT", "--name NAME", "--cwd DIRECTORY", "--stdin", "inherit the calling agent's Pi harness and provider"} {
			if !strings.Contains(help, want) {
				t.Errorf("%s: start help missing %q: %q", tc.caller, want, help)
			}
		}
		if strings.Contains(help, "--role ROLE") != tc.showsRole || (!tc.showsRole && strings.Contains(strings.ToLower(help), "role")) {
			t.Errorf("%s: start help role selection = %q", tc.caller, help)
		}
	}
	if got := len(hc.runCommands()); got != 2 {
		t.Errorf("launches after start help = %d, want only the 2 fixture launches", got)
	}
}

func agentHelpText(t *testing.T, hc *fakeHC, args ...string) string {
	t.Helper()
	var output bytes.Buffer
	handled, err := runAgentCommand(append([]string{"agent"}, args...), hc.client(), newOutput(&output, &output, time.Now))
	if !handled || err != nil {
		t.Fatalf("agent %v: handled %v, error %v", args, handled, err)
	}
	return output.String()
}

func TestLeadCanReportDone(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitTest(t, root, "init")
	inv := invocation{Kind: "ticket", Issue: "7"}
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: legacyModel("gpt-test", "high")}, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, inv, record); err != nil {
		t.Fatal(err)
	}
	lock, err := lockWorkItem(root, inv)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.close()
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", labels: map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": root, "sxf-kind": "ticket"}})
	t.Setenv("HC_TERMINAL_ID", "lead")
	var output bytes.Buffer
	handled, err := runAgentCommand([]string{"agent", "--help"}, hc.client(), newOutput(&output, &output, time.Now))
	if !handled || err != nil || !strings.Contains(output.String(), "done") {
		t.Fatalf("help = %q, %v", output.String(), err)
	}
	handled, err = runAgentCommand([]string{"agent", "done", "findings"}, hc.client(), discardOutput())
	if !handled || err != nil {
		t.Fatalf("report: handled %v, error %v", handled, err)
	}
	if got := hc.term("lead").labels[labelVerdict]; got != "done" {
		t.Fatalf("verdict = %q", got)
	}
}

func TestAgentLauncherPutsItsDirectoryFirstOnPath(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	harness := filepath.Join(t.TempDir(), "harness")
	put(t, harness, "#!/bin/sh\nprintf '%s' \"$PATH\"\n", 0o755)
	cmd := exec.CommandContext(t.Context(), binary, "agent-env", "--", harness)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != dir+":/usr/bin:/bin" {
		t.Fatalf("PATH = %q, %v", out, err)
	}
}

func TestAgentReportMessageInput(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "sxf")
	buildSxf(t, binary)
	for _, tc := range []struct {
		name        string
		args        []string
		input, want string
	}{
		{"literal flag", []string{"blocked", "--", "--stdin"}, "", "no agent terminal"},
		{"literal task", []string{"start", "--role", "reviewer", "--", "--stdin"}, "", "no agent terminal"},
		{"empty blocked", []string{"blocked", "--stdin"}, "", "non-empty message"},
		{"multiline stream", []string{"done", "--stdin"}, "first\nsecond\n", "no agent terminal"},
		{"below limit", []string{"done", "--stdin"}, strings.Repeat("é", 16383) + "x", "no agent terminal"},
		{"at limit", []string{"done", "--stdin"}, strings.Repeat("é", 16384), "no agent terminal"},
		{"above limit", []string{"done", "--stdin"}, strings.Repeat("é", 16385), "32,768 bytes"},
		{"invalid utf8", []string{"done", "--stdin"}, "\xff", "UTF-8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), binary, append([]string{"agent"}, tc.args...)...)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
			cmd.Stdin = strings.NewReader(tc.input)
			output, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(output), tc.want) {
				t.Fatalf("report = %q, %v; want %q", output, err, tc.want)
			}
		})
	}
	t.Run("read error", func(t *testing.T) {
		dir, err := os.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = dir.Close() }()
		cmd := exec.CommandContext(t.Context(), binary, "agent", "done", "--stdin")
		cmd.Stdin = dir
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), "cannot read message") {
			t.Fatalf("report = %q, %v", output, err)
		}
	})
}

func TestLeadReportRejectsStaleAndUnrelatedCallers(t *testing.T) {
	hc := newFakeHC(t)
	for i, runID := range []string{"0123456789abcdef0123456789abcdef", "1123456789abcdef0123456789abcdef"} {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
			t.Fatal(err)
		}
		gitTest(t, root, "init")
		record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: runID, Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: legacyModel("gpt-test", "high")}, Attempt: "fedcba9876543210fedcba9876543210"}
		if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
			t.Fatal(err)
		}
		address := []string{"first", "second"}[i]
		hc.add(fakeTerm{address: address, labels: map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelRunID: runID, labelAttempt: record.Attempt, "sxf-checkout": root, "sxf-kind": "ticket"}})
	}
	t.Setenv("HC_TERMINAL_ID", "first")
	if _, err := runAgentCommand([]string{"agent", "blocked", "needs work"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if got := hc.term("second").labels[labelVerdict]; got != "" {
		t.Fatalf("other repository verdict = %q", got)
	}
	hc.add(fakeTerm{address: "duplicate", labels: hc.term("first").labels})
	if _, err := runAgentCommand([]string{"agent", "done"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("ambiguous lead was accepted")
	}
	hc.remove("duplicate")
	if err := hc.client().label(t.Context(), "first", map[string]string{labelAttempt: "00000000000000000000000000000000"}); err != nil {
		t.Fatal(err)
	}
	if _, err := runAgentCommand([]string{"agent", "done"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("stale lead was accepted")
	}
	if got := hc.term("first").labels[labelVerdict]; got != "blocked: needs work" {
		t.Fatalf("stale lead changed verdict to %q", got)
	}
}

func TestBuiltAgentReportsThroughRecordedHerdrReplies(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	root := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitTest(t, root, "init")
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: legacyModel("gpt-test", "high")}, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		args    []string
		message string
		stream  bool
	}{
		{"inline", []string{"done", "findings"}, "findings", false},
		{"multiline", []string{"blocked", "--stdin"}, "first line\nsecond 'quoted' line\n", true},
		{"limit", []string{"done", "--stdin"}, strings.Repeat("é", 16384), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			hc, socket := serveAgentCLI(t, dir, record, root)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, append([]string{"agent"}, tc.args...)...)
			cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "SXF_TEST_HC_SOCKET=" + socket, "GORACE=atexit_sleep_ms=0", "HC_TERMINAL_ID=lead"}
			if tc.stream {
				cmd.Stdin = strings.NewReader(tc.message)
			} else {
				reader, writer, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = reader.Close() }()
				defer func() { _ = writer.Close() }()
				cmd.Stdin = reader
			}
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("report: %s, %v", output, err)
			}
			if got := hc.term("lead").labels["sxf-report"]; got != tc.message {
				t.Fatalf("report message was not preserved (%d bytes)", len(got))
			}
		})
	}
}

func TestDelegationRejectsUnknownRoleBeforeLaunch(t *testing.T) {
	hc, _ := delegationFixture(t)
	_, err := runAgentCommand([]string{"agent", "start", "--role", "unknown", "review this"}, hc.client(), discardOutput())
	if err == nil || !strings.Contains(err.Error(), "unknown role") {
		t.Fatalf("start = %v, want unknown role", err)
	}
	if len(hc.runCommands()) != 0 {
		t.Fatal("launched an agent for an unknown role")
	}
}

func TestLeadStartsReviewerWithTask(t *testing.T) {
	hc, root := delegationFixture(t)
	hc.expect(startsIdle("t1"))
	var out bytes.Buffer
	_, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "--name", "review-one", "Inspect the changes"}, hc.client(), newOutput(&out, &out, time.Now))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "review-one") {
		t.Fatalf("missing name: %s", out.String())
	}
	child := hc.term("t1")
	if child.parent != "lead" || child.cwd != root {
		t.Fatalf("child parent/cwd = %q %q", child.parent, child.cwd)
	}
	sent := hc.sent("t1")
	if len(sent) != 1 || !strings.Contains(sent[0], "Inspect the changes") || !strings.Contains(sent[0], "sxf agent done") {
		t.Fatalf("task = %q", sent)
	}
}

func TestNestedDelegationReportsToImmediateParent(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.expect(startsIdle("t1"), startsIdle("t2"))
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "first"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t1")
	if _, err := runAgentCommand([]string{"agent", "start", "--model", "gpt-test", "--effort", "high", "--name", "reviewer-2", "second"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if _, err := runAgentCommand([]string{"agent", "send", "reviewer-2", "check the tests too"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if got := hc.sent("t2"); len(got) != 2 || got[1] != "check the tests too" {
		t.Fatalf("follow-up = %q", got)
	}
	t.Setenv("HC_TERMINAL_ID", "lead")
	if _, err := runAgentCommand([]string{"agent", "send", "reviewer-2", "skip a level"}, hc.client(), discardOutput()); err == nil || !strings.Contains(err.Error(), "parent") {
		t.Fatalf("skipped-level send = %v", err)
	}
	t.Setenv("HC_TERMINAL_ID", "t2")
	if _, err := runAgentCommand([]string{"agent", "message", "done researching; still working"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if hc.term("t2").labels["sxf-task"] != "submitted" || hc.term("lead").labels[labelVerdict] != "" {
		t.Fatal("a progress message changed task or phase verdict")
	}
	if sent := hc.sent("t1"); len(sent) != 2 || !strings.Contains(sent[1], "done researching; still working") {
		t.Fatalf("progress message = %q", sent)
	}
	parent := hc.term("t1")
	parent.address = "revived-parent"
	hc.mu.Lock()
	hc.terms["t1"].state, hc.terms["t1"].reason = "finished", "stopped_by_restart"
	hc.mu.Unlock()
	hc.add(parent)
	if _, err := runAgentCommand([]string{"agent", "done", "coverage: all files"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "revived-parent")
	var status bytes.Buffer
	if _, err := runAgentCommand([]string{"agent", "status"}, hc.client(), newOutput(&status, &status, time.Now)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status.String(), "reviewer-2") || !strings.Contains(status.String(), "coverage: all files") {
		t.Fatalf("status lacks report: %s", status.String())
	}
	hc.behave("t2", "working")
	hc.expect(turnEnds("t2", "done"))
	var activity bytes.Buffer
	if _, err := runAgentCommand([]string{"agent", "wait", "--timeout", "1"}, hc.client(), newOutput(&activity, &activity, time.Now)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(activity.String(), "Timed out") || !strings.Contains(activity.String(), "reviewer-2") || !strings.Contains(activity.String(), "coverage: all files") {
		t.Fatalf("wait lacks report: %s", activity.String())
	}
	if _, err := runAgentCommand([]string{"agent", "read", "reviewer-2"}, hc.client(), discardOutput()); err != nil {
		t.Fatalf("read activity: %v", err)
	}
	t.Setenv("HC_TERMINAL_ID", "lead")
	if _, err := runAgentCommand([]string{"agent", "read", "reviewer-2"}, hc.client(), discardOutput()); err != nil {
		t.Fatalf("lead could not inspect investigator: %v", err)
	}
	sent := hc.sent("revived-parent")
	if len(sent) != 1 || !strings.Contains(sent[0], "coverage: all files") {
		t.Fatalf("parent messages = %q", sent)
	}
	if len(hc.sent("lead")) != 0 || hc.term("lead").labels[labelVerdict] != "" {
		t.Fatal("grandchild changed the lead or its verdict")
	}
	if err := hc.client().label(t.Context(), "revived-parent", map[string]string{labelAttempt: "00000000000000000000000000000000"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "revived-parent")
	for _, args := range [][]string{{"agent", "done", "old report"}, {"agent", "start", "--role", "reviewer", "old task"}} {
		if _, err := runAgentCommand(args, hc.client(), discardOutput()); err == nil {
			t.Fatalf("stale agent accepted %q", args)
		}
	}
	if len(hc.sent("lead")) != 0 || len(hc.runCommands()) != 2 {
		t.Fatal("stale agent acted for the replacement phase")
	}
}

func TestAmbiguousCurrentSubAgentCannotReport(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.expect(startsIdle("t1"))
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "first"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	duplicate := hc.term("t1")
	duplicate.address = "duplicate"
	hc.add(duplicate)
	t.Setenv("HC_TERMINAL_ID", "t1")
	if _, err := runAgentCommand([]string{"agent", "done", "findings"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("ambiguous agent reported to the lead")
	}
	if len(hc.sent("lead")) != 0 {
		t.Fatal("ambiguous report was delivered")
	}
}

func TestReviewerNamesRemainDistinctAfterExit(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.expect(startsIdle("t1"), startsIdle("t2"))
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "first"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	hc.finish("t1")
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "second"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if hc.term("t1").name == hc.term("t2").name {
		t.Fatal("reused a phase name")
	}
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "--name", hc.term("t1").name, "third"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("reused explicit phase name")
	}
}

func TestParallelReviewerReportsRemainAvailable(t *testing.T) {
	hc, _ := delegationFixture(t)
	hc.expect(startsIdle("t1"), startsIdle("t2"))
	for _, task := range []string{"first", "second"} {
		if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", task}, hc.client(), discardOutput()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runAgentCommand([]string{"agent", "send", "reviewer-2", "check the second part"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if first, second := hc.sent("t1"), hc.sent("t2"); len(first) != 1 || len(second) != 2 || second[1] != "check the second part" {
		t.Fatalf("follow-up went to wrong reviewer: first=%q second=%q", first, second)
	}
	checked := false
	hc.onCall(func(call string) {
		if strings.HasPrefix(call, "hc send lead Sub-agent reviewer: done") {
			checked = true
			t.Setenv("HC_TERMINAL_ID", "lead")
			var output bytes.Buffer
			_, err := runAgentCommand([]string{"agent", "status"}, hc.client(), newOutput(&output, &output, time.Now))
			t.Setenv("HC_TERMINAL_ID", "t1")
			if err != nil || !strings.Contains(output.String(), "first finding") {
				t.Errorf("report unavailable at delivery: %s, %v", output.String(), err)
			}
		}
	})
	hc.behave("t1", "working")
	hc.behave("t2", "working")
	var waiting bytes.Buffer
	if _, err := runAgentCommand([]string{"agent", "wait", "--timeout", "1"}, hc.client(), newOutput(&waiting, &waiting, time.Now)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(waiting.String(), "Timed out") || !strings.Contains(waiting.String(), "working") || strings.Contains(waiting.String(), "Report:") {
		t.Fatalf("timeout looks like a report: %s", waiting.String())
	}
	for _, report := range []struct{ address, outcome, text string }{{"t1", "done", "first finding"}, {"t2", "blocked", "second finding"}} {
		t.Setenv("HC_TERMINAL_ID", report.address)
		if _, err := runAgentCommand([]string{"agent", report.outcome, report.text}, hc.client(), discardOutput()); err != nil {
			t.Fatal(err)
		}
	}
	if !checked {
		t.Fatal("did not inspect report at delivery")
	}
	t.Setenv("HC_TERMINAL_ID", "lead")
	var out bytes.Buffer
	if _, err := runAgentCommand([]string{"agent", "status"}, hc.client(), newOutput(&out, &out, time.Now)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"reviewer", "reviewer-2", "first finding", "second finding", "Report: blocked"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("status missing %q: %s", want, out.String())
		}
	}
}
