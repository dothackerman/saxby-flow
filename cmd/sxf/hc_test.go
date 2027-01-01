package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestUnsettledOutputRequiresMessageAndNoInputConfirmation(t *testing.T) {
	hc := newFakeHC(t)
	report := reportedHerdrError(hc.recordedError("send", "t1", "unavailable"))
	if !report.outputUnsettled("t1") || report.outputUnsettled("t2") {
		t.Fatal("expected a retry only for the terminal Herdr identified")
	}
	withoutHint, withoutMessage := report, report
	withoutHint.Hint = ""
	withoutMessage.Message = ""
	if withoutHint.outputUnsettled("t1") || withoutMessage.outputUnsettled("t1") {
		t.Fatal("incomplete evidence allowed a retry")
	}
}

func TestLeadNames(t *testing.T) {
	base := strings.Repeat("x", 32)
	got := nextName(base, []listing{{Name: base, State: "live"}, {Name: base[:30] + "-2", State: "live"}, {Name: base[:30] + "-3", State: "finished"}})
	if got != base[:30]+"-3" {
		t.Fatal(got)
	}
}

func TestChildrenSkipsVanishedTerminals(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1"})
	hc.add(fakeTerm{address: "t2", parent: "t1"})
	hc.add(fakeTerm{address: "t3", parent: "t1", status: "working"})
	hc.onCall(func(call string) {
		if call == "hc get t2 --json" {
			hc.remove("t2")
		}
	})
	children, err := hc.client().children(t.Context(), "t1")
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 1 || children[0].Address != "t3" || children[0].Status.State != "working" {
		t.Errorf("children = %+v", children)
	}
}

func TestChildrenReportsOtherFailures(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1"})
	hc.add(fakeTerm{address: "t2", parent: "t1"})
	hc.add(fakeTerm{address: "t3", parent: "t1"})
	hc.add(fakeTerm{address: "t4", parent: "t1"})
	boom := errors.New("boom")
	hc.breaks("hc get t2 --json", boom)
	hc.breaks("hc get t3 --json", hc.exitErr(9))
	children, err := hc.client().children(t.Context(), "t1")
	if !errors.Is(err, boom) || !exitCode(err, 9) {
		t.Fatalf("err = %v", err)
	}
	if len(children) != 1 || children[0].Address != "t4" {
		t.Errorf("children = %+v", children)
	}
}

func TestHCLaunchArguments(t *testing.T) {
	hc := newFakeHC(t)
	labels := map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelWhere: "#7 review"}
	command := []string{"/path with spaces/sxf", "agent-env", "--", "claude", "review this"}
	address, err := hc.client().run(t.Context(), launch{name: "run7-review", cwd: "/run worktree", labels: labels, command: command})
	if err != nil || address != "t1" {
		t.Fatal(address, err)
	}
	want := []string{
		"run", "--json", "--bg", "--outlive-parent", "--name", "run7-review", "--cwd", "/run worktree",
		"--label", "issue=7", "--label", "phase=review", "--label", "where=#7 review", "--label", "lead=true", "--",
		"/path with spaces/sxf", "agent-env", "--", "claude", "review this",
	}
	answers := hc.rawAnswers()
	if len(answers) != 1 || !slices.Equal(answers[0].args, want) {
		t.Fatalf("launch = %+v, want %q", answers, want)
	}
}
