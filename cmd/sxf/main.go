package main

import (
	"context"
	"errors"
	"os"
	"strconv"
	"time"
)

var version = "dev"

func main() {
	out := newTerminalOutput(time.Now)
	if err := selectRelease(os.Args[1:]); err != nil {
		out.plainError(err)
		os.Exit(1)
	}
	if handled, err := runAgentCommand(os.Args[1:], newHCClient(), out); handled {
		if err != nil {
			out.plainError(err)
			os.Exit(1)
		}
		return
	}
	ctx, stop := untilStopped(context.Background())
	err := dispatch(ctx, os.Args[1:], out)
	stop()
	if err != nil {
		out.reportError(err)
		os.Exit(1)
	}
}

func dispatch(ctx context.Context, args []string, out *terminalOutput) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		out.plain("usage: sxf ticket|spec <number> [--adopt] [--resume [<phase>]] | sxf install [--upgrade] | sxf --version")
		return nil
	}
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		out.plain(version)
		return nil
	}
	if len(args) > 0 && args[0] == "install" {
		yes, noInput := false, false
		for _, arg := range args[1:] {
			switch arg {
			case "--upgrade":
			case "--yes":
				yes = true
			case "--no-input":
				noInput = true
			default:
				return errors.New("usage: sxf install [--upgrade] [--yes | --no-input]")
			}
		}
		if yes && noInput {
			return errors.New("--yes and --no-input cannot be combined")
		}
		dir, err := os.Getwd()
		if err != nil {
			return err
		}
		if err := install(ctx, dir); err != nil {
			return err
		}
		if err := installDevTools(ctx, dir, yes, noInput, out); err != nil {
			return err
		}
		out.plain("git add .sxf/.gitignore .sxf/version .sxf/config .agents/skills/sxf-* .claude/skills/sxf-*\n" +
			"Review git status and stage the removal of the old sxf launcher and .sxf/config/env.md if tracked.\n" +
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
	usage := errors.New("usage: sxf ticket|spec <number> [--adopt] [--resume [<phase>]] | sxf install [--upgrade] | sxf --version")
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
