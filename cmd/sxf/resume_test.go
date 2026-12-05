package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type reply struct {
	args, result string
	err          error
}

func scripted(t *testing.T, steps ...reply) herdr {
	t.Helper()
	index := 0
	t.Cleanup(func() {
		if index != len(steps) {
			t.Errorf("used %d of %d calls", index, len(steps))
		}
	})
	return herdr{exec: func(_ context.Context, _ string, tool string, args ...string) (string, error) {
		call := strings.Join(append([]string{tool}, args...), " ")
		if index >= len(steps) {
			return "", fmt.Errorf("unexpected %s", call)
		}
		step := steps[index]
		index++
		if call != step.args {
			t.Errorf("got %q, want %q", call, step.args)
		}
		return step.result, step.err
	}, pause: func(context.Context, time.Duration) error { return nil }}
}

func TestLatestLead(t *testing.T) {
	h := scripted(t, reply{"hc ls --json --label issue=42 --label lead=true", `{"terminals":[{"state":"live","cwd":"/elsewhere","address":"wrong"},{"state":"live","cwd":"/work","address":"new"},{"state":"live","cwd":"/work","address":"old"}]}`, nil},
		reply{"hc get new --json", `{"created_ms":20,"labels":{"phase":"review","verdict":"done"}}`, nil},
		reply{"hc get old --json", `{"created_ms":10,"labels":{"phase":"implement"}}`, nil})
	lead, err := h.latestLead(t.Context(), runInfo{Issue: "42", Worktree: "/work"})
	if err != nil || lead.Address != "new" || lead.Labels["verdict"] != "done" {
		t.Fatal(lead, err)
	}
}

func TestLatestLeadIgnoresStatusInListing(t *testing.T) {
	h := scripted(t, reply{"hc ls --json --label issue=42 --label lead=true", `{"hidden_finished":0,"terminals":[{"address":"new","agent":"claude-code","cwd":"/work","name":"run42-review","state":"live","status":"done","turn":3},{"address":"old","agent":"claude-code","cwd":"/work","name":"run42-implement","state":"live","status":"working","turn":1}]}`, nil},
		reply{"hc get new --json", `{"created_ms":20,"labels":{"phase":"review","verdict":"done"},"reported":true,"status":{"app":"claude-code","msg":"","state":"done"}}`, nil},
		reply{"hc get old --json", `{"created_ms":10,"labels":{"phase":"implement"},"reported":true,"status":{"app":"claude-code","msg":"","state":"working"}}`, nil})
	lead, err := h.latestLead(t.Context(), runInfo{Issue: "42", Worktree: "/work"})
	if err != nil || lead.Address != "new" || lead.Status.State != "done" {
		t.Fatal(lead, err)
	}
}

func TestContinueAgents(t *testing.T) {
	for _, state := range []string{"working", "done"} {
		t.Run(state, func(t *testing.T) {
			steps := []reply{{"hc label t1 verdict=", "", nil}, {"hc ls --json", `{"terminals":[{"address":"a","parent":"t1","state":"live"},{"address":"b","parent":"t1","state":"live"}]}`, nil}, {"hc get a --json", `{"labels":{"interrupted":"true"}}`, nil}, {"hc get b --json", `{"labels":{}}`, nil}, {"hc send a Continue your interrupted task.", "", nil}, {"hc label a interrupted=", "", nil}, {"hc get t1 --json", `{"status":{"state":"` + state + `"}}`, nil}}
			if state != "working" {
				steps = append(steps, reply{"hc send t1 Continue your interrupted task.", "", nil})
			}
			h := scripted(t, steps...)
			if err := h.continueAgents(t.Context(), "t1"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInterruptAgents(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	arrivals := make(chan string, 2)
	release := make(chan struct{})
	h := herdr{pause: func(_ context.Context, d time.Duration) error {
		if d != 15*time.Second {
			t.Errorf("pause %s", d)
		}
		return nil
	}, exec: func(_ context.Context, _, _ string, args ...string) (string, error) {
		call := strings.Join(args, " ")
		mu.Lock()
		calls = append(calls, call)
		mu.Unlock()
		switch call {
		case "ls --json":
			return `{"terminals":[{"address":"a","parent":"t1","state":"live"},{"address":"b","parent":"t1","state":"live"},{"address":"c","parent":"t1","state":"live"}]}`, nil
		case "get a --json", "get b --json", "get t1 --json":
			return `{"status":{"state":"working"}}`, nil
		case "get c --json":
			return `{"status":{"state":"idle"}}`, nil
		case "interrupt a", "interrupt b":
			arrivals <- call
			<-release
		case "label a interrupted=true", "label b interrupted=true", "interrupt t1":
		default:
			return "", errors.New("unexpected " + call)
		}
		return "", nil
	}}
	done := make(chan error, 1)
	go func() { done <- h.interruptAgents(t.Context(), "t1") }()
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
	got := strings.Join(calls, "|")
	if !strings.HasSuffix(got, "interrupt t1|get t1 --json|interrupt t1") {
		t.Fatal(got)
	}
}

func TestResumePoint(t *testing.T) {
	phases := []phase{{Name: "implement"}, {Name: "review"}}
	run := func(worktree string) runInfo { return runInfo{Issue: "42", Worktree: worktree} }
	const ls = "hc ls --json --label issue=42 --label lead=true"
	lead := func(worktree, labels string) []reply {
		return []reply{{ls, `{"terminals":[{"state":"live","cwd":"` + worktree + `","address":"t1"}]}`, nil}, {"hc get t1 --json", `{"labels":` + labels + `}`, nil}}
	}
	for _, tc := range []struct {
		name, labels string
		start        int
		address      string
	}{
		{"working", `{"phase":"implement"}`, 0, "t1"},
		{"done", `{"phase":"implement","verdict":"done"}`, 1, ""},
		{"last done", `{"phase":"review","verdict":"done"}`, 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worktree := t.TempDir()
			gitTest(t, worktree, "init")
			h := scripted(t, lead(worktree, tc.labels)...)
			start, address, err := h.resumePoint(t.Context(), run(worktree), phases)
			if err != nil || start != tc.start || address != tc.address {
				t.Fatal(start, address, err)
			}
		})
	}
	t.Run("no lead", func(t *testing.T) {
		h := scripted(t, reply{ls, `{"terminals":[]}`, nil})
		if _, _, err := h.resumePoint(t.Context(), run("/work"), phases); err == nil || !strings.Contains(err.Error(), "--resume <phase>") {
			t.Fatal(err)
		}
	})
	t.Run("unknown phase", func(t *testing.T) {
		h := scripted(t, lead("/work", `{"phase":"gone"}`)...)
		_, _, err := h.resumePoint(t.Context(), run("/work"), phases)
		if missing, ok := errors.AsType[*noPhaseError](err); !ok || missing.name != "gone" {
			t.Fatal(err)
		}
	})
	t.Run("dirty", func(t *testing.T) {
		worktree := t.TempDir()
		gitTest(t, worktree, "init")
		put(t, worktree+"/untracked", "x", 0o644)
		h := scripted(t, lead(worktree, `{"phase":"implement","verdict":"done"}`)...)
		_, _, err := h.resumePoint(t.Context(), run(worktree), phases)
		if err == nil || !strings.Contains(err.Error(), "uncommitted") || !strings.Contains(err.Error(), "hc attach t1") {
			t.Fatal(err)
		}
	})
}
