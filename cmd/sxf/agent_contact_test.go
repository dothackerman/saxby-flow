package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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

func TestBuiltLeadInspectsInvestigatorUnderExitedParent(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	hc.expect(startsIdle("t3"))
	output, err := cli("lead", "start", "--role", "reviewer", "--name", "a-reviewer", "review independently")
	requireCoordinationOutput(t, output, err)
	hc.behave("t3", "working")
	output, err = cli("t1", "done", "implementation finished")
	requireCoordinationOutput(t, output, err)
	hc.finish("t1")
	hc.behave("t2", "working")
	output, err = cli("lead", "status")
	requireCoordinationOutput(t, output, err, "reviewer: exited", "(parent lead agent)", "implementation finished", "agent: working (task submitted) (parent reviewer)")
	output, err = cli("lead", "read", "agent")
	requireCoordinationOutput(t, output, err, "agent (parent reviewer)")
	hc.onCall(func(call string) {
		if strings.HasPrefix(call, "hc wait t2 ") {
			hc.behave("t2", "reports")
		}
	})
	output, err = cli("lead", "wait", "--timeout", "1")
	requireCoordinationOutput(t, output, err, "Sub-agent activity", "agent: idle (task submitted) (parent reviewer)")
}

func TestBuiltInvestigatorAnswersLeadUnderExitedParent(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	output, err := cli("t2", "done", "initial findings")
	requireCoordinationOutput(t, output, err)
	output, err = cli("t1", "send", "agent", "look at another file")
	requireCoordinationOutput(t, output, err)
	output, err = cli("t2", "message", "still checking")
	requireCoordinationOutput(t, output, err)
	parentMessages := strings.Join(hc.sent("t1"), "\n")
	if !strings.Contains(parentMessages, "Sub-agent agent update:\nstill checking") {
		t.Fatalf("missing progress update to parent: %q", parentMessages)
	}
	output, err = cli("t1", "done", "implementation finished")
	requireCoordinationOutput(t, output, err)
	hc.finish("t1")
	before, err := cli("lead", "status")
	requireCoordinationOutput(t, before, err, "agent: idle (task submitted)", "Previous report: done\ninitial findings")
	output, err = cli("lead", "message", "--to", "agent", "Can I merge?")
	requireCoordinationOutput(t, output, err)
	questions := hc.sent("t2")
	if len(questions) != 3 || !strings.Contains(questions[2], "Lead agent question:\nCan I merge?") || !strings.Contains(questions[2], "sxf agent message --lead 'your reply'") {
		t.Fatalf("investigator did not receive the question and reply command: %q", questions)
	}
	output, err = cli("t2", "message", "--lead", "the worktree is clean")
	requireCoordinationOutput(t, output, err)
	if messages := hc.sent("lead"); len(messages) != 2 || !strings.Contains(messages[1], "Sub-agent agent reply to the lead:\nthe worktree is clean") {
		t.Fatalf("lead did not receive the named reply: %q", messages)
	}
	if got := strings.Join(hc.sent("t1"), "\n"); got != parentMessages {
		t.Fatalf("the reply went to the exited parent: %q", got)
	}
	after, err := cli("lead", "status")
	requireCoordinationOutput(t, after, err)
	if after != before {
		t.Fatalf("contact changed assignments or reports:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestBuiltLeadContactsCurrentRecipientAfterRevival(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	lead, parent, revived := hc.term("lead"), hc.term("t1"), hc.term("t2")
	hc.stopHerdr("stopped_by_restart")
	if err := hc.client().label(t.Context(), "lead", map[string]string{labelLead: "", labelPhase: "", "sxf-agent-id": "lead"}); err != nil {
		t.Fatal(err)
	}
	if err := hc.client().label(t.Context(), "t1", map[string]string{labelPhase: ""}); err != nil {
		t.Fatal(err)
	}
	lead.address = "revived-lead"
	hc.add(lead)
	parent.address, parent.parent = "revived-parent", "revived-lead"
	hc.add(parent)
	hc.finish("revived-parent")
	revived.address = "revived-investigator"
	hc.add(revived)
	stale := hc.term("t2")
	stale.address, stale.state, stale.status = "same-name-old-attempt", "live", "idle"
	stale.labels[labelAttempt] = strings.Repeat("0", 32)
	hc.add(stale)
	output, err := cli("revived-lead", "message", "--to", "agent", "are you still there?")
	requireCoordinationOutput(t, output, err)
	output, err = cli("revived-investigator", "message", "--lead", "back at work")
	requireCoordinationOutput(t, output, err)
	if got := hc.sent("revived-investigator"); len(got) != 1 || !strings.Contains(got[0], "are you still there?") {
		t.Fatalf("question to revived terminal = %q", got)
	}
	if len(hc.sent("t2")) != 1 || len(hc.sent("same-name-old-attempt")) != 0 {
		t.Fatal("question reached an old terminal")
	}
	if got := hc.sent("revived-lead"); len(got) != 1 || !strings.Contains(got[0], "back at work") || len(hc.sent("lead")) != 0 {
		t.Fatalf("lead replies = %q", got)
	}
}

func TestBuiltAgentMessageWaitsForAssignmentAndKeepsAttemptScope(t *testing.T) {
	hc, root := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	output, err := cli("lead", "message", "--to", "reviewer", "can you confirm?")
	requireCoordinationOutput(t, output, err)
	output, err = cli("t1", "message", "--lead", "confirmed")
	requireCoordinationOutput(t, output, err)
	if got := hc.sent("t1"); len(got) != 2 || !strings.Contains(got[1], "can you confirm?") {
		t.Fatalf("question to direct sub-agent = %q", got)
	}
	if got := hc.sent("lead"); len(got) != 1 || !strings.Contains(got[0], "confirmed") {
		t.Fatalf("reply from direct sub-agent = %q", got)
	}

	if err := hc.client().label(t.Context(), "t2", map[string]string{labelTask: taskPreparing}); err != nil {
		t.Fatal(err)
	}
	if output, err := cli("lead", "message", "--to", "agent", "too early"); err == nil || !strings.Contains(output, "until the assignment has been submitted") {
		t.Fatalf("message during preparation: %v, %s", err, output)
	}
	if err := hc.client().label(t.Context(), "t2", map[string]string{labelTask: taskSubmitted}); err != nil {
		t.Fatal(err)
	}
	inv := invocation{Kind: "ticket", Issue: "7"}
	hc.onCall(func(call string) {
		if call != "hc get t2 --json" {
			return
		}
		hc.onCall(nil)
		record, err := loadRunRecord(root, inv)
		if err != nil {
			t.Error(err)
			return
		}
		record.Attempt = strings.Repeat("0", 32)
		if err := saveRunRecord(root, inv, record); err != nil {
			t.Error(err)
		}
	})
	if output, err := cli("lead", "message", "--to", "agent", "phase restarted"); err == nil || !strings.Contains(output, "stale run or phase") {
		t.Fatalf("message after phase restart: %v, %s", err, output)
	}
	if got := hc.sent("t2"); len(got) != 1 {
		t.Fatalf("rejected question reached the investigator: %q", got)
	}
}

func TestBuiltAgentContactRejectsOutOfScopeAndAmbiguousTargets(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	hc.expect(startsIdle("t3"))
	output, err := cli("lead", "start", "--role", "reviewer", "--name", "other-reviewer", "review independently")
	requireCoordinationOutput(t, output, err)
	output, err = cli("t3", "status")
	requireCoordinationOutput(t, output, err, "No sub-agents")
	output, err = cli("t1", "read", "agent")
	requireCoordinationOutput(t, output, err, "agent (parent reviewer)")

	stale := hc.term("t2")
	stale.address = "stale"
	stale.labels["sxf-name"] = "old-agent"
	stale.labels[labelAttempt] = strings.Repeat("0", 32)
	hc.add(stale)
	forward := hc.term("t2")
	forward.address, forward.parent = "third-level", "t2"
	forward.labels["sxf-name"] = "too-deep"
	forward.labels["sxf-parent-id"] = forward.labels["sxf-agent-id"]
	forward.labels["sxf-agent-id"] = strings.Repeat("1", 32)
	hc.add(forward)
	foreign := hc.term("t3")
	foreign.address = "other-checkout"
	foreign.labels["sxf-name"] = "unrelated"
	foreign.labels["sxf-agent-id"] = strings.Repeat("3", 32)
	foreign.labels["sxf-checkout"] += "-other"
	hc.add(foreign)
	impostor := hc.term("t2")
	impostor.address, impostor.parent = "mismatched-parent", "t3"
	impostor.labels["sxf-name"] = "wrong-parent"
	impostor.labels["sxf-agent-id"] = strings.Repeat("4", 32)
	hc.add(impostor)
	alias := hc.term("t2")
	alias.address = "competing-terminal"
	alias.labels["sxf-name"] = "alias"
	duplicate := hc.term("t3")
	duplicate.address = "duplicate-reviewer"
	duplicate.labels["sxf-name"] = "other-reviewer"
	duplicate.labels["sxf-agent-id"] = strings.Repeat("2", 32)
	for _, tc := range []struct {
		caller string
		args   []string
		extra  *fakeTerm
	}{
		{"stale", []string{"message", "--lead", "old reply"}, nil},
		{"lead", []string{"message", "--to", "old-agent", "old target"}, nil},
		{"lead", []string{"message", "--to", "unrelated", "different checkout"}, nil},
		{"lead", []string{"message", "--to", "wrong-parent", "unrelated parent"}, nil},
		{"lead", []string{"message", "--to", "too-deep", "third level"}, nil},
		{"lead", []string{"message", "--to", "agent", "ambiguous identity"}, &alias},
		{"lead", []string{"message", "--to", "other-reviewer", "ambiguous name"}, &duplicate},
		{"t1", []string{"message", "--to", "other-reviewer", "sibling"}, nil},
		{"t3", []string{"read", "agent"}, nil},
		{"lead", []string{"send", "agent", "across two levels"}, nil},
		{"t1", []string{"send", "agent", "ambiguous identity"}, &alias},
		{"t1", []string{"send", "other-reviewer", "sibling assignment"}, nil},
		{"lead", []string{"stop", "old-agent"}, nil},
		{"stale", []string{"stop", "agent"}, nil},
		{"lead", []string{"stop", "unrelated"}, nil},
		{"lead", []string{"stop", "wrong-parent"}, nil},
		{"lead", []string{"stop", "agent"}, &alias},
		{"lead", []string{"stop", "other-reviewer"}, &duplicate},
		{"lead", []string{"stop", "reviewer"}, &alias},
		{"t1", []string{"stop", "other-reviewer"}, nil},
		{"t2", []string{"stop", "agent"}, nil},
	} {
		if tc.extra != nil {
			hc.add(*tc.extra)
		}
		start := len(hc.calls())
		if output, err := cli(tc.caller, tc.args...); err == nil {
			t.Errorf("%s accepted %q: %s", tc.caller, tc.args, output)
		}
		for _, call := range hc.calls()[start:] {
			if strings.HasPrefix(call, "hc send ") || strings.HasPrefix(call, "hc label ") || strings.HasPrefix(call, "hc read ") || strings.HasPrefix(call, "hc interrupt ") {
				t.Errorf("rejected %q invoked %s", tc.args, call)
			}
		}
		if tc.extra != nil {
			hc.remove(tc.extra.address)
		}
	}
}

func TestBuiltAgentWaitIgnoresUnrelatedTerminal(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	hc.finish("t2")
	hc.behave("t1", "working")
	foreign := hc.term("t1")
	foreign.address, foreign.status = "unrelated", "idle"
	foreign.labels[labelAttempt] = strings.Repeat("0", 32)
	hc.add(foreign)
	output, err := cli("lead", "wait", "--timeout", "1")
	requireCoordinationOutput(t, output, err, "Timed out waiting for activity")
}
