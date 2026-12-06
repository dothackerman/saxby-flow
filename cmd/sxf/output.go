package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

type terminalOutput struct {
	stdout io.Writer
	stderr io.Writer
	now    func() time.Time
	mu     sync.Mutex
}

func newOutput(stdout, stderr io.Writer, now func() time.Time) *terminalOutput {
	return &terminalOutput{stdout: stdout, stderr: stderr, now: now}
}

func newTerminalOutput(now func() time.Time) *terminalOutput {
	return newOutput(os.Stdout, os.Stderr, now)
}

func (o *terminalOutput) say(format string, args ...any) {
	o.writeLines(o.stdout, fmt.Sprintf(format, args...), true)
}

func (o *terminalOutput) reportError(err error) {
	o.writeLines(o.stderr, err.Error(), true)
}

func (o *terminalOutput) plainError(err error) {
	o.writeLines(o.stderr, err.Error(), false)
}

func (o *terminalOutput) plain(message string) {
	o.writeLines(o.stdout, message, false)
}

func (o *terminalOutput) writeLines(w io.Writer, message string, stamped bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for line := range strings.SplitSeq(message, "\n") {
		if stamped {
			line = o.now().Format("15:04:05") + " " + line
		}
		_, _ = io.WriteString(w, line+"\n")
	}
}
