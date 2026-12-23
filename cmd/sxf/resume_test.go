package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"syscall"
	"testing"
)

var (
	resumeMessage     = mustContinueMessage(continueMessage)
	leadResumeMessage = mustContinueMessage(leadContinueMessage)
)

func TestInterruptReachesWorkingGrandchildOfIdleParent(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", status: "idle"})
	hc.add(fakeTerm{address: "parent", parent: "lead", status: "idle"})
	hc.add(fakeTerm{address: "child", parent: "parent", status: "working"})
	if err := hc.supervisor(discardOutput()).interruptAgents(t.Context(), "lead"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(hc.calls(), "hc interrupt child") || hc.term("child").labels["interrupted"] != "ready" {
		t.Fatalf("working grandchild was not interrupted and marked: %v", hc.calls())
	}
}

func TestInterruptReachesWorkingGrandchildAfterParentExits(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", status: "idle"})
	hc.add(fakeTerm{address: "parent", parent: "lead", status: "idle"})
	hc.add(fakeTerm{address: "child", parent: "parent", status: "working"})
	hc.finish("parent")
	if err := hc.supervisor(discardOutput()).interruptAgents(t.Context(), "lead"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(hc.calls(), "hc interrupt child") {
		t.Fatalf("working grandchild was left running after its parent exited: %v", hc.calls())
	}
}

func TestInterruptReachesSurvivorWhoseLeadMoved(t *testing.T) {
	hc := newFakeHC(t)
	labels := map[string]string{labelRunID: "run", labelAttempt: "attempt"}
	hc.add(fakeTerm{address: "old-lead", status: "idle", labels: labels})
	hc.add(fakeTerm{address: "new-lead", status: "idle", labels: labels})
	hc.add(fakeTerm{address: "survivor", parent: "old-lead", status: "working", labels: labels})
	hc.add(fakeTerm{address: "other-run", parent: "new-lead", status: "working", labels: map[string]string{labelRunID: "other", labelAttempt: "attempt"}})
	hc.finish("old-lead")
	if err := hc.supervisor(discardOutput()).interruptAgents(t.Context(), "new-lead"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(hc.calls(), "hc interrupt survivor") {
		t.Fatalf("surviving child was left running: %v", hc.calls())
	}
	if slices.Contains(hc.calls(), "hc interrupt other-run") {
		t.Fatal("interrupted an agent from another run")
	}
}

func mustContinueMessage(render func() (string, error)) string {
	message, err := render()
	if err != nil {
		panic(err)
	}
	return message
}

func TestContinueMessage(t *testing.T) {
	if !strings.Contains(resumeMessage, "sxf agent --help") || strings.Contains(resumeMessage, "hc ") {
		t.Fatalf("continuation instructions = %q", resumeMessage)
	}
}

func resumeTestPhase(t *testing.T, leadStatus string) (*fakeHC, func(context.Context) error) {
	t.Helper()
	t.Setenv("HC_TERMINAL_ID", "")
	worktree := t.TempDir()
	gitTest(t, worktree, "init")
	run := runInfo{Kind: "ticket", Issue: "7", Worktree: worktree}
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", status: leadStatus, labels: map[string]string{"verdict": "blocked: work"}})
	for _, sub := range []string{"a", "b"} {
		hc.add(fakeTerm{address: sub, parent: "lead", labels: map[string]string{"interrupted": "ready"}})
	}
	hc.add(fakeTerm{address: "c", parent: "lead", labels: map[string]string{"interrupted": "false"}})
	return hc, func(ctx context.Context) error {
		return hc.supervisor(discardOutput()).runPhase(ctx, run, phase{Name: "review"}, "lead")
	}
}

func TestContinueAgents(t *testing.T) {
	for _, state := range []string{"working", "done"} {
		t.Run(state, func(t *testing.T) {
			hc := newFakeHC(t)
			hc.add(fakeTerm{address: "t1", status: state, labels: map[string]string{"verdict": "blocked: tests"}})
			hc.add(fakeTerm{address: "a", parent: "t1", labels: map[string]string{"interrupted": "ready"}})
			hc.add(fakeTerm{address: "b", parent: "t1"})
			worktree := t.TempDir()
			gitTest(t, worktree, "init")
			hc.onCall(func(call string) {
				if call == "hc wait t1 --timeout 120 --json" {
					if got := hc.term("t1").labels["verdict"]; got != "" {
						t.Errorf("verdict before waiting: %q", got)
					}
				}
			})
			hc.expect(turnEnds("t1", "done").label("verdict", "done"))
			if err := hc.supervisor(discardOutput()).runPhase(t.Context(), runInfo{Issue: "7", Worktree: worktree}, phase{Name: "implement"}, "t1"); err != nil {
				t.Fatal(err)
			}
			if got := hc.sent("a"); !slices.Equal(got, []string{resumeMessage}) {
				t.Errorf("sent to the interrupted sub-agent: %q", got)
			}
			if got := hc.sent("b"); len(got) != 0 {
				t.Errorf("sent to the sub-agent that was not interrupted: %q", got)
			}
			if got := hc.term("a").labels; got["interrupted"] != "" {
				t.Errorf("labels of the interrupted sub-agent: %v", got)
			}
			want := []string{leadResumeMessage}
			if state == "working" {
				want = nil
			}
			if got := hc.sent("t1"); !slices.Equal(got, want) {
				t.Errorf("sent to the lead: %q, want %q", got, want)
			}
		})
	}
}

func TestResumeRequiresInspectionForLegacyInterruptionLabels(t *testing.T) {
	hc, resume := resumeTestPhase(t, "done")
	if err := hc.client().label(t.Context(), "a", map[string]string{"interrupted": "true"}); err != nil {
		t.Fatal(err)
	}
	if err := hc.client().send(t.Context(), "a", resumeMessage); err != nil {
		t.Fatal(err)
	}
	err := resume(t.Context())
	checkResumeReport(t, err,
		"Sub-agent a: Legacy interruption label leaves continue message delivery uncertain",
		"hc attach a",
		"hc label a interrupted=",
		"hc label a interrupted=ready",
		"Sub-agent b: Herdr submitted the continue message",
	)
	checkResumeSends(t, hc, 1, 1, 0)

	if err := hc.client().label(t.Context(), "a", map[string]string{"interrupted": ""}); err != nil {
		t.Fatal(err)
	}
	if err := hc.client().label(t.Context(), "c", map[string]string{"interrupted": "true"}); err != nil {
		t.Fatal(err)
	}
	err = resume(t.Context())
	checkResumeReport(t, err, "Sub-agent c: Legacy interruption label leaves continue message delivery uncertain", "hc label c interrupted=ready")
	checkResumeSends(t, hc, 1, 1, 0)

	if err := hc.client().label(t.Context(), "c", map[string]string{"interrupted": "ready"}); err != nil {
		t.Fatal(err)
	}
	hc.expect(turnEnds("lead", "done").label("verdict", "done"))
	if err := resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := hc.sent("c"); !slices.Equal(got, []string{resumeMessage}) {
		t.Errorf("messages to c = %q, want one continue after manual confirmation", got)
	}
}

func TestResumeOnlySendsAfterAConfirmedInterruption(t *testing.T) {
	for _, tc := range []struct {
		name, outcome, detail string
		failure               error
	}{
		{name: "lost response", failure: errors.New("connection lost"), detail: "connection lost"},
		{name: "still working", outcome: "still_working", detail: "still_working"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc := newFakeHC(t)
			hc.add(fakeTerm{address: "lead", status: "working"})
			hc.add(fakeTerm{address: "a", parent: "lead", status: "working", interruptOutcome: tc.outcome})
			hc.add(fakeTerm{address: "b", parent: "lead", status: "working"})
			worktree := t.TempDir()
			gitTest(t, worktree, "init")
			run := runInfo{Kind: "ticket", Issue: "7", Worktree: worktree}
			p := phase{Name: "review"}
			supervisor := hc.supervisor(discardOutput())
			hc.breaks("hc interrupt a", tc.failure)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			hc.onCall(func(call string) {
				if call == "hc wait lead --timeout 120 --json" {
					cancel()
				}
			})
			err := supervisor.runPhase(ctx, run, p, "lead")
			checkResumeReport(t, err, "interrupting the agents failed", tc.detail)

			hc.breaks("hc interrupt a", nil)
			err = supervisor.runPhase(t.Context(), run, p, "lead")
			checkResumeReport(t, err, "Sub-agent a: Interruption is uncertain", "hc attach a",
				"Sub-agent b: Herdr submitted the continue message", "Lead agent lead: Continue message skipped")
			checkResumeSends(t, hc, 0, 1, 0)
		})
	}
}

func TestStopRequiresAnInterruptionRecord(t *testing.T) {
	for _, tc := range []struct {
		name       string
		persistent bool
	}{
		{name: "transient label error"},
		{name: "persistent label error", persistent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc := newFakeHC(t)
			hc.add(fakeTerm{address: "lead", status: "working"})
			hc.add(fakeTerm{address: "a", parent: "lead", status: "working"})
			hc.add(fakeTerm{address: "b", parent: "lead", status: "working"})
			worktree := t.TempDir()
			gitTest(t, worktree, "init")
			run := runInfo{Kind: "ticket", Issue: "7", Worktree: worktree}
			p := phase{Name: "review"}
			supervisor := hc.supervisor(discardOutput())
			const marker = "hc label a interrupted=interrupting"
			hc.breaks(marker, errors.New("could not write label"))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			markerWrites := 0
			hc.onCall(func(call string) {
				switch call {
				case "hc wait lead --timeout 120 --json":
					cancel()
				case marker:
					markerWrites++
					if !tc.persistent {
						hc.breaks(marker, nil)
					}
				case "hc interrupt a":
					if got := hc.term("a").labels["interrupted"]; got != "interrupting" {
						t.Errorf("interruption was sent with label %q, want interrupting", got)
					}
				}
			})
			err := supervisor.runPhase(ctx, run, p, "lead")
			if markerWrites != 2 {
				t.Errorf("interruption marker writes = %d, want 2", markerWrites)
			}
			if got := hc.term("b").labels["interrupted"]; got != "ready" {
				t.Errorf("sub-agent b interruption label = %q, want ready", got)
			}
			aSends := 1
			if tc.persistent {
				checkResumeReport(t, err, "sub-agent a: skipped interruption", "could not write label", "hc attach a")
				if a := hc.term("a"); a.status != "working" || a.labels["interrupted"] != "" {
					t.Errorf("sub-agent a had status %q and labels %v", a.status, a.labels)
				}
				aSends = 0
			} else {
				checkResumeReport(t, err, "The agents are interrupted and stay open in herdr.")
				if got := hc.term("a").labels["interrupted"]; got != "ready" {
					t.Errorf("sub-agent a interruption label = %q, want ready", got)
				}
			}

			hc.expect(turnEnds("lead", "done").label("verdict", "done"))
			if err := supervisor.runPhase(t.Context(), run, p, "lead"); err != nil {
				t.Fatal(err)
			}
			checkResumeSends(t, hc, aSends, 1, 1)
		})
	}
}

func TestResumeRepairsSubmittedSubAgentAfterLabelFailure(t *testing.T) {
	hc, resume := resumeTestPhase(t, "done")
	const clear = "hc label a interrupted="
	hc.breaks(clear, errors.New("injected label failure"))
	err := resume(t.Context())
	checkResumeReport(t, err,
		"Sub-agent a: Herdr submitted the continue message. Could not clear the interruption label",
		"Sub-agent b: Herdr submitted the continue message",
		"Lead agent lead: Continue message skipped while sub-agent recovery is incomplete",
	)
	checkResumeSends(t, hc, 1, 1, 0)
	if got := hc.term("a").labels["interrupted"]; got != "submitted" {
		t.Errorf("recovery label = %q, want submitted", got)
	}

	hc.breaks(clear, nil)
	hc.expect(turnEnds("lead", "done").label("verdict", "done"))
	if err := resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkResumeSends(t, hc, 1, 1, 1)
	for _, address := range []string{"a", "b"} {
		if got := hc.term(address).labels["interrupted"]; got != "" {
			t.Errorf("%s still has interruption label %q", address, got)
		}
	}
}

func TestResumeContinuesOtherSubAgentsAfterBlockedSend(t *testing.T) {
	hc, resume := resumeTestPhase(t, "blocked")
	send := "hc send a " + resumeMessage
	hc.breaks(send, hc.exitErr(9))
	err := resume(t.Context())
	checkResumeReport(t, err,
		"Sub-agent a: Herdr rejected the continue message",
		"Sub-agent b: Herdr submitted the continue message",
		"Lead agent lead: Waiting for a human",
		"Answer in the lead agent",
	)
	if !exitCode(err, 9) {
		t.Errorf("resume error did not preserve the blocked exit: %v", err)
	}
	checkResumeSends(t, hc, 0, 1, 0)
	if got := hc.term("a").labels["interrupted"]; got != "ready" {
		t.Errorf("rejected send left interruption label %q", got)
	}

	hc.breaks(send, nil)
	hc.behave("lead", "reports")
	hc.expect(turnEnds("lead", "done").label("verdict", "done"))
	if err := resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkResumeSends(t, hc, 1, 1, 1)
}

func TestResumeRetriesSendsThatCouldNotStartHC(t *testing.T) {
	for _, tc := range []struct {
		address      string
		startErr     error
		report       string
		subAgentSent int
	}{
		{"a", syscall.ENOEXEC, "Sub-agent a: Could not start hc send", 0},
		{"lead", syscall.EACCES, "Lead agent lead: Could not start hc send. The continue message was unsent", 1},
	} {
		t.Run(tc.address, func(t *testing.T) {
			hc, resume := resumeTestPhase(t, "done")
			message := resumeMessage
			if tc.address == "lead" {
				message = leadResumeMessage
			}
			send := "hc send " + tc.address + " " + message
			hc.cannotStartSend(send, tc.startErr)
			err := resume(t.Context())
			checkResumeReport(t, err, tc.report, "Restore access to hc", "Sub-agent b: Herdr submitted the continue message")
			checkResumeSends(t, hc, tc.subAgentSent, 1, 0)

			hc.breaks(send, nil)
			hc.expect(turnEnds("lead", "done").label("verdict", "done"))
			if err := resume(t.Context()); err != nil {
				t.Fatal(err)
			}
			checkResumeSends(t, hc, 1, 1, 1)
		})
	}
}

func TestResumeRequiresInspectionAfterAmbiguousSend(t *testing.T) {
	hc, resume := resumeTestPhase(t, "done")
	send := "hc send a " + resumeMessage
	hc.breaks(send, errors.New("connection lost"))
	err := resume(t.Context())
	checkResumeReport(t, err, "Sub-agent a: Continue message delivery is uncertain", "hc attach a",
		"Sub-agent b: Herdr submitted the continue message", "Lead agent lead: Continue message skipped")
	checkResumeSends(t, hc, 0, 1, 0)
	if got := hc.term("a").labels["interrupted"]; got != "resuming" {
		t.Errorf("ambiguous send left interruption label %q", got)
	}

	hc.breaks(send, nil)
	hc.behave("a", "working")
	calls := len(hc.calls())
	err = resume(t.Context())
	checkResumeReport(t, err, "Sub-agent a: Continue message delivery is uncertain", "hc attach a")
	if slices.Contains(hc.calls()[calls:], send) {
		t.Errorf("retried the uncertain send to a")
	}
	checkResumeSends(t, hc, 0, 1, 0)
}

func TestResumeRequiresInspectionIfSubmissionRecordAndClearFail(t *testing.T) {
	hc, resume := resumeTestPhase(t, "done")
	const submitted = "hc label a interrupted=submitted"
	const clear = "hc label a interrupted="
	hc.breaks(submitted, errors.New("cannot record submission"))
	hc.breaks(clear, errors.New("cannot clear interruption"))
	err := resume(t.Context())
	checkResumeReport(t, err,
		"Sub-agent a: Herdr submitted the continue message. Could not clear the interruption label",
		"Sub-agent a: could not record the confirmed submission",
		"clear it with hc label a interrupted=",
	)
	checkResumeSends(t, hc, 1, 1, 0)

	hc.breaks(submitted, nil)
	hc.breaks(clear, nil)
	err = resume(t.Context())
	checkResumeReport(t, err, "Sub-agent a: Continue message delivery is uncertain", "hc attach a")
	checkResumeSends(t, hc, 1, 1, 0)

	if err := hc.client().label(t.Context(), "a", map[string]string{"interrupted": ""}); err != nil {
		t.Fatal(err)
	}
	hc.expect(turnEnds("lead", "done").label("verdict", "done"))
	if err := resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkResumeSends(t, hc, 1, 1, 1)
}

func TestResumeReportsCancellationAndPreservesPendingAttempt(t *testing.T) {
	hc, resume := resumeTestPhase(t, "done")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hc.onCall(func(call string) {
		if call == "hc send a "+resumeMessage {
			hc.behave("a", "working")
			cancel()
		}
	})
	err := resume(ctx)
	checkResumeReport(t, err,
		"Sub-agent a: Continue message delivery is uncertain",
		"Sub-agent b: continuation skipped after cancellation",
		"Lead agent lead: continue message skipped after cancellation",
		"The agents are interrupted and stay open in herdr.",
	)
	if !errors.Is(err, context.Canceled) || !slices.Contains(hc.calls(), "hc interrupt a") {
		t.Fatalf("cancellation did not interrupt the working sub-agent: %v", err)
	}
	checkResumeSends(t, hc, 0, 0, 0)
	if got := hc.term("a").labels["interrupted"]; got != "resuming" {
		t.Errorf("cancellation overwrote the pending attempt: %q", got)
	}
}

func TestResumeReportsSubmissionsWhenLeadStateCheckFails(t *testing.T) {
	hc, resume := resumeTestPhase(t, "done")
	hc.onCall(func(call string) {
		if call == "hc label b interrupted=" {
			hc.breaks("hc get lead --json", errors.New("get failed"))
		}
	})
	err := resume(t.Context())
	checkResumeReport(t, err,
		"Sub-agent a: Herdr submitted the continue message",
		"Sub-agent b: Herdr submitted the continue message",
		"Lead agent lead: Could not check its state. Skipped the continue message: get failed",
	)
	if strings.Contains(err.Error(), "Answer in the lead agent") {
		t.Errorf("suggested answering a lead with no reported wait: %v", err)
	}
	checkResumeSends(t, hc, 1, 1, 0)
}

func checkResumeReport(t *testing.T, err error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("resume unexpectedly succeeded")
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("resume error missing %q in %q", want, err)
		}
	}
}

func checkResumeSends(t *testing.T, hc *fakeHC, a, b, lead int) {
	t.Helper()
	for address, count := range map[string]int{"a": a, "b": b, "c": 0, "lead": lead} {
		got := hc.sent(address)
		want := resumeMessage
		if address == "lead" {
			want = leadResumeMessage
		}
		if len(got) != count || slices.ContainsFunc(got, func(message string) bool { return message != want }) {
			t.Errorf("messages to %s = %q, want %d continue messages", address, got, count)
		}
	}
}

func TestResumeDoesNotResendAnUncertainLeadContinuation(t *testing.T) {
	hc, resume := resumeTestPhase(t, "idle")
	send := "hc send lead " + leadResumeMessage
	hc.breaks(send, errors.New("connection lost after send"))
	checkResumeReport(t, resume(t.Context()), "Lead agent lead: Continue message delivery is uncertain")
	hc.breaks(send, nil)
	checkResumeReport(t, resume(t.Context()), "Lead agent lead: Continue message delivery is uncertain")
	if got := hc.sent("lead"); len(got) != 0 {
		t.Fatalf("sent to lead before inspection: %q", got)
	}
	if err := hc.client().label(t.Context(), "lead", map[string]string{labelInterrupted: continuationReady}); err != nil {
		t.Fatal(err)
	}
	hc.expect(turnEnds("lead", "done").label(labelVerdict, "done"))
	if err := resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := hc.sent("lead"); !slices.Equal(got, []string{leadResumeMessage}) {
		t.Fatalf("messages after inspection: %q", got)
	}
}

func TestResumeTellsLeadHowToReportPhaseOutcome(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", status: "idle"})
	if err := hc.supervisor(discardOutput()).continueAgents(t.Context(), runInfo{}, "review", "lead"); err != nil {
		t.Fatal(err)
	}
	got := hc.sent("lead")
	if len(got) != 1 || !strings.Contains(got[0], "Continue your interrupted task") || !strings.Contains(got[0], "sxf agent --help") || !strings.Contains(got[0], "direct sub-agents") || !strings.Contains(got[0], "phase outcome") || strings.Contains(got[0], "parent") {
		t.Fatalf("lead continue message = %q", got)
	}
}

func TestResumeTellsSubAgentsHowToReportToParent(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", status: "idle"})
	hc.add(fakeTerm{address: "child", parent: "lead", status: "idle", labels: map[string]string{labelInterrupted: continuationReady}})
	hc.add(fakeTerm{address: "grandchild", parent: "child", status: "idle", labels: map[string]string{labelInterrupted: continuationReady}})
	if err := hc.supervisor(discardOutput()).continueAgents(t.Context(), runInfo{}, "review", "lead"); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"child", "grandchild"} {
		got := hc.sent(address)
		if len(got) != 1 || !strings.Contains(got[0], "Continue your interrupted task") || !strings.Contains(got[0], "sxf agent --help") || !strings.Contains(got[0], "immediate parent") || !strings.Contains(got[0], "direct sub-agents") || !strings.Contains(got[0], "report your outcome to your parent") {
			t.Errorf("%s continue message = %q", address, got)
		}
	}
}
