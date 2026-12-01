package main

import (
	"context"
	"errors"
	"fmt"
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

func TestLeadNames(t *testing.T) {
	base := strings.Repeat("x", 32)
	got := nextName(base, []terminal{{Name: base, State: "live"}, {Name: base[:30] + "-2", State: "live"}, {Name: base[:30] + "-3", State: "finished"}})
	if got != base[:30]+"-3" {
		t.Fatal(got)
	}
}
