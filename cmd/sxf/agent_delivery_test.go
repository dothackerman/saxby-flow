package main

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuiltAgentRejectsFollowupDuringStartup(t *testing.T) {
	for _, parent := range []string{"lead", "t1"} {
		t.Run(parent, func(t *testing.T) {
			hc, call := agentDeliveryCLI(t)
			child := "t1"
			if parent != "lead" {
				hc.expect(startsIdle(parent))
				if out, err := call("lead", "start", "--role", "reviewer", "parent task").CombinedOutput(); err != nil {
					t.Fatalf("start parent: %s %v", out, err)
				}
				child = "t2"
			}
			hc.expect(startsIdle(child))
			waiting, ready := make(chan struct{}), make(chan struct{})
			defer func() {
				if ready != nil {
					close(ready)
				}
			}()
			allowWait := ready
			hc.onCall(func(call string) {
				if strings.HasPrefix(call, "hc wait "+child+" ") {
					close(waiting)
					<-allowWait
				}
			})
			type result struct {
				out []byte
				err error
			}
			finished := make(chan result, 1)
			go func() {
				out, err := call(parent, "start", "--model", "gpt-test", "--effort", "high", "--name", "investigate", "original assignment").CombinedOutput()
				finished <- result{out, err}
			}()
			select {
			case <-waiting:
			case <-time.After(10 * time.Second):
				t.Fatal("start never waited for readiness")
			}
			out, err := call(parent, "send", "investigate", "premature follow-up").CombinedOutput()
			if err == nil || !strings.Contains(string(out), "original assignment") || !strings.Contains(string(out), "sxf agent read investigate") {
				t.Errorf("premature follow-up: %s %v, want original assignment and sxf agent read investigate", out, err)
			}
			out, err = call("lead", "message", "--to", "investigate", "premature question").CombinedOutput()
			if err == nil {
				t.Errorf("premature question succeeded: %s", out)
			}
			checkDeliveryOutput(t, out, "original assignment", "sxf agent read investigate")
			if parent == "lead" {
				labels := maps.Clone(hc.term(child).labels)
				labels["sxf-parent-id"] = labels["sxf-agent-id"]
				labels["sxf-agent-id"] = "11111111111111111111111111111111"
				labels["sxf-name"] = "grandchild"
				labels[labelTask] = taskSubmitted
				hc.add(fakeTerm{address: "grandchild", parent: child, labels: labels})
				out, err := call("grandchild", "message", "premature progress update").CombinedOutput()
				if err == nil {
					t.Errorf("premature message succeeded: %s", out)
				}
				checkDeliveryOutput(t, out, "original assignment", "sxf agent read investigate")
			}
			if sent := hc.sent(child); len(sent) != 0 {
				t.Errorf("input before readiness: %q", sent)
			}
			close(ready)
			ready = nil
			started := <-finished
			if started.err != nil {
				t.Fatalf("start after readiness: %s %v", started.out, started.err)
			}
			checkDeliveryOutput(t, started.out, "Allocated sub-agent investigate", "Created terminal "+child, "reported ready", "Assignment submitted")
			if sent := hc.sent(child); len(sent) != 1 || !strings.HasPrefix(sent[0], "original assignment") {
				t.Fatalf("messages after readiness: %q", sent)
			}
		})
	}
}

func TestBuiltAgentStartupTimeoutLeavesAssignmentUnsubmitted(t *testing.T) {
	hc, call := agentDeliveryCLI(t)
	hc.expect(silent("t1"))
	out, err := call("lead", "start", "--role", "reviewer", "--name", "slow", "original assignment").CombinedOutput()
	if err == nil {
		t.Fatalf("start succeeded without readiness: %s", out)
	}
	checkDeliveryOutput(t, out, "Allocated sub-agent slow", "Created terminal t1", "assignment was not submitted", "cause unknown", "sxf agent read slow")
	for _, args := range [][]string{{"status"}, {"wait", "--timeout", "1"}} {
		out, err := call("lead", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s %v", args, out, err)
		}
		checkDeliveryOutput(t, out, "slow", "assignment was not submitted", "cause unknown", "sxf agent read slow")
		if strings.Contains(string(out), "confirmed failure") {
			t.Fatalf("timeout presented as a failure: %s", out)
		}
	}
	if sent := hc.sent("t1"); len(sent) != 0 {
		t.Fatalf("input after timeout: %q", sent)
	}
	out, err = call("lead", "start", "--role", "reviewer", "--name", "slow", "original assignment").CombinedOutput()
	if err == nil {
		t.Fatalf("reused allocated name: %s", out)
	}
	checkDeliveryOutput(t, out, "already in use")
	hc.expect(startsIdle("t2"))
	out, err = call("lead", "start", "--role", "reviewer", "--name", "replacement", "original assignment").CombinedOutput()
	if err != nil || len(hc.sent("t2")) != 1 {
		t.Fatalf("replacement: %s %v, messages %q", out, err, hc.sent("t2"))
	}
}

func TestBuiltAgentRetriesUnsettledAssignment(t *testing.T) {
	hc, call := agentDeliveryCLI(t)
	hc.expect(startsIdle("t1"))
	hc.breaks("hc send", hc.recordedError("send", "t1", "unavailable"))
	hc.onCall(func(call string) {
		if strings.HasPrefix(call, "hc send t1 ") {
			hc.breaks("hc send", nil)
		}
	})
	out, err := call("lead", "start", "--role", "reviewer", "initial task").CombinedOutput()
	if err != nil {
		t.Fatalf("start: %s %v", out, err)
	}
	checkDeliveryOutput(t, out, "Assignment submitted")
	if len(hc.runCommands()) != 1 || hc.term("t1").labels[labelTask] != taskSubmitted {
		t.Fatal("expected the original reviewer to have a submitted assignment")
	}
	if sent := hc.sent("t1"); len(sent) != 1 || !strings.HasPrefix(sent[0], "initial task") {
		t.Fatalf("expected one assignment in t1, got %q", sent)
	}
}

func TestUnsettledAssignmentRechecksBeforeRetry(t *testing.T) {
	for _, tc := range []struct {
		name, address, key, value, want string
	}{
		{"child cancelled", "t1", labelStopCascade, "true", "no longer preparing"},
		{"parent changed", "lead", labelAssignment, "new", "delegating assignment changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc, _ := delegationFixture(t)
			hc.expect(startsIdle("t1"))
			hc.breaks("hc send", hc.recordedError("send", "t1", "unavailable"))
			hc.onCall(func(call string) {
				if strings.HasPrefix(call, "hc send t1 ") {
					hc.breaks("hc send", nil)
					if err := hc.client().label(t.Context(), tc.address, map[string]string{tc.key: tc.value}); err != nil {
						t.Fatal(err)
					}
				}
			})
			err := startAgent([]string{"--role", "reviewer", "initial task"}, hc.client(), discardOutput())
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(hc.sent("t1")) != 0 {
				t.Fatalf("expected no delivery after %s, got %v, messages %q", tc.name, err, hc.sent("t1"))
			}
		})
	}
}

func TestBuiltAgentDistinguishesRejectionFromUncertainSubmission(t *testing.T) {
	for _, tc := range []struct {
		name, parent     string
		observations     []string
		inspect          []string
		prepare          func(*fakeHC, string)
		wantSendAttempts int
	}{
		{
			"explicit model rejection", "t1",
			[]string{"assignment was not submitted", "Model example is not supported"},
			[]string{"Confirmed agent failure", "Model example is not supported"},
			func(hc *fakeHC, child string) {
				hc.expect(turnEnds(child, "error"))
			}, 0,
		},
		{
			"startup blocker", "lead",
			[]string{"assignment was not submitted", "reported a startup blocker"},
			[]string{"assignment was not submitted", "Harness blocker"},
			func(hc *fakeHC, child string) {
				hc.expect(turnEnds(child, "blocked"))
			}, 0,
		},
		{
			"output unsettled", "t1",
			[]string{"rejected before submission", "output has not settled", "nothing was typed", "replacement with a new name"},
			[]string{"rejected before submission", "output has not settled", "nothing was typed"},
			func(hc *fakeHC, child string) {
				hc.expect(startsIdle(child))
				hc.breaks("hc send", hc.recordedError("send", child, "unavailable"))
			}, 3,
		},
		{
			"lost retry reply", "lead",
			[]string{"submission is uncertain", "Do not resend"},
			[]string{"submission is unconfirmed", "Do not resend"},
			func(hc *fakeHC, child string) {
				hc.expect(startsIdle(child))
				hc.breaks("hc send", hc.recordedError("send", child, "unavailable"))
				hc.onCall(func(call string) {
					if strings.HasPrefix(call, "hc send "+child+" ") {
						hc.breaks("hc send", errors.New("lost send reply"))
					}
				})
			}, 2,
		},
		{
			"lost send reply", "lead",
			[]string{"submission is uncertain", "Do not resend"},
			[]string{"submission is unconfirmed", "Do not resend"},
			func(hc *fakeHC, child string) {
				hc.expect(startsIdle(child))
				hc.breaks("hc send", errors.New("lost send reply"))
			}, 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc, call := agentDeliveryCLI(t)
			child := "t1"
			if tc.parent != "lead" {
				hc.expect(startsIdle(tc.parent))
				if out, err := call("lead", "start", "--role", "reviewer", "parent task").CombinedOutput(); err != nil {
					t.Fatalf("start parent: %s %v", out, err)
				}
				child = "t2"
			}
			tc.prepare(hc, child)
			out, err := call(tc.parent, "start", "--model", "gpt-test", "--effort", "high", "--name", "investigate", "initial task").CombinedOutput()
			if err == nil {
				t.Fatalf("failed start returned success: %s", out)
			}
			checkDeliveryOutput(t, out, "Allocated sub-agent investigate", "sxf agent read investigate")
			checkDeliveryOutput(t, out, tc.observations...)
			for _, args := range [][]string{{"status"}, {"wait", "--timeout", "1"}} {
				out, err := call(tc.parent, args...).CombinedOutput()
				if err != nil {
					t.Fatalf("%v: %s %v", args, out, err)
				}
				checkDeliveryOutput(t, out, tc.inspect...)
				if tc.name != "explicit model rejection" && strings.Contains(string(out), "Confirmed agent failure") {
					t.Errorf("classified delivery evidence alone as an agent failure: %s", out)
				}
			}
			out, err = call(tc.parent, "send", "investigate", "follow-up").CombinedOutput()
			if err == nil {
				t.Fatalf("accepted follow-up with no original assignment confirmation: %s", out)
			}
			attempts := 0
			for _, command := range hc.calls() {
				if strings.HasPrefix(command, "hc send "+child+" ") {
					attempts++
				}
			}
			if attempts != tc.wantSendAttempts {
				t.Fatalf("send attempts = %d, want %d", attempts, tc.wantSendAttempts)
			}
		})
	}
}

func TestBuiltAgentLostTerminalIsNotAFailure(t *testing.T) {
	hc, call := agentDeliveryCLI(t)
	hc.expect(startsIdle("t1"))
	out, err := call("lead", "start", "--role", "reviewer", "work").CombinedOutput()
	if err != nil {
		t.Fatalf("start: %s %v", out, err)
	}
	hc.stopHerdr("stopped_by_restart")
	lead := hc.term("lead")
	lead.address, lead.state, lead.status, lead.reason = "revived", "live", "idle", ""
	hc.add(lead)
	out, err = call("revived", "wait", "--timeout", "1").CombinedOutput()
	if err != nil || strings.Contains(string(out), "Confirmed agent failure") {
		t.Fatalf("lost terminal classified as a failure: %s %v", out, err)
	}
	checkDeliveryOutput(t, out, "reviewer: lost (stopped_by_restart)", "task submitted")
}

func TestBuiltAgentWaitAndStatusRetainLateFailureAndExplicitReport(t *testing.T) {
	hc, call := agentDeliveryCLI(t)
	hc.expect(startsIdle("t1"), startsIdle("t2"), startsIdle("t3"))
	for _, start := range []struct{ parent, name string }{
		{"lead", "implementer"}, {"t1", "investigate"}, {"t1", "blocked-worker"},
	} {
		out, err := call(start.parent, "start", "--model", "gpt-test", "--effort", "high", "--name", start.name, "work").CombinedOutput()
		if err != nil {
			t.Fatalf("start %s: %s %v", start.name, out, err)
		}
	}
	out, err := call("t3", "blocked", "need a decision").CombinedOutput()
	if err != nil {
		t.Fatalf("blocked report: %s %v", out, err)
	}
	hc.finish("t3")
	hc.behave("t2", "working")
	hc.expect(turnEnds("t2", "error"))
	for _, args := range [][]string{{"wait", "--timeout", "1"}, {"status"}} {
		out, err := call("t1", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s %v", args, out, err)
		}
		checkDeliveryOutput(t, out, "investigate: error", "Confirmed agent failure", "sxf agent read investigate", "Report: blocked", "need a decision")
		if strings.Count(string(out), "Confirmed agent failure") != 1 {
			t.Errorf("marked the blocked report as an agent failure: %s", out)
		}
	}
	out, err = call("lead", "status").CombinedOutput()
	if err != nil {
		t.Fatalf("lead status: %s %v", out, err)
	}
	checkDeliveryOutput(t, out, "investigate: error", "(parent implementer)", "Confirmed agent failure")
	for _, command := range hc.calls() {
		if strings.HasPrefix(command, "hc run ") && strings.Contains(command, "sxf-name=investigate") &&
			(!strings.Contains(command, "--parent t1 ") || strings.Contains(command, "--no-notify")) {
			t.Errorf("herdr cannot notify the delegating terminal: %s", command)
		}
	}
	if len(hc.sent("lead")) != 0 || len(hc.sent("t1")) != 2 {
		t.Errorf("unexpected Saxby notifications: lead %q, parent %q", hc.sent("lead"), hc.sent("t1"))
	}
	hc.finish("t1")
	out, err = call("lead", "wait", "--timeout", "1").CombinedOutput()
	if err != nil {
		t.Fatalf("wait for implementer: %s %v", out, err)
	}
	checkDeliveryOutput(t, out, "implementer: exited", "Confirmed agent failure", "before a report", "sxf agent read implementer")
}

func checkDeliveryOutput(t *testing.T, out []byte, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(string(out), part) {
			t.Errorf("output missing %q: %s", part, out)
		}
	}
}

func agentDeliveryCLI(t *testing.T) (*fakeHC, func(string, ...string) *exec.Cmd) {
	t.Helper()
	hc, root := delegationFixture(t)
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	socket := hc.serveCLI(t, dir)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	return hc, func(parent string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, binary, append([]string{"agent"}, args...)...)
		cmd.Dir = root
		cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "HOME=" + dir, "SXF_TEST_HC_SOCKET=" + socket, "GORACE=atexit_sleep_ms=0", "HC_TERMINAL_ID=" + parent}
		return cmd
	}
}

func TestFailureNoticeReachesRevivedParentOnce(t *testing.T) {
	hc, _ := nestedDelegationFixture(t)
	lead, err := hc.client().get(t.Context(), "lead")
	if err != nil {
		t.Fatal(err)
	}
	parent := hc.term("t1")
	hc.mu.Lock()
	hc.terms["t1"].state, hc.terms["t1"].reason = "finished", "stopped_by_restart"
	hc.mu.Unlock()
	parent.address = "revived"
	hc.add(parent)
	hc.finish("t2")
	for range 2 {
		hc.supervisor(discardOutput()).notifyRevivedParents(t.Context(), lead)
	}
	if got := hc.sent("revived"); len(got) != 1 || !strings.Contains(got[0], "sxf agent read agent") {
		t.Fatalf("expected one failure notice at revived parent, got %q", got)
	}
	if len(hc.sent("lead")) != 0 || len(hc.sent("t1")) != 1 {
		t.Fatal("failure notice went to the wrong terminal")
	}
}
