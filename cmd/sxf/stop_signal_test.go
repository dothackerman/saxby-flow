package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	stopHelperEnv     = "SXF_STOP_SIGNAL_HELPER"
	startedPlainly    = "plainly"
	startedWithNohup  = "with nohup"
	waitingForVerdict = "helper: waiting for the phase verdict"
	interruptingAgent = "helper: interrupting the sub-agent"
	stillRunning      = "helper: still running"
)

func TestStopSignalHelper(t *testing.T) {
	if os.Getenv(stopHelperEnv) == "" {
		t.Skip("runs only as the sxf process of the stop signal tests")
	}
	t.Setenv("HC_TERMINAL_ID", "")
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1", status: "working"})
	hc.add(fakeTerm{address: "a", parent: "t1", status: "working"})
	out := newTerminalOutput(time.Now)
	ctx, stop := untilStopped(t.Context())
	defer stop()
	input := bufio.NewScanner(os.Stdin)
	hc.onCall(func(call string) {
		switch call {
		case "hc wait t1 --timeout 120 --json":
			out.plain(waitingForVerdict)
			if os.Getenv(stopHelperEnv) == startedWithNohup {
				input.Scan()
				if ctx.Err() == nil {
					out.plain(stillRunning)
				}
			}
			<-ctx.Done()
		case "hc interrupt a":
			out.plain(interruptingAgent)
			input.Scan()
		}
	})
	run := runInfo{Kind: "ticket", Issue: "7", Worktree: t.TempDir()}
	out.reportError(hc.supervisor(out).runPhase(ctx, run, phase{Name: "implement"}, "t1"))
	out.plain("sub-agent a is marked " + hc.term("a").labels["interrupted"])
}

type sxfProcess struct {
	t      *testing.T
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  *bufio.Scanner
	output strings.Builder
}

func startSxf(t *testing.T, how string) *sxfProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	argv := []string{os.Args[0], "-test.run=^TestStopSignalHelper$"}
	if how == startedWithNohup {
		argv = append([]string{"nohup"}, argv...)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), stopHelperEnv+"="+how)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return &sxfProcess{t: t, cmd: cmd, stdin: stdin, lines: bufio.NewScanner(stdout)}
}

func (p *sxfProcess) await(line string) {
	p.t.Helper()
	for p.lines.Scan() {
		p.output.WriteString(p.lines.Text() + "\n")
		if p.lines.Text() == line {
			return
		}
	}
	p.t.Fatalf("sxf ended before %q:\n%s", line, p.output.String())
}

func (p *sxfProcess) signal(sig syscall.Signal) {
	p.t.Helper()
	if err := p.cmd.Process.Signal(sig); err != nil {
		p.t.Fatal(err)
	}
}

func (p *sxfProcess) finish() {
	p.t.Helper()
	if err := p.stdin.Close(); err != nil {
		p.t.Fatal(err)
	}
	for p.lines.Scan() {
		p.output.WriteString(p.lines.Text() + "\n")
	}
	if err := p.cmd.Wait(); err != nil {
		p.t.Fatalf("%v:\n%s", err, p.output.String())
	}
}

func (p *sxfProcess) stoppedLikeCtrlC() {
	p.t.Helper()
	for _, want := range []string{
		"phase implement: Ctrl-C received. Interrupting the lead agent and its sub-agents.",
		"run #7: stopped in phase implement. The agents are interrupted and stay open in herdr.",
		"Continue the run: ./sxf ticket 7 --resume",
		"sub-agent a is marked ready",
	} {
		if !strings.Contains(p.output.String(), want) {
			p.t.Errorf("missing %q in:\n%s", want, p.output.String())
		}
	}
}

func TestStopSignalsStopLikeCtrlC(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			sxf := startSxf(t, startedPlainly)
			sxf.await(waitingForVerdict)
			sxf.signal(sig)
			sxf.finish()
			sxf.stoppedLikeCtrlC()
		})
	}
}

func TestRepeatedStopSignalDoesNotCutTheStopShort(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			sxf := startSxf(t, startedPlainly)
			sxf.await(waitingForVerdict)
			sxf.signal(syscall.SIGHUP)
			sxf.await(interruptingAgent)
			sxf.signal(sig)
			time.Sleep(200 * time.Millisecond)
			sxf.finish()
			sxf.stoppedLikeCtrlC()
		})
	}
}

func TestSecondCtrlCStopsAtOnce(t *testing.T) {
	t.Parallel()
	sxf := startSxf(t, startedPlainly)
	sxf.await(waitingForVerdict)
	sxf.signal(syscall.SIGTERM)
	sxf.await(interruptingAgent)
	sxf.signal(syscall.SIGINT)
	err := sxf.cmd.Wait()
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok || exit.String() != "signal: "+syscall.SIGINT.String() {
		t.Fatalf("second Ctrl-C: %v", err)
	}
}

func TestHangupStaysIgnoredUnderNohup(t *testing.T) {
	t.Parallel()
	sxf := startSxf(t, startedWithNohup)
	sxf.await(waitingForVerdict)
	sxf.signal(syscall.SIGHUP)
	time.Sleep(200 * time.Millisecond)
	if _, err := io.WriteString(sxf.stdin, "\n"); err != nil {
		t.Fatal(err)
	}
	sxf.await(stillRunning)
	sxf.signal(syscall.SIGTERM)
	sxf.finish()
	sxf.stoppedLikeCtrlC()
}
