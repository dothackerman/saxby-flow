package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strconv"
	"time"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "agent-env" {
		out := newTerminalOutput(time.Now)
		if err := execAgent(os.Args[2:], newHCClient(), out); err != nil {
			out.plainError(err)
			os.Exit(1)
		}
		return
	}
	out := newTerminalOutput(time.Now)
	if len(os.Args) > 1 && os.Args[1] == codexWatcherCommand {
		if err := watchCodex(context.Background(), os.Args[2:], newHCClient(), out); err != nil {
			out.plainError(err)
			os.Exit(1)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop)
	err := dispatch(ctx, os.Args[1:], out)
	stop()
	if err != nil {
		out.reportError(err)
		os.Exit(1)
	}
}

func dispatch(ctx context.Context, args []string, out *terminalOutput) error {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		out.plain(version)
		return nil
	}
	if len(args) == 1 && args[0] == "install" {
		dir, err := os.Getwd()
		if err != nil {
			return err
		}
		if err := install(ctx, dir); err != nil {
			return err
		}
		out.plain("git add sxf .sxf/.gitignore .sxf/config .agents/skills/sxf-* .claude/skills/sxf-*\n" +
			"git commit -m 'Install saxby-flow'\n" +
			"git push")
		return nil
	}
	inv, err := parseArgs(args)
	if err != nil {
		return err
	}
	return runCommand(ctx, inv, newHCClient(), out, sleep)
}

type invocation struct {
	Kind, Issue   string
	Adopt, Resume bool
	Phase         string
}

func parseArgs(args []string) (invocation, error) {
	usage := errors.New("usage: sxf ticket|spec <number> [--adopt] [--resume [<phase>]] | sxf install | sxf --version")
	if len(args) < 2 || (args[0] != "ticket" && args[0] != "spec") {
		return invocation{}, usage
	}
	number, err := strconv.ParseUint(args[1], 10, 64)
	if err != nil || number == 0 {
		return invocation{}, usage
	}
	inv := invocation{Kind: args[0], Issue: strconv.FormatUint(number, 10)}
	rest := args[2:]
	if len(rest) > 0 && rest[0] == "--adopt" {
		inv.Adopt, rest = true, rest[1:]
	}
	if len(rest) > 2 || (len(rest) > 0 && rest[0] != "--resume") || (len(rest) == 2 && rest[1] == "") {
		return invocation{}, usage
	}
	inv.Resume = len(rest) > 0
	if len(rest) == 2 {
		inv.Phase = rest[1]
	}
	return inv, nil
}
