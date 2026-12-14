package main

import (
	"strings"
	"testing"
)

func TestBuiltAgentRemovePreservesExitedFailure(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	output, err := cli("t2", "done", "Previous investigation found missing coverage.")
	requireCoordinationOutput(t, output, err)
	output, err = cli("t1", "send", "agent", "inspect the fallback path")
	requireCoordinationOutput(t, output, err)
	hc.finish("t2")

	output, err = cli("t1", "status")
	requireCoordinationOutput(t, output, err, "Confirmed agent failure:", "before a report")
	output, err = cli("t1", "remove", "agent")
	requireCoordinationOutput(t, output, err, "agent: removed", "before a report")
	output, err = cli("t1", "wait", "--timeout", "1")
	requireCoordinationOutput(t, output, err, "No active sub-agents", "agent: removed", "before a report", "Previous investigation found missing coverage.")
	output, err = cli("lead", "read", "agent")
	requireCoordinationOutput(t, output, err, "Activity for agent (parent reviewer)")
	output, err = cli("lead", "remove", "agent")
	requireCoordinationOutput(t, output, err, "agent: already removed")
	for _, attempt := range []struct {
		caller string
		args   []string
		want   string
	}{
		{"t1", []string{"send", "agent", "new task"}, "was removed"},
		{"lead", []string{"message", "--to", "agent", "question"}, "was removed"},
		{"lead", []string{"stop", "agent"}, "was removed"},
		{"t1", []string{"start", "--model", "gpt-test", "--effort", "high", "--name", "agent", "new task"}, "already in use"},
	} {
		output, err = cli(attempt.caller, attempt.args...)
		if err == nil || !strings.Contains(output, attempt.want) {
			t.Fatalf("%v after removal: %v, %s", attempt.args, err, output)
		}
	}
}

func TestBuiltAgentRemoveRetiresLiveHarnessRejection(t *testing.T) {
	hc, _ := delegationFixture(t)
	cli := coordinationCLI(t, hc)
	hc.expect(turnEnds("t1", "error"))
	output, err := cli("lead", "start", "--role", "reviewer", "check changes")
	if err == nil || !strings.Contains(output, "Model example is not supported") {
		t.Fatalf("start: %v, %s", err, output)
	}
	output, err = cli("lead", "remove", "reviewer")
	requireCoordinationOutput(t, output, err, "reviewer: removed", "Model example is not supported")
	output, err = cli("lead", "wait", "--timeout", "1")
	requireCoordinationOutput(t, output, err, "No active sub-agents", "Model example is not supported")
	for _, call := range hc.calls() {
		if strings.HasPrefix(call, "hc rm ") || strings.HasPrefix(call, "hc send t1 ") {
			t.Fatalf("unexpected terminal action: %s", call)
		}
	}
}

func TestBuiltAgentRemoveRequiresCurrentFailureEvidence(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	hc.behave("t2", "error")
	agentID := hc.term("t2").labels["sxf-agent-id"]
	hc.onCall(func(call string) {
		if strings.HasPrefix(call, "hc ls --all --json") && strings.Contains(call, "sxf-agent-id="+agentID) {
			hc.onCall(nil)
			hc.behave("t2", "working")
		}
	})
	output, err := cli("lead", "remove", "agent")
	if err == nil || !strings.Contains(output, "working, no confirmed failure") {
		t.Fatalf("remove after evidence changed: %v, %s", err, output)
	}
	output, err = cli("lead", "status")
	requireCoordinationOutput(t, output, err, "agent: working")
	for _, call := range hc.calls() {
		if strings.HasPrefix(call, "hc kill ") || strings.Contains(call, "sxf-removed-failure=") {
			t.Fatalf("removal changed the target: %s", call)
		}
	}
}

func TestBuiltAgentRemoveLeavesInvestigatorReachableUntilStopped(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	hc.finish("t1")
	hc.behave("t2", "working")

	output, err := cli("lead", "remove", "reviewer")
	if err == nil || !strings.Contains(output, "agent (working)") || !strings.Contains(output, "sxf agent stop NAME") {
		t.Fatalf("remove with active investigator: %v, %s", err, output)
	}
	output, err = cli("lead", "message", "--to", "agent", "Can you finish the investigation?")
	requireCoordinationOutput(t, output, err, "Message submitted to agent")
	output, err = cli("lead", "stop", "agent")
	requireCoordinationOutput(t, output, err, "agent: stopped")
	output, err = cli("lead", "remove", "reviewer")
	requireCoordinationOutput(t, output, err, "reviewer: removed")
	output, err = cli("lead", "status")
	requireCoordinationOutput(t, output, err, "agent: stopped", "reviewer: removed")
}

func TestBuiltAgentRemoveRejectsAgentsWithoutAConfirmedFailure(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	reject := func(want string) {
		t.Helper()
		output, err := cli("lead", "remove", "agent")
		if err == nil || !strings.Contains(output, want) || !strings.Contains(output, "sxf agent read agent") {
			t.Fatalf("remove with %s: %v, %s", want, err, output)
		}
	}
	reject("idle, no confirmed failure")
	hc.behave("t2", "blocked")
	reject("blocked, no confirmed failure")
	output, err := cli("t2", "blocked", "waiting for access")
	requireCoordinationOutput(t, output, err)
	hc.behave("t2", "error")
	reject("reported blocked")
	output, err = cli("t2", "done", "investigation complete")
	requireCoordinationOutput(t, output, err)
	reject("reported done")
	hc.behave("t2", "reports")
	output, err = cli("lead", "stop", "agent")
	requireCoordinationOutput(t, output, err, "agent: stopped")
	reject("stopped")

	hc.expect(silent("t3"))
	output, err = cli("lead", "start", "--role", "reviewer", "--name", "timed-out", "read the diff")
	if err == nil || !strings.Contains(output, "timed out waiting for readiness") {
		t.Fatalf("start: %v, %s", err, output)
	}
	output, err = cli("lead", "remove", "timed-out")
	if err == nil || !strings.Contains(output, "no confirmed failure") || !strings.Contains(output, "timed out waiting for readiness") {
		t.Fatalf("remove timed-out startup: %v, %s", err, output)
	}
	lost := hc.term("t3")
	lost.status, lost.state, lost.reason = "", "finished", "stopped_by_restart"
	hc.remove("t3")
	hc.add(lost)
	output, err = cli("lead", "remove", "timed-out")
	if err == nil || !strings.Contains(output, "lost (stopped_by_restart)") {
		t.Fatalf("remove lost agent: %v, %s", err, output)
	}
	for _, call := range hc.calls() {
		if strings.HasPrefix(call, "hc kill ") {
			t.Fatalf("removal ended an unconfirmed target: %s", call)
		}
	}
}

func TestBuiltAgentRemoveRejectsAmbiguousAndOutOfScopeTargets(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	hc.expect(startsIdle("t3"))
	output, err := cli("lead", "start", "--role", "reviewer", "--name", "peer", "independent review")
	requireCoordinationOutput(t, output, err)
	output, err = cli("t2", "remove", "reviewer")
	if err == nil || !strings.Contains(output, "no sub-agents to remove") {
		t.Fatalf("second-level caller: %v, %s", err, output)
	}
	hc.finish("t2")
	output, err = cli("t3", "remove", "agent")
	if err == nil || !strings.Contains(output, "within your scope") {
		t.Fatalf("sibling caller: %v, %s", err, output)
	}
	duplicate := hc.term("t2")
	duplicate.address = "duplicate"
	hc.add(duplicate)
	output, err = cli("lead", "remove", "agent")
	if err == nil || !strings.Contains(output, "ambiguous sub-agent") {
		t.Fatalf("ambiguous target: %v, %s", err, output)
	}
	if calls := strings.Join(hc.calls(), "\n"); strings.Contains(calls, "sxf-removed-failure=") {
		t.Fatalf("a refusal recorded removal:\n%s", calls)
	}
}

func TestBuiltAgentRemoveSurvivesRestartAndReservesNameForOneAttempt(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	if output, err := r.run(); err == nil || !strings.Contains(output, "reported no status") {
		t.Fatalf("expected unfinished phase: %v, %s", err, output)
	}
	agent := func(address string, args ...string) (string, error) {
		cmd := r.command(r.worktree, r.older, append([]string{"agent"}, args...)...)
		cmd.Env = append(cmd.Env, "HC_TERMINAL_ID="+address)
		output, err := cmd.CombinedOutput()
		return string(output), err
	}
	r.hc.expect(turnEnds("t2", "error"))
	output, err := agent("t1", "start", "--role", "reviewer", "first attempt")
	if err == nil || !strings.Contains(output, "harness reported an error") {
		t.Fatalf("start: %v, %s", err, output)
	}
	output, err = agent("t1", "remove", "reviewer")
	requireCoordinationOutput(t, output, err, "reviewer: removed")
	r.hc.stopHerdr("stopped_by_restart")
	r.hc.expect(startsIdle("t3"), turnEnds("t3", "blocked"))
	if output, err = r.run("--resume"); err == nil || !strings.Contains(output, "waiting for a human") {
		t.Fatalf("expected resumed lead: %v, %s", err, output)
	}
	output, err = agent("t3", "status")
	requireCoordinationOutput(t, output, err, "reviewer: removed", "Model example is not supported")
	if output, err = agent("t3", "start", "--role", "reviewer", "--name", "reviewer", "duplicate"); err == nil || !strings.Contains(output, "already in use") {
		t.Fatalf("reserved name after restart: %v, %s", err, output)
	}
	if calls := r.hc.runCommands(); len(calls) != 3 {
		t.Fatalf("ordinary resume launched more than the lead: %q", calls)
	}

	r.hc.expect(turnEnds("t4", "blocked"))
	if output, err = r.run("--resume", "implement"); err == nil || !strings.Contains(output, "waiting for a human") {
		t.Fatalf("expected fresh lead: %v, %s", err, output)
	}
	r.hc.expect(startsIdle("t5"))
	output, err = agent("t4", "start", "--role", "reviewer", "--name", "reviewer", "fresh attempt")
	requireCoordinationOutput(t, output, err)
	if output, err = agent("t3", "remove", "reviewer"); err == nil || !strings.Contains(output, "stale run or phase") {
		t.Fatalf("old lead retry: %v, %s", err, output)
	}
	output, err = agent("t4", "status")
	requireCoordinationOutput(t, output, err, "reviewer: idle (task submitted)")
}
