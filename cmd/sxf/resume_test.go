package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLatestLead(t *testing.T) {
	h := scripted(t, reply{"hc ls --json --label issue=42 --label lead=true", `{"terminals":[{"state":"live","cwd":"/elsewhere","address":"wrong"},{"state":"live","cwd":"/work","address":"new"},{"state":"live","cwd":"/work","address":"old"}]}`, nil},
		reply{"hc get new --json", `{"created_ms":20,"labels":{"phase":"review","verdict":"done"}}`, nil},
		reply{"hc get old --json", `{"created_ms":10,"labels":{"phase":"implement"}}`, nil})
	lead, err := h.latestLead(t.Context(), runInfo{Issue: "42", Worktree: "/work"})
	if err != nil || lead.Address != "new" || lead.Labels["verdict"] != "done" {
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
