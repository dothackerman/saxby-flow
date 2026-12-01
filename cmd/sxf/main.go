package main

import (
	"context"
	"errors"
	"fmt"
	"os"
)

var version = "0.1.0"

func main() {
	if err := dispatch(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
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
	return errors.New("usage: sxf install | --version")
}
