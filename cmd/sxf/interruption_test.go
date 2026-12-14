package main

import (
	"strings"
	"testing"
)

func TestResumeHonorsInterruptionEvidence(t *testing.T) {
	for _, tc := range []struct {
		mark, status, inspect string
		wantSends             int
	}{
		{"", "idle", "", 0},
		{"false", "idle", "", 0},
		{"submitted", "idle", "", 0},
		{"resuming", "idle", "delivery is uncertain", 0},
		{"true", "idle", "Legacy interruption", 0},
		{"ready", "idle", "", 1},
		{"ready", "working", "working despite", 0},
		{"interrupting", "idle", "Interruption is uncertain", 0},
		{"other", "idle", "Interruption is uncertain", 0},
	} {
		t.Run(tc.mark+"-"+tc.status, func(t *testing.T) {
			hc := newFakeHC(t)
			hc.add(fakeTerm{address: "lead", status: "idle"})
			hc.add(fakeTerm{address: "sub", parent: "lead", status: tc.status, labels: map[string]string{labelInterrupted: tc.mark}})
			err := hc.supervisor(discardOutput()).continueAgents(t.Context(), runInfo{}, "review", "lead")
			if tc.inspect != "" {
				if err == nil || !strings.Contains(err.Error(), tc.inspect) || len(hc.sent("lead")) != 0 {
					t.Fatalf("expected inspection %q and no lead continuation, got %v and %q", tc.inspect, err, hc.sent("lead"))
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if got := hc.sent("sub"); len(got) != tc.wantSends {
				t.Errorf("messages = %q, want %d", got, tc.wantSends)
			}
		})
	}
}
