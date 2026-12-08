package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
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

type streamEvent struct{ stream, text string }

type eventWriter struct {
	stream string
	events chan streamEvent
}

func (w eventWriter) Write(p []byte) (int, error) {
	w.events <- streamEvent{w.stream, string(p)}
	return len(p), nil
}

type spinnerTest struct {
	t      *testing.T
	events chan streamEvent
	ticks  chan time.Time
	out    *terminalOutput
	start  time.Time
}

func newSpinnerTest(t *testing.T, terminal bool) *spinnerTest {
	start := time.Date(2026, time.December, 6, 9, 8, 7, 0, time.UTC)
	s := &spinnerTest{t: t, events: make(chan streamEvent, 64), ticks: make(chan time.Time), start: start}
	s.out = newOutput(eventWriter{"stdout", s.events}, eventWriter{"stderr", s.events}, func() time.Time { return start })
	s.out.terminal = terminal
	s.out.ticks = func() (<-chan time.Time, func()) { return s.ticks, func() {} }
	return s
}

func (s *spinnerTest) tick(after time.Duration) {
	s.ticks <- s.start.Add(after)
}

func (s *spinnerTest) expect(want ...streamEvent) {
	s.t.Helper()
	for _, w := range want {
		select {
		case got := <-s.events:
			if got != w {
				s.t.Fatalf("got %q, want %q", got, w)
			}
		case <-s.t.Context().Done():
			s.t.Fatalf("no event, want %q", w)
		}
	}
}

func (s *spinnerTest) expectNone() {
	s.t.Helper()
	select {
	case got := <-s.events:
		s.t.Fatalf("unexpected event %q", got)
	default:
	}
}

func draw(text string) streamEvent { return streamEvent{"stdout", "\r" + text} }

func clearWidth(width int) streamEvent {
	return streamEvent{"stdout", "\r" + strings.Repeat(" ", width+2) + "\r"}
}

func TestSpinner(t *testing.T) {
	s := newSpinnerTest(t, true)
	stop := s.out.spin(t.Context(), "implement", s.start)
	s.expect(draw("| phase implement 0s"))
	s.tick(time.Second)
	s.expect(draw("/ phase implement 1s"))
	s.tick(59 * time.Second)
	s.expect(draw("- phase implement 59s"))
	s.tick(12*time.Minute + 4*time.Second + 600*time.Millisecond)
	s.expect(draw(`\ phase implement 12m4s`))
	s.tick(2 * time.Hour)
	s.expect(draw("| phase implement 2h0m0s"))
	width := len("| phase implement 2h0m0s")

	s.out.say("first\nsecond")
	s.expect(clearWidth(width),
		streamEvent{"stdout", "09:08:07 first\n"},
		streamEvent{"stdout", "09:08:07 second\n"},
		draw("| phase implement 2h0m0s"))
	s.out.reportError(errors.New("failed"))
	s.expect(clearWidth(width), streamEvent{"stderr", "09:08:07 failed\n"}, draw("| phase implement 2h0m0s"))

	stop()
	s.expect(clearWidth(width))
	stop()
	s.out.say("after")
	s.expect(streamEvent{"stdout", "09:08:07 after\n"})
	s.expectNone()
}

func TestSpinnerStopsAtCtrlC(t *testing.T) {
	s := newSpinnerTest(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	stop := s.out.spin(ctx, "review", s.start)
	s.expect(draw("| phase review 0s"))
	cancel()
	s.expect(clearWidth(len("| phase review 0s")))
	stop()
	s.out.say("notice")
	s.expect(streamEvent{"stdout", "09:08:07 notice\n"})
	s.expectNone()
}

func TestNoSpinnerOutsideTerminal(t *testing.T) {
	s := newSpinnerTest(t, false)
	stop := s.out.spin(t.Context(), "implement", s.start)
	s.out.say("line")
	select {
	case s.ticks <- s.start.Add(time.Second):
		t.Fatal("the spinner reads ticks outside a terminal")
	default:
	}
	stop()
	s.expect(streamEvent{"stdout", "09:08:07 line\n"})
	s.expectNone()
}

func TestSpinnerAllowed(t *testing.T) {
	for _, tc := range []struct {
		terminal bool
		term     string
		want     bool
	}{
		{true, "xterm-256color", true},
		{true, "", true},
		{true, "dumb", false},
		{false, "xterm-256color", false},
	} {
		if got := spinnerAllowed(tc.terminal, tc.term); got != tc.want {
			t.Errorf("spinnerAllowed(%v, %q) = %v", tc.terminal, tc.term, got)
		}
	}
}

func TestDevNullIsNotATerminal(t *testing.T) {
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = devNull.Close() }()
	if isTerminal(devNull) {
		t.Error("/dev/null is a terminal")
	}
	pty, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = pty.Close() }()
	follower := openPTYFollower(t, pty)
	defer func() { _ = follower.Close() }()
	if !isTerminal(follower) {
		t.Error("a pseudo terminal is not a terminal")
	}
}
