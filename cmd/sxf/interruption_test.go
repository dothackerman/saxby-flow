package main

import "testing"

func TestDecideResume(t *testing.T) {
	for _, tc := range []struct {
		label         string
		done, working bool
		want          resumeDecision
	}{
		{label: "", want: resumeNotInterrupted},
		{label: "false", want: resumeNotInterrupted},
		{label: "false", done: true, working: true, want: resumeNotInterrupted},
		{label: "submitted", want: resumeClearOnly},
		{label: "submitted", done: true, working: true, want: resumeClearOnly},
		{label: "resuming", want: resumeInspectPending},
		{label: "resuming", done: true, working: true, want: resumeInspectPending},
		{label: "true", want: resumeInspectLegacy},
		{label: "true", done: true, working: true, want: resumeInspectLegacy},
		{label: "ready", want: resumeSend},
		{label: "ready", done: true, want: resumeInspectCompleted},
		{label: "ready", working: true, want: resumeInspectWorking},
		{label: "ready", done: true, working: true, want: resumeInspectCompleted},
		{label: "interrupting", want: resumeInspectUnknown},
		{label: "interrupting", done: true, working: true, want: resumeInspectUnknown},
		{label: "other", want: resumeInspectUnknown},
	} {
		sub := terminal{Labels: map[string]string{labelInterrupted: tc.label}}
		if tc.working {
			sub.Status.State = "working"
		}
		if got := decideResume(sub, tc.done); got != tc.want {
			t.Errorf("label %q, verdict done %v, working %v: decision %d, want %d", tc.label, tc.done, tc.working, got, tc.want)
		}
	}
	if got := decideResume(terminal{}, false); got != resumeNotInterrupted {
		t.Errorf("sub-agent without labels: decision %d, want %d", got, resumeNotInterrupted)
	}
}

func TestContinuationUnderway(t *testing.T) {
	for label, want := range map[string]bool{"": false, "interrupting": false, "ready": false, "resuming": true, "submitted": false, "true": false} {
		if got := continuationUnderway(terminal{Labels: map[string]string{labelInterrupted: label}}); got != want {
			t.Errorf("label %q: underway %v, want %v", label, got, want)
		}
	}
}
