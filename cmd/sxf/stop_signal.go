package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

func untilStopped(parent context.Context) (context.Context, context.CancelFunc) {
	signalled, stop := signal.NotifyContext(parent, stopSignals()...)
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	context.AfterFunc(signalled, func() {
		signal.Reset(os.Interrupt)
		cancel()
	})
	return ctx, stop
}

func stopSignals() []os.Signal {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	return signals
}
