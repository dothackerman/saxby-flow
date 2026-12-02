package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
)

var version = "0.1.0"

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
	return runCommand(ctx, args)
}
