package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type runner func(context.Context, string, string, ...string) (string, error)

var runners = []struct {
	name      string
	run       runner
	ownsGroup bool
}{
	{"plain", command, false},
	{"herdr", herdrCommand, true},
}

func readPid(t *testing.T, path string) int {
	t.Helper()
	for range 200 {
		b, err := os.ReadFile(path)
		if pid, convErr := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && convErr == nil {
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			return pid
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("no pid in " + path)
	return 0
}

func startGrandchild(ctx context.Context, t *testing.T, run runner) (<-chan error, int) {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "pid")
	done := make(chan error, 1)
	go func() {
		_, err := run(ctx, "", "sh", "-c", `sleep 300 & echo $! > "$1"; wait`, "sh", pidFile)
		done <- err
	}()
	return done, readPid(t, pidFile)
}

func gone(pid int) bool {
	for range 80 {
		if syscall.Kill(pid, 0) != nil {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

func TestRunnersProcessGroup(t *testing.T) {
	for _, tc := range runners {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tc.run(t.Context(), "", "sh", "-c", "ps -o pgid= -p $$")
			if err != nil {
				t.Fatal(err)
			}
			pgid, err := strconv.Atoi(out)
			if err != nil {
				t.Fatal(out, err)
			}
			if same := pgid == syscall.Getpgrp(); same == tc.ownsGroup {
				t.Fatalf("child group %d, test group %d, own group wanted: %v", pgid, syscall.Getpgrp(), tc.ownsGroup)
			}
		})
	}
}

func TestHerdrCommandCancelStopsGroup(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done, pid := startGrandchild(ctx, t, herdrCommand)
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(waitDelay):
		t.Fatal("did not return within the wait delay")
	}
	if elapsed := time.Since(start); elapsed > waitDelay/2 {
		t.Errorf("returned after %s: the group was not killed", elapsed)
	}
	if !gone(pid) {
		t.Fatal("grandchild still running")
	}
}

func TestCommandCancelReturnsWithGrandchildHoldingStdout(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done, _ := startGrandchild(ctx, t, command)
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(waitDelay + 2*time.Second):
		t.Fatal("did not return within the wait delay")
	}
	if elapsed := time.Since(start); elapsed < waitDelay/2 {
		t.Errorf("returned after %s, before the grandchild holding stdout could matter", elapsed)
	}
}

func TestCommandSucceedsWithGrandchildHoldingStdout(t *testing.T) {
	t.Parallel()
	for _, tc := range runners {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pidFile := filepath.Join(t.TempDir(), "pid")
			out, err := tc.run(t.Context(), "", "sh", "-c", `sleep 300 & echo $! > "$1"; echo ok`, "sh", pidFile)
			readPid(t, pidFile)
			if out != "ok" || err != nil {
				t.Fatalf("%q, %v", out, err)
			}
		})
	}
}

func TestRunnersContract(t *testing.T) {
	t.Parallel()
	for _, tc := range runners {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := tc.run(t.Context(), "", "sh", "-c", "echo out; echo problem >&2; exit 3")
			if out != "out" || !exitCode(err, 3) || !strings.Contains(err.Error(), "problem") || !strings.HasPrefix(err.Error(), "sh -c: ") {
				t.Fatalf("%q, %v", out, err)
			}
			if _, err := tc.run(t.Context(), "", "sxf-no-such-program", "x"); !errors.Is(err, exec.ErrNotFound) {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if out, err := tc.run(t.Context(), dir, "pwd"); out != dir || err != nil {
				t.Fatalf("%q, %v", out, err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := tc.run(ctx, "", "sleep", "300"); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}

func TestRunnersMapStopSignalDeathToCancellation(t *testing.T) {
	t.Parallel()
	for _, tc := range runners {
		for _, signal := range []string{"INT", "TERM", "HUP"} {
			t.Run(tc.name+" "+signal, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				time.AfterFunc(100*time.Millisecond, cancel)
				if _, err := tc.run(ctx, "", "sh", "-c", "kill -"+signal+" $$; sleep 5"); !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestRunnersKeepInterruptDeathWithoutCancellation(t *testing.T) {
	t.Parallel()
	for _, tc := range runners {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := tc.run(t.Context(), "", "sh", "-c", "kill -INT $$; sleep 5")
			if err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "signal: interrupt") {
				t.Fatal(err)
			}
		})
	}
}
