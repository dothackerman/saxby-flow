package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBuiltAgentReportsAfterParentDone(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)

	output, err := cli("t1", "done", "implementation finished")
	requireCoordinationOutput(t, output, err)
	if messages := hc.sent("lead"); len(messages) != 1 ||
		!strings.Contains(messages[0], "implementation finished") ||
		!strings.Contains(messages[0], "Unresolved sub-agents: agent") {
		t.Fatalf("parent completion to lead = %q", messages)
	}
	if strings.Contains(output, "Unresolved sub-agents") {
		t.Fatalf("parent completion printed the lead's notice: %s", output)
	}

	output, err = cli("t2", "message", "investigation continues")
	requireCoordinationOutput(t, output, err)
	output, err = cli("t2", "done", "investigation findings")
	requireCoordinationOutput(t, output, err)
	if messages := hc.sent("lead"); len(messages) != 2 || !strings.Contains(messages[1], "investigation findings") {
		t.Fatalf("late report to lead = %q", messages)
	}
	if messages := hc.sent("t1"); len(messages) != 2 || !strings.Contains(messages[1], "investigation continues") {
		t.Fatalf("original parent messages = %q", messages)
	}
	output, err = cli("lead", "status")
	requireCoordinationOutput(t, output, err, "(parent reviewer)", "Report: done\ninvestigation findings")
	if output, err = cli("lead", "send", "agent", "reassign investigation"); err == nil || !strings.Contains(output, "parent") {
		t.Fatalf("rerouting changed assignment ownership: %v, %s", err, output)
	}
}

func TestBuiltAgentDoesNotResendInterruptedReportAfterRevival(t *testing.T) {
	hc, call := agentDeliveryCLI(t)
	hc.expect(startsIdle("t1"))
	out, err := call("lead", "start", "--role", "reviewer", "work").CombinedOutput()
	if err != nil {
		t.Fatalf("start: %s, %v", out, err)
	}

	cmd := call("t1", "done", "durable findings")
	const confirm = "hc label t1 sxf-report-state="
	hc.breaks(confirm, errors.New("confirmation interrupted"))
	started, killed := make(chan struct{}), make(chan error, 1)
	hc.onCall(func(call string) {
		if call == confirm {
			<-started
			killed <- cmd.Process.Kill()
		}
	})
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	close(started)
	if err := cmd.Wait(); err == nil {
		t.Fatal("report unexpectedly confirmed")
	}
	select {
	case err := <-killed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("reporter was not interrupted")
	}
	hc.onCall(nil)
	revived := hc.term("t1")
	hc.stopHerdr("stopped_by_restart")
	lead := hc.term("lead")
	lead.address, lead.state, lead.status, lead.reason = "revived-lead", "live", "idle", ""
	if err := hc.client().label(t.Context(), "lead", map[string]string{labelLead: "", labelPhase: "", "sxf-agent-id": "lead"}); err != nil {
		t.Fatal(err)
	}
	hc.add(lead)
	revived.address, revived.parent = "revived-reporter", "revived-lead"
	hc.add(revived)

	out, err = call("revived-reporter", "done", "durable findings").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "uncertain") {
		t.Fatalf("repeat: %s, %v", out, err)
	}
	if len(hc.sent("lead")) != 1 || len(hc.sent("revived-lead")) != 0 {
		t.Fatalf("report notification was repeated: old %q, revived %q", hc.sent("lead"), hc.sent("revived-lead"))
	}
	out, err = call("revived-lead", "status").CombinedOutput()
	if err != nil {
		t.Fatalf("status: %s, %v", out, err)
	}
	checkDeliveryOutput(t, out, "Report (submission unconfirmed): done", "durable findings")
}

func TestBuiltAgentKeepsLateReportsAcrossNamedRestart(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	if output, err := r.run(); err == nil || !strings.Contains(output, "reported no status") {
		t.Fatalf("expected unfinished implement phase: %v, %s", err, output)
	}

	r.hc.expect(startsIdle("t2"), startsIdle("t3"))
	output, err := r.agent("t1", "start", "--role", "reviewer", "--name", "reviewer", "original review")
	requireCoordinationOutput(t, output, err)
	output, err = r.agent("t2", "start", "--model", "opus", "--effort", "high", "--name", "investigator", "original investigation")
	requireCoordinationOutput(t, output, err)
	output, err = r.agent("t1", "done", "original verdict")
	requireCoordinationOutput(t, output, err)
	if output, err := r.agent("t1", "blocked", "late blocker"); err == nil || !strings.Contains(output, "already reported done") {
		t.Fatalf("expected completed verdict to be final: %s %v", output, err)
	}
	output, err = r.agent("t3", "done", "earlier findings")
	requireCoordinationOutput(t, output, err, "original phase attempt")
	output, err = r.agent("t3", "blocked", "original blocker")
	requireCoordinationOutput(t, output, err, "original phase attempt")
	output, err = r.agent("t1", "status")
	requireCoordinationOutput(t, output, err, "original blocker", "earlier findings")

	r.hc.finish("t1")
	if output, err := r.run("--resume", "implement"); err == nil || !strings.Contains(output, "reported no status") {
		t.Fatalf("expected fresh implement attempt: %v, %s", err, output)
	}
	r.hc.expect(startsIdle("t5"))
	output, err = r.agent("t4", "start", "--role", "reviewer", "--name", "reviewer", "fresh review")
	requireCoordinationOutput(t, output, err)
	output, err = r.agent("t3", "done", "original investigation findings")
	requireCoordinationOutput(t, output, err, "original phase attempt")
	output, err = r.agent("t2", "done", "original review findings")
	requireCoordinationOutput(t, output, err, "original phase attempt")

	output, err = r.agent("t4", "status")
	requireCoordinationOutput(t, output, err, "reviewer: idle (task submitted)")
	if strings.Contains(output, "original") {
		t.Fatalf("old findings leaked into the restarted attempt: %s", output)
	}
	originalLead, err := r.hc.client().get(t.Context(), "t1")
	if err != nil || originalLead.Labels[labelVerdict] != "done" || originalLead.Labels["sxf-report"] != "original verdict" {
		t.Fatalf("original verdict changed: %v, %v", originalLead.Labels, err)
	}
	for address, want := range map[string]string{"t2": "original review findings", "t3": "original investigation findings"} {
		reporter, err := r.hc.client().get(t.Context(), address)
		if err != nil || reporter.Labels["sxf-report"] != want || reporter.Labels[labelAttempt] != originalLead.Labels[labelAttempt] {
			t.Fatalf("%s original report: %v, %v", address, reporter.Labels, err)
		}
	}
	for _, address := range []string{"t1", "t2", "t3", "t4", "t5"} {
		for _, message := range r.hc.sent(address) {
			if strings.HasPrefix(message, "Sub-agent ") {
				t.Errorf("%s received a notification after the lead's verdict: %q", address, message)
			}
		}
	}
}

func TestBuiltAgentRoutesBlockedReportsUsingCurrentParentEvidence(t *testing.T) {
	for _, state := range []string{"exited", "harness error", "revived", "reported blocked", "lost", "lost after done", "missing", "ambiguous"} {
		t.Run(state, func(t *testing.T) {
			hc, _ := nestedDelegationFixture(t)
			cli := coordinationCLI(t, hc)
			want, leadBefore := "", 0
			switch state {
			case "exited":
				hc.finish("t1")
				want = "lead"
			case "harness error":
				hc.expect(turnEnds("t1", "error"))
				if _, err := hc.client().wait(t.Context(), "t1", time.Second, false); err != nil {
					t.Fatal(err)
				}
				want = "lead"
			case "revived", "lost", "lost after done":
				if state == "lost after done" {
					output, err := cli("t1", "done", "finished implementation")
					requireCoordinationOutput(t, output, err)
					want, leadBefore = "lead", 1
				}
				parent := hc.term("t1")
				hc.mu.Lock()
				hc.terms["t1"].state, hc.terms["t1"].reason = "finished", "stopped_by_restart"
				hc.mu.Unlock()
				if state == "revived" {
					parent.address = "revived-parent"
					hc.add(parent)
					want = parent.address
				}
			case "reported blocked":
				output, err := cli("t1", "blocked", "parent needs input")
				requireCoordinationOutput(t, output, err)
				want, leadBefore = "t1", 1
			case "missing":
				hc.remove("t1")
			case "ambiguous":
				duplicate := hc.term("t1")
				duplicate.address = "duplicate-parent"
				hc.add(duplicate)
			}
			output, err := cli("t2", "blocked", "investigator needs input")
			if want == "" {
				if err == nil || !strings.Contains(output, "report recorded") {
					t.Fatalf("expected recorded report awaiting a recipient: %v, %s", err, output)
				}
			} else {
				requireCoordinationOutput(t, output, err)
			}
			for address, initial := range map[string]int{"lead": leadBefore, "t1": 1, "revived-parent": 0, "duplicate-parent": 0} {
				if address == "t1" && state == "missing" {
					initial = 0
				}
				messages := hc.sent(address)[initial:]
				if address == want {
					if len(messages) != 1 || !strings.Contains(messages[0], "blocked\ninvestigator needs input") {
						t.Fatalf("expected blocked report to %s, got %q", address, messages)
					}
				} else if len(messages) != 0 {
					t.Fatalf("unexpected notifications to %s: %q", address, messages)
				}
			}
			if want == "" {
				term, err := hc.client().get(t.Context(), "t2")
				if err != nil || term.Labels["sxf-report"] != "investigator needs input" {
					t.Fatalf("could not inspect retained blocker: %v, %v", term.Labels, err)
				}
			} else {
				output, err = cli("lead", "status")
				requireCoordinationOutput(t, output, err, "(parent reviewer)", "Report: blocked\ninvestigator needs input")
			}
		})
	}
}

func TestBuiltAgentRoutesReportWhenParentExitsDuringDelivery(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	const notification = "hc send t1 Sub-agent agent: done\nfindings at exit"
	hc.breaks(notification, hc.exitErr(11))
	hc.onCall(func(call string) {
		if call == notification {
			hc.finish("t1")
		}
	})
	output, err := cli("t2", "done", "findings at exit")
	requireCoordinationOutput(t, output, err)
	output, err = cli("t2", "done", "findings at exit")
	requireCoordinationOutput(t, output, err)
	if got := hc.sent("lead"); len(got) != 1 || !strings.Contains(got[0], "findings at exit") {
		t.Fatalf("report to lead = %q", got)
	}
	if got := hc.sent("t1"); len(got) != 1 {
		t.Fatalf("report to exited parent = %q", got)
	}
}

func TestBuiltAgentReportsToLeadAfterParentRemoval(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	cli := coordinationCLI(t, hc)
	output, err := cli("t2", "done", "initial investigation")
	requireCoordinationOutput(t, output, err)
	hc.finish("t1")
	output, err = cli("lead", "remove", "reviewer")
	requireCoordinationOutput(t, output, err, "reviewer: removed")
	output, err = cli("t2", "done", "additional investigation findings")
	requireCoordinationOutput(t, output, err)
	if messages := hc.sent("lead"); len(messages) != 1 || !strings.Contains(messages[0], "additional investigation findings") {
		t.Fatalf("report after parent removal: %q", messages)
	}
	output, err = cli("lead", "status")
	requireCoordinationOutput(t, output, err, "reviewer: removed", "(parent reviewer)", "additional investigation findings")
}
