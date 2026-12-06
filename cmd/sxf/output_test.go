package main

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"
)

func discardOutput() *terminalOutput {
	return newOutput(io.Discard, io.Discard, time.Now)
}

func TestOutput(t *testing.T) {
	var stdout, stderr bytes.Buffer
	now := func() time.Time { return time.Date(2026, time.December, 6, 9, 8, 7, 0, time.UTC) }
	out := newOutput(&stdout, &stderr, now)

	out.say("run #%d", 21)
	out.reportError(errors.New("run failed"))
	out.say("first\nsecond")
	out.plain("plain\ntext")

	if got, want := stdout.String(), "09:08:07 run #21\n09:08:07 first\n09:08:07 second\nplain\ntext\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if got, want := stderr.String(), "09:08:07 run failed\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}
