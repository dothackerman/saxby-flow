package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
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

func TestWaitVerdict(t *testing.T) {
	const wait = "hc wait t1 --timeout 120 --json"
	const get = "hc get t1 --json"
	h := scripted(t,
		reply{wait, `{"reason":"status","status":"idle","turn":0}`, nil},
		reply{wait, `{"reason":"timeout"}`, errors.New("timeout")},
		reply{get, `{"reported":true}`, nil},
		reply{wait, `{"reason":"status","status":"done","turn":1}`, nil},
		reply{get, `{"labels":{}}`, nil},
		reply{"hc ls --json", `{"terminals":[{"address":"t2","parent":"other","state":"live"},{"address":"t3","parent":"t1","state":"live"},{"address":"t4","parent":"t1","state":"finished"}]}`, nil},
		reply{"hc get t3 --json", `{"status":{"state":"working"}}`, nil},
		reply{"hc wait t1 --children any --timeout 600 --json", `{"reason":"children"}`, nil},
		reply{wait, `{"reason":"status","status":"idle","turn":2}`, nil},
		reply{get, `{"labels":{"verdict":"done"}}`, nil})
	if err := h.waitVerdict(t.Context(), "t1"); err != nil {
		t.Fatal(err)
	}
}

func TestWaitStops(t *testing.T) {
	const wait = "hc wait t1 --timeout 120 --json"
	for _, tc := range []struct {
		name, reason string
		steps        []reply
	}{
		{"trust", "trust this folder", []reply{{wait, `{"reason":"timeout"}`, nil}, {"hc get t1 --json", `{"reported":false}`, nil}}},
		{"blocked", "human", []reply{{wait, `{"reason":"status","status":"blocked"}`, nil}, {"hc get t1 --json", `{"status":{"msg":"need human"}}`, nil}}},
		{"error", "error", []reply{{wait, `{"reason":"status","status":"error"}`, nil}}},
		{"exit", "exited", []reply{{wait, `{"reason":"exit"}`, nil}}},
		{"verdict", "blocked: tests", []reply{{wait, `{"reason":"status","status":"done","turn":1}`, nil}, {"hc get t1 --json", `{"labels":{"verdict":"blocked: tests"}}`, nil}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := scripted(t, tc.steps...)
			if err := h.waitVerdict(t.Context(), "t1"); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatal(err)
			}
		})
	}
}

func quietPass(turn int) []reply {
	return []reply{
		{"hc wait t1 --timeout 120 --json", fmt.Sprintf(`{"reason":"status","status":"idle","turn":%d}`, turn), nil},
		{"hc get t1 --json", `{"labels":{}}`, nil},
		{"hc ls --json", `{"terminals":[]}`, nil},
	}
}

func TestWaitVerdictCountsQuietPassesPerLeadAgentTurn(t *testing.T) {
	var steps []reply
	for turn := 1; turn <= 2; turn++ {
		for range 3 {
			steps = append(steps, quietPass(turn)...)
		}
	}
	steps = append(steps,
		reply{"hc wait t1 --timeout 120 --json", `{"reason":"status","status":"idle","turn":3}`, nil},
		reply{"hc get t1 --json", `{"labels":{"verdict":"done"}}`, nil})
	h := scripted(t, steps...)
	if err := h.waitVerdict(t.Context(), "t1"); err != nil {
		t.Fatal(err)
	}
}

func TestWaitStopsAfterFourQuietPassesInOneLeadAgentTurn(t *testing.T) {
	var steps []reply
	for range 4 {
		steps = append(steps, quietPass(1)...)
	}
	h := scripted(t, steps...)
	if err := h.waitVerdict(t.Context(), "t1"); err == nil || !strings.Contains(err.Error(), "stopped without setting its verdict label") {
		t.Fatal(err)
	}
}

func TestLeadNames(t *testing.T) {
	base := strings.Repeat("x", 32)
	got := nextName(base, []terminal{{Name: base, State: "live"}, {Name: base[:30] + "-2", State: "live"}, {Name: base[:30] + "-3", State: "finished"}})
	if got != base[:30]+"-3" {
		t.Fatal(got)
	}
}

func TestChildrenSkipsVanishedTerminals(t *testing.T) {
	const list = `{"terminals":[{"address":"t2","parent":"t1","state":"live"},{"address":"t3","parent":"t1","state":"live"},{"address":"t4","parent":"t1","state":"live"}]}`
	notFound := exec.Command("sh", "-c", "exit 3").Run()
	finished := exec.Command("sh", "-c", "exit 11").Run()
	h := scripted(t,
		reply{"hc ls --json", list, nil},
		reply{"hc get t2 --json", "", fmt.Errorf("hc get: %w", notFound)},
		reply{"hc get t3 --json", `{"address":"t3","status":{"state":"working"}}`, nil},
		reply{"hc get t4 --json", "", finished})
	children, err := h.children(t.Context(), "t1")
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 1 || children[0].Address != "t3" {
		t.Errorf("children = %+v", children)
	}
}

func TestChildrenReportsOtherFailures(t *testing.T) {
	blocked := exec.Command("sh", "-c", "exit 9").Run()
	boom := errors.New("boom")
	h := scripted(t,
		reply{"hc ls --json", `{"terminals":[{"address":"t2","parent":"t1","state":"live"},{"address":"t3","parent":"t1","state":"live"},{"address":"t4","parent":"t1","state":"live"}]}`, nil},
		reply{"hc get t2 --json", "", boom},
		reply{"hc get t3 --json", "", blocked},
		reply{"hc get t4 --json", `{"address":"t4"}`, nil})
	children, err := h.children(t.Context(), "t1")
	if !errors.Is(err, boom) || !exitCode(err, 9) {
		t.Fatalf("err = %v", err)
	}
	if len(children) != 1 {
		t.Errorf("children = %+v", children)
	}
}
