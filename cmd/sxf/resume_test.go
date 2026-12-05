package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLatestLead(t *testing.T) {
	hc := newFakeHC(t)
	leadLabels := func(phase string) map[string]string {
		return map[string]string{"issue": "42", "lead": "true", "phase": phase}
	}
	hc.add(fakeTerm{address: "wrong", cwd: "/elsewhere", status: "done", labels: leadLabels("review")})
	hc.add(fakeTerm{address: "new", cwd: "/work", status: "done", createdMS: 20, labels: map[string]string{"issue": "42", "lead": "true", "phase": "review", "verdict": "done"}})
	hc.add(fakeTerm{address: "old", cwd: "/work", status: "working", createdMS: 10, labels: leadLabels("implement")})
	lead, err := hc.herdr().latestLead(t.Context(), runInfo{Issue: "42", Worktree: "/work"})
	if err != nil || lead.Address != "new" || lead.Labels["verdict"] != "done" || lead.Status.State != "done" {
		t.Fatal(lead, err)
	}
	if slices.Contains(hc.calls(), "hc get wrong --json") {
		t.Error("a lead of another worktree was fetched")
	}
}

func TestContinueAgents(t *testing.T) {
	const message = "Continue your interrupted task."
	for _, state := range []string{"working", "done"} {
		t.Run(state, func(t *testing.T) {
			hc := newFakeHC(t)
			hc.add(fakeTerm{address: "t1", status: state, labels: map[string]string{"verdict": "blocked: tests"}})
			hc.add(fakeTerm{address: "a", parent: "t1", labels: map[string]string{"interrupted": "true"}})
			hc.add(fakeTerm{address: "b", parent: "t1"})
			if err := hc.herdr().continueAgents(t.Context(), "t1"); err != nil {
				t.Fatal(err)
			}
			if got := hc.sent("a"); !slices.Equal(got, []string{message}) {
				t.Errorf("sent to the interrupted child: %q", got)
			}
			if got := hc.sent("b"); len(got) != 0 {
				t.Errorf("sent to the child that was not interrupted: %q", got)
			}
			if got := hc.term("a").labels; got["interrupted"] != "" {
				t.Errorf("labels of the interrupted child: %v", got)
			}
			if got := hc.term("t1").labels; got["verdict"] != "" {
				t.Errorf("labels of the lead: %v", got)
			}
			want := []string{message}
			if state == "working" {
				want = nil
			}
			if got := hc.sent("t1"); !slices.Equal(got, want) {
				t.Errorf("sent to the lead: %q, want %q", got, want)
			}
		})
	}
}

func TestInterruptAgents(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1", status: "working"})
	hc.add(fakeTerm{address: "a", parent: "t1", status: "working"})
	hc.add(fakeTerm{address: "b", parent: "t1", status: "working"})
	hc.add(fakeTerm{address: "c", parent: "t1", status: "idle"})
	arrivals := make(chan string, 2)
	release := make(chan struct{})
	hc.onCall(func(call string) {
		if call == "hc interrupt a" || call == "hc interrupt b" {
			arrivals <- call
			<-release
		}
	})
	done := make(chan error, 1)
	go func() { done <- hc.herdr().interruptAgents(t.Context(), "t1") }()
	for range 2 {
		select {
		case <-arrivals:
		case <-time.After(time.Second):
			close(release)
			t.Fatal("working children were not interrupted together")
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got := strings.Join(hc.calls(), "|")
	if !strings.HasSuffix(got, "hc interrupt t1|hc get t1 --json|hc interrupt t1") {
		t.Fatal(got)
	}
	if pauses := hc.pauses(); !slices.Equal(pauses, []time.Duration{15 * time.Second}) {
		t.Errorf("pauses = %v", pauses)
	}
	for _, address := range []string{"a", "b"} {
		if hc.term(address).labels["interrupted"] != "true" {
			t.Errorf("%s is not marked as interrupted", address)
		}
	}
	if hc.term("c").labels["interrupted"] != "" {
		t.Error("an idle child is marked as interrupted")
	}
}

func TestResumePoint(t *testing.T) {
	phases := []phase{{Name: "implement"}, {Name: "review"}}
	run := func(worktree string) runInfo { return runInfo{Issue: "42", Worktree: worktree} }
	lead := func(hc *fakeHC, worktree string, labels map[string]string) {
		labels["issue"], labels["lead"] = "42", "true"
		hc.add(fakeTerm{address: "t1", cwd: worktree, status: "done", labels: labels})
	}
	for _, tc := range []struct {
		name    string
		labels  map[string]string
		start   int
		address string
	}{
		{"working", map[string]string{"phase": "implement"}, 0, "t1"},
		{"done", map[string]string{"phase": "implement", "verdict": "done"}, 1, ""},
		{"last done", map[string]string{"phase": "review", "verdict": "done"}, 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worktree := t.TempDir()
			gitTest(t, worktree, "init")
			hc := newFakeHC(t)
			lead(hc, worktree, tc.labels)
			start, address, err := hc.herdr().resumePoint(t.Context(), run(worktree), phases)
			if err != nil || start != tc.start || address != tc.address {
				t.Fatal(start, address, err)
			}
		})
	}
	t.Run("no lead", func(t *testing.T) {
		hc := newFakeHC(t)
		if _, _, err := hc.herdr().resumePoint(t.Context(), run("/work"), phases); err == nil || !strings.Contains(err.Error(), "--resume <phase>") {
			t.Fatal(err)
		}
	})
	t.Run("unknown phase", func(t *testing.T) {
		hc := newFakeHC(t)
		lead(hc, "/work", map[string]string{"phase": "gone"})
		_, _, err := hc.herdr().resumePoint(t.Context(), run("/work"), phases)
		if missing, ok := errors.AsType[*noPhaseError](err); !ok || missing.name != "gone" {
			t.Fatal(err)
		}
	})
	t.Run("dirty", func(t *testing.T) {
		worktree := t.TempDir()
		gitTest(t, worktree, "init")
		put(t, worktree+"/untracked", "x", 0o644)
		hc := newFakeHC(t)
		lead(hc, worktree, map[string]string{"phase": "implement", "verdict": "done"})
		_, _, err := hc.herdr().resumePoint(t.Context(), run(worktree), phases)
		if err == nil || !strings.Contains(err.Error(), "uncommitted") || !strings.Contains(err.Error(), "hc attach t1") {
			t.Fatal(err)
		}
	})
}
