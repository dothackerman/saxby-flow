package main

import "testing"

func TestDecideResume(t *testing.T) {
	for _, tc := range []struct {
		label   string
		working bool
		want    resumeDecision
	}{
		{label: "", want: resumeNotInterrupted},
		{label: "false", want: resumeNotInterrupted},
		{label: "submitted", want: resumeClearOnly},
		{label: "resuming", want: resumeInspectPending},
		{label: "true", want: resumeInspectLegacy},
		{label: "ready", want: resumeSend},
		{label: "ready", working: true, want: resumeInspectWorking},
		{label: "interrupting", want: resumeInspectUnknown},
		{label: "other", want: resumeInspectUnknown},
	} {
		sub := terminal{Labels: map[string]string{labelInterrupted: tc.label}}
		if tc.working {
			sub.Status.State = "working"
		}
		if got := decideResume(sub); got != tc.want {
			t.Errorf("label %q, working %v: decision %d, want %d", tc.label, tc.working, got, tc.want)
		}
	}
	if got := decideResume(terminal{}); got != resumeNotInterrupted {
		t.Errorf("sub-agent without labels: decision %d, want %d", got, resumeNotInterrupted)
	}
}
