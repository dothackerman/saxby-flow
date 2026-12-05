package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop)
	err := dispatch(ctx, os.Args[1:])
	stop()
	if err != nil {
		logLines(os.Stderr, err.Error())
		os.Exit(1)
	}
}

func dispatch(ctx context.Context, args []string) error {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Println(version)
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
		fmt.Println("git add sxf .sxf/.gitignore .sxf/config .agents/skills/sxf-* .claude/skills/sxf-*")
		fmt.Println("git commit -m 'Install saxby-flow'")
		fmt.Println("git push")
		return nil
	}
	inv, err := parseArgs(args)
	if err != nil {
		return err
	}
	return runCommand(ctx, inv, herdr{exec: herdrCommand, pause: sleep})
}

type invocation struct {
	Kind, Issue string
	Resume      bool
	Phase       string
}

func parseArgs(args []string) (invocation, error) {
	usage := errors.New("usage: sxf ticket|spec <number> [--resume [<phase>]] | sxf install | sxf --version")
	if len(args) < 2 || len(args) > 4 || (args[0] != "ticket" && args[0] != "spec") {
		return invocation{}, usage
	}
	number, err := strconv.ParseUint(args[1], 10, 64)
	if err != nil || number == 0 {
		return invocation{}, usage
	}
	inv := invocation{Kind: args[0], Issue: strconv.FormatUint(number, 10)}
	if len(args) > 2 {
		if args[2] != "--resume" {
			return invocation{}, usage
		}
		inv.Resume = true
	}
	if len(args) == 4 {
		if args[3] == "" {
			return invocation{}, usage
		}
		inv.Phase = args[3]
	}
	return inv, nil
}
