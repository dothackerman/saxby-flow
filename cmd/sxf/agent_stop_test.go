package main

import (
	"strings"
	"testing"
)

func TestBuiltLeadStopsWorkUnderExitedParent(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	output, err := cli("t1", "done", "implementation finished")
	requireCoordinationOutput(t, output, err)
	hc.finish("t1")
	hc.behave("t2", "working")

	output, err = cli("lead", "stop", "reviewer")
	requireCoordinationOutput(t, output, err, "agent: stopped")
	output, err = cli("lead", "wait", "--timeout", "1")
	requireCoordinationOutput(t, output, err, "No active sub-agents", "agent: stopped", "implementation finished")
	if !strings.Contains(strings.Join(hc.calls(), "\n"), "hc interrupt t2") {
		t.Fatal("the investigator was never interrupted")
	}
}

func TestBuiltAgentStopRetriesPartialCascadeBeforeReuse(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	hc.expect(startsIdle("t3"))
	output, err := cli("lead", "start", "--role", "reviewer", "--name", "peer", "work independently")
	requireCoordinationOutput(t, output, err)
	hc.behave("t3", "working")
	hc.behave("t1", "working")
	hc.behave("t2", "ignores-interrupt")

	if output, err := cli("t3", "stop", "agent"); err == nil || !strings.Contains(output, "within your scope") {
		t.Fatalf("sibling stop: %v, %s", err, output)
	}
	output, err = cli("lead", "stop", "reviewer")
	if err == nil || !strings.Contains(output, "reviewer: stopped") || !strings.Contains(output, "agent: stop unresolved") {
		t.Fatalf("partial stop: %v, %s", err, output)
	}
	output, err = cli("lead", "status")
	requireCoordinationOutput(t, output, err, "reviewer: stopped", "agent: working (task stopping)", "peer: working")
	if output, err := cli("lead", "send", "reviewer", "premature reuse"); err == nil || !strings.Contains(output, "cancellation") {
		t.Fatalf("reuse during partial stop: %v, %s", err, output)
	}

	hc.behave("t2", "stops-on-interrupt")
	output, err = cli("lead", "stop", "reviewer")
	requireCoordinationOutput(t, output, err, "reviewer: stopped", "agent: stopped")
	if output, err := cli("lead", "message", "--to", "agent", "question"); err == nil || !strings.Contains(output, "stopped") {
		t.Fatalf("question after cancellation: %v, %s", err, output)
	}
	output, err = cli("lead", "send", "reviewer", "new implementation")
	requireCoordinationOutput(t, output, err, "Follow-up submitted")
	output, err = cli("t1", "send", "agent", "new investigation")
	requireCoordinationOutput(t, output, err, "Follow-up submitted")
	output, err = cli("lead", "status")
	requireCoordinationOutput(t, output, err, "agent: idle (task submitted)", "peer: working (task submitted)")
	for _, address := range []string{"t1", "t2"} {
		if got := hc.sent(address); len(got) != 2 || !strings.HasPrefix(got[1], "new ") {
			t.Fatalf("%s received %q", address, got)
		}
	}
	calls := strings.Join(hc.calls(), "\n")
	if strings.Contains(calls, "hc interrupt t3") || strings.Count(calls, "hc interrupt t1\n") != 1 {
		t.Fatalf("unexpected interrupts:\n%s", calls)
	}
}

func TestBuiltResumeLeavesCancellationStoppedUntilParentAssignsNewWork(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	if output, err := r.run(); err == nil || !strings.Contains(output, "reported no status") {
		t.Fatalf("expected unfinished phase: %v, %s", err, output)
	}

	for _, step := range []struct{ caller, terminal, name string }{
		{"t1", "t2", "implementer"},
		{"t2", "t3", "investigator"},
		{"t1", "t4", "peer"},
	} {
		r.hc.expect(startsIdle(step.terminal))
		output, err := r.agent(step.caller, "start", "--model", "opus", "--effort", "high", "--name", step.name, "old assignment")
		requireCoordinationOutput(t, output, err)
		r.hc.behave(step.terminal, "working")
	}
	r.hc.behave("t3", "ignores-interrupt")
	if output, err := r.agent("t1", "stop", "implementer"); err == nil || !strings.Contains(output, "investigator: stop unresolved") {
		t.Fatalf("expected partial stop: %v, %s", err, output)
	}
	r.hc.finish("t2")
	if err := r.hc.client().label(t.Context(), "t3", map[string]string{labelInterrupted: continuationReady}); err != nil {
		t.Fatal(err)
	}
	r.hc.behave("t3", "reports")
	r.hc.expect(turnEnds("t1", "blocked"))
	if output, err := r.run("--resume"); err == nil || !strings.Contains(output, "waiting for a human") {
		t.Fatalf("ordinary resume: %v, %s", err, output)
	}
	if got := r.hc.sent("t3"); len(got) != 1 {
		t.Fatalf("pending investigator continued: %q", got)
	}

	r.hc.stopHerdr("stopped_by_restart")
	r.hc.expect(startsIdle("t5"), startsIdle("t6"), turnEnds("t5", "blocked"))
	if output, err := r.run("--resume"); err == nil || !strings.Contains(output, "waiting for a human") {
		t.Fatalf("resume after restart: %v, %s", err, output)
	}
	if got := r.hc.sent("t6"); len(got) != 1 || !strings.Contains(got[0], "Continue your interrupted task") {
		t.Fatalf("unaffected peer did not continue: %q", got)
	}
	if launches := r.hc.runCommands(); len(launches) != 6 {
		t.Fatalf("resume relaunched cancelled agents: %q", launches)
	}
	output, err := r.agent("t5", "stop", "implementer")
	requireCoordinationOutput(t, output, err, "investigator: stopped")
	output, err = r.agent("t5", "status")
	requireCoordinationOutput(t, output, err, "implementer: stopped", "investigator: stopped")

	r.hc.expect(startsIdle("t7"))
	output, err = r.agent("t5", "send", "implementer", "new implementation")
	requireCoordinationOutput(t, output, err, "Follow-up submitted")
	r.hc.expect(startsIdle("t8"))
	output, err = r.agent("t7", "send", "investigator", "new investigation")
	requireCoordinationOutput(t, output, err, "Follow-up submitted")
	output, err = r.agent("t7", "done", "second implementation finished")
	requireCoordinationOutput(t, output, err)
	r.hc.finish("t7")
	output, err = r.agent("t8", "done", "findings after reopening")
	requireCoordinationOutput(t, output, err, "the lead")
	for address, want := range map[string]string{"t7": "new implementation", "t8": "new investigation"} {
		if got := r.hc.sent(address); len(got) != 1 || got[0] != want {
			t.Fatalf("%s received %q, want %q", address, got, want)
		}
	}
}

func TestBuiltAgentStopRejectsAnAssignmentChangedDuringResolution(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	output, err := cli("t1", "stop", "agent")
	requireCoordinationOutput(t, output, err, "agent: stopped")
	hc.onCall(func(call string) {
		if !strings.HasPrefix(call, "hc ls --json ") || !strings.Contains(call, "--label sxf-agent-id="+hc.term("t2").labels["sxf-agent-id"]) {
			return
		}
		hc.onCall(nil)
		if _, err := runAgentCommand([]string{"agent", "send", "agent", "new investigation"}, hc.client(), discardOutput()); err != nil {
			t.Errorf("assign replacement work: %v", err)
		}
	})
	output, err = cli("lead", "stop", "agent")
	if err == nil || !strings.Contains(output, "selected assignment changed") {
		t.Fatalf("stop during reassignment: %v, %s", err, output)
	}
	output, err = cli("lead", "status")
	requireCoordinationOutput(t, output, err, "agent: idle (task submitted)", "reviewer: idle (task submitted)")
	if calls := strings.Join(hc.calls(), "\n"); strings.Count(calls, "hc interrupt t2\n") != 1 {
		t.Fatalf("the stop interrupted the new assignment:\n%s", calls)
	}
}

func TestBuiltAgentStopCancelsAnAssignmentWaitingForReadiness(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	t.Setenv("HC_TERMINAL_ID", "lead")
	hc.expect(startsIdle("t3"))
	hc.onCall(func(call string) {
		if !strings.HasPrefix(call, "hc wait t3 ") {
			return
		}
		hc.onCall(nil)
		if _, err := runAgentCommand([]string{"agent", "stop", "starting"}, hc.client(), discardOutput()); err != nil {
			t.Errorf("cancel while waiting for readiness: %v", err)
		}
	})
	output, err := cli("lead", "start", "--role", "reviewer", "--name", "starting", "assignment to cancel")
	if err == nil || !strings.Contains(output, "no longer preparing") {
		t.Fatalf("start after cancellation: %v, %s", err, output)
	}
	output, err = cli("lead", "status")
	requireCoordinationOutput(t, output, err, "starting: stopped")
	if messages := hc.sent("t3"); len(messages) != 0 {
		t.Fatalf("the cancelled assignment reached the terminal: %q", messages)
	}
}

func TestStopWithLostConfirmationReservesTheAssignment(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	const confirm = "hc label t2 sxf-removed-failure= sxf-task=stopped interrupted="
	hc.breaks(confirm, hc.exitErr(9))
	hc.onCall(func(call string) {
		if call == confirm {
			hc.onCall(nil)
			hc.breaks(confirm, nil)
			if err := hc.client().label(t.Context(), "t2", map[string]string{labelTask: taskStopped, labelRemovedFailure: "", labelInterrupted: ""}); err != nil {
				t.Error(err)
			}
		}
	})
	if out, err := cli("lead", "stop", "agent"); err == nil || !strings.Contains(out, "stop unresolved") {
		t.Fatalf("want unresolved stop, got %s %v", out, err)
	}
	if out, err := cli("t1", "send", "agent", "replacement"); err == nil || !strings.Contains(out, "cancellation") {
		t.Fatalf("want pending cancellation, got %s %v", out, err)
	}
	out, err := cli("lead", "stop", "agent")
	requireCoordinationOutput(t, out, err, "agent: stopped")
	out, err = cli("t1", "send", "agent", "replacement")
	requireCoordinationOutput(t, out, err, "Follow-up submitted")
}
