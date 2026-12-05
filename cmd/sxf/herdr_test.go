package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWaitVerdict(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1"})
	hc.add(fakeTerm{address: "t2", parent: "other", status: "working"})
	hc.add(fakeTerm{address: "t3", parent: "t1", status: "working"})
	hc.expect(startsIdle("t1"), silent("t1"), turnEnds("t1", "done"), childStops("t3", "done"), turnEnds("t1", "idle").label("verdict", "done"))
	if err := hc.herdr().waitVerdict(t.Context(), "t1"); err != nil {
		t.Fatal(err)
	}
}

func TestWaitStops(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		steps        []step
	}{
		{"trust", "trust this folder", []step{silent("t1")}},
		{"blocked", "waiting for a human", []step{turnEnds("t1", "blocked")}},
		{"error", "error", []step{turnEnds("t1", "error")}},
		{"exit", "exited", []step{exits("t1")}},
		{"verdict", "blocked: tests", []step{turnEnds("t1", "done").label("verdict", "blocked: tests")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc := newFakeHC(t)
			hc.add(fakeTerm{address: "t1"})
			hc.expect(tc.steps...)
			if err := hc.herdr().waitVerdict(t.Context(), "t1"); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatal(err)
			}
		})
	}
}

func quietPasses(count int) []step {
	steps := []step{turnEnds("t1", "idle")}
	for range count - 1 {
		steps = append(steps, startsIdle("t1"))
	}
	return steps
}

func TestWaitVerdictCountsQuietPassesPerLeadAgentTurn(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1"})
	var steps []step
	for range 2 {
		steps = append(steps, quietPasses(3)...)
	}
	hc.expect(append(steps, turnEnds("t1", "idle").label("verdict", "done"))...)
	if err := hc.herdr().waitVerdict(t.Context(), "t1"); err != nil {
		t.Fatal(err)
	}
	if got := hc.pauses(); len(got) != 6 || slices.Min(got) != 20*time.Second || slices.Max(got) != 20*time.Second {
		t.Errorf("pauses = %v", got)
	}
}

func TestWaitStopsAfterFourQuietPassesInOneLeadAgentTurn(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1"})
	hc.expect(quietPasses(4)...)
	if err := hc.herdr().waitVerdict(t.Context(), "t1"); err == nil || !strings.Contains(err.Error(), "stopped without setting its verdict label") {
		t.Fatal(err)
	}
	if got := hc.pauses(); len(got) != 3 {
		t.Errorf("pauses = %v", got)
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
	children, err := hc.herdr().children(t.Context(), "t1")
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
	children, err := hc.herdr().children(t.Context(), "t1")
	if !errors.Is(err, boom) || !exitCode(err, 9) {
		t.Fatalf("err = %v", err)
	}
	if len(children) != 1 || children[0].Address != "t4" {
		t.Errorf("children = %+v", children)
	}
}
