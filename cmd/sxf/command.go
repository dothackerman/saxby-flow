package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	waitDelay      = 3 * time.Second
	interruptGrace = time.Second
)

func command(ctx context.Context, dir, program string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.WaitDelay = waitDelay
	return output(ctx, cmd)
}

func herdrCommand(ctx context.Context, dir, program string, args ...string) (string, error) {
	return herdrCommandEnv(ctx, dir, nil, program, args...)
}

func herdrCommandEnv(ctx context.Context, dir string, env []string, program string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	return output(ctx, cmd)
}

func output(ctx context.Context, cmd *exec.Cmd) (string, error) {
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	exit, failed := errors.AsType[*exec.ExitError](err)
	if failed && killedByStopSignal(exit) {
		select {
		case <-ctx.Done():
		case <-time.After(interruptGrace):
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if failed && len(exit.Stderr) > 0 {
		err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
	}
	return strings.TrimSpace(string(out)), fmt.Errorf("%s %s: %w", cmd.Args[0], cmd.Args[1], err)
}

func killedByStopSignal(exit *exec.ExitError) bool {
	status, ok := exit.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && slices.Contains(stopSignals(), os.Signal(status.Signal()))
}
