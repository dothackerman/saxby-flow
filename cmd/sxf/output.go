package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const spinnerFrames = `|/-\`

type terminalOutput struct {
	stdout   io.Writer
	stderr   io.Writer
	now      func() time.Time
	terminal bool
	ticks    func() (<-chan time.Time, func())
	mu       sync.Mutex
	spinner  string
	shown    bool
	widest   int
}

func newOutput(stdout, stderr io.Writer, now func() time.Time) *terminalOutput {
	return &terminalOutput{stdout: stdout, stderr: stderr, now: now, ticks: everySecond}
}

func newTerminalOutput(now func() time.Time) *terminalOutput {
	out := newOutput(os.Stdout, os.Stderr, now)
	out.terminal = spinnerAllowed(isTerminal(os.Stdout), os.Getenv("TERM"))
	return out
}

func everySecond() (<-chan time.Time, func()) {
	ticker := time.NewTicker(time.Second)
	return ticker.C, ticker.Stop
}

func spinnerAllowed(stdoutIsTerminal bool, term string) bool {
	return stdoutIsTerminal && term != "dumb"
}

func isTerminal(f *os.File) bool {
	var settings syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), readTermiosRequest, uintptr(unsafe.Pointer(&settings)))
	return errno == 0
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

func (o *terminalOutput) shareErrors(cmd *exec.Cmd) {
	cmd.Stderr = o.stderr
}

func (o *terminalOutput) plain(message string) {
	o.writeLines(o.stdout, message, false)
}

func (o *terminalOutput) writeLines(w io.Writer, message string, stamped bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.clearSpinner()
	for line := range strings.SplitSeq(message, "\n") {
		if stamped {
			line = o.now().Format("15:04:05") + " " + line
		}
		_, _ = io.WriteString(w, line+"\n")
	}
	if o.spinner != "" {
		o.drawSpinner(o.spinner)
	}
}

func (o *terminalOutput) spin(ctx context.Context, phase string, started time.Time) (stop func()) {
	if !o.terminal {
		return func() {}
	}
	frame := 0
	text := func(at time.Time) string {
		return fmt.Sprintf("%c phase %s %s", spinnerFrames[frame%len(spinnerFrames)], phase, at.Sub(started).Truncate(time.Second))
	}
	o.mu.Lock()
	o.drawSpinner(text(started))
	o.mu.Unlock()
	ticks, stopTicks := o.ticks()
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		defer stopTicks()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				o.endSpinner()
				return
			case at := <-ticks:
				if ctx.Err() != nil {
					o.endSpinner()
					return
				}
				frame++
				o.mu.Lock()
				o.drawSpinner(text(at))
				o.mu.Unlock()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			<-exited
			o.endSpinner()
		})
	}
}

func (o *terminalOutput) endSpinner() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.clearSpinner()
	o.spinner = ""
}

func (o *terminalOutput) drawSpinner(text string) {
	o.spinner = text
	o.shown = true
	o.widest = max(o.widest, len(text))
	_, _ = io.WriteString(o.stdout, "\r"+text)
}

func (o *terminalOutput) clearSpinner() {
	if !o.shown {
		return
	}
	o.shown = false
	_, _ = io.WriteString(o.stdout, "\r"+strings.Repeat(" ", o.widest+2)+"\r")
}

func writePrompt(tty *os.File, prompt string) error {
	_, err := io.WriteString(tty, prompt)
	return err
}
