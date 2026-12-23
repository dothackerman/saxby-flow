package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"
)

var version = "dev"

const (
	installUsage   = "sxf install [--upgrade] [--yes | --no-input]"
	configureUsage = "sxf configure [--yes | --no-input]"
	cliUsage       = "usage: sxf ticket|spec <number> [--adopt] [--resume [<phase> [--refresh-access]]] | " + installUsage + " | " + configureUsage + " | sxf --version"
)

func main() {
	out := newTerminalOutput(time.Now)
	selected, err := selectRelease(os.Args[1:])
	if err != nil {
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
	err = dispatch(ctx, os.Args[1:], out, selected)
	stop()
	if err != nil {
		out.reportError(err)
		os.Exit(1)
	}
}

func dispatch(ctx context.Context, args []string, out *terminalOutput, selected string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		out.plain(cliUsage)
		return nil
	}
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		out.plain(version)
		return nil
	}
	if len(args) > 0 && (args[0] == "install" || args[0] == "configure") {
		configuring := args[0] == "configure"
		commandUsage := installUsage
		if configuring {
			commandUsage = configureUsage
			if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
				out.plain("usage: " + configureUsage)
				out.plain("Discover new dev-tool folders or revisit declines for future runs in this checkout.")
				return nil
			}
		}
		yes, noInput, upgrade := false, false, false
		for _, arg := range args[1:] {
			switch arg {
			case "--upgrade":
				if configuring {
					return errors.New("usage: " + commandUsage)
				}
				upgrade = true
			case "--yes":
				yes = true
			case "--no-input":
				noInput = true
			default:
				return errors.New("usage: " + commandUsage)
			}
		}
		if yes && noInput {
			return errors.New("--yes and --no-input cannot be combined")
		}
		dir, err := os.Getwd()
		if err != nil {
			return err
		}
		if configuring {
			if err := checkCheckoutMigration(dir); err != nil {
				return err
			}
			if err := checkConfigureCheckout(ctx, dir); err != nil {
				return err
			}
		} else if err := installCheckout(ctx, dir, args, upgrade, out); err != nil {
			return err
		}
		if err := configureDevTools(ctx, dir, yes, noInput, configuring, out); err != nil {
			incomplete := fmt.Errorf("optional dev-tool configuration is incomplete\n%w\nAfter fixing the problems above, run sxf configure from the repository root", err)
			if configuring {
				return incomplete
			}
			out.plain("Repository installation succeeded.")
			out.plainError(incomplete)
		}
		return nil
	}
	inv, err := parseArgs(args)
	if err != nil {
		return err
	}
	return runCommand(ctx, inv, newHCClient(), out, sleep, selected)
}

type invocation struct {
	Kind, Issue                  string
	Adopt, Resume, RefreshAccess bool
	Phase                        string
}

func parseArgs(args []string) (invocation, error) {
	usage := errors.New(cliUsage)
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
	if len(rest) > 0 && rest[len(rest)-1] == "--refresh-access" {
		inv.RefreshAccess, rest = true, rest[:len(rest)-1]
	}
	if len(rest) > 2 || (len(rest) > 0 && rest[0] != "--resume") || (len(rest) == 2 && rest[1] == "") {
		return invocation{}, usage
	}
	inv.Resume = len(rest) > 0
	if len(rest) == 2 {
		inv.Phase = rest[1]
	}
	if inv.RefreshAccess && (inv.Phase == "" || inv.Phase == "--refresh-access") {
		return invocation{}, errors.New("--refresh-access requires --resume <phase>")
	}
	return inv, nil
}
