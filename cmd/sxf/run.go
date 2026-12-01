package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

func logLines(w io.Writer, message string) {
	for line := range strings.SplitSeq(message, "\n") {
		_, _ = fmt.Fprintf(w, "%s %s\n", time.Now().Format("15:04:05"), line)
	}
}

func say(format string, args ...any) { logLines(os.Stdout, fmt.Sprintf(format, args...)) }

func runCommand(ctx context.Context, args []string) error {
	usage := errors.New("usage: sxf ticket|spec <number> [--resume [<phase>]] | sxf install | sxf --version")
	if len(args) < 2 || len(args) > 4 || (len(args) > 2 && args[2] != "--resume") || (args[0] != "ticket" && args[0] != "spec") {
		return usage
	}
	number, err := strconv.ParseUint(args[1], 10, 64)
	if err != nil || number == 0 {
		return usage
	}
	issue := strconv.FormatUint(number, 10)
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	config := filepath.Join(root, ".sxf/config", args[0]+".md")
	source, err := os.ReadFile(config)
	if err != nil {
		return err
	}
	phases, err := parseConfig(string(source))
	if err != nil {
		return fmt.Errorf("%s:\n%w", config, err)
	}
	started := time.Now()
	run, err := prepareRun(ctx, root, issue)
	if err != nil {
		return err
	}
	if err := checkSkills(run.Worktree, phases); err != nil {
		return err
	}
	say("run #%s: branch %s, worktree %s, base ref %s", issue, run.Branch, run.Worktree, run.BaseRef)
	for _, p := range phases {
		settings := []string{"skill=" + p.Skill, "lead=" + p.Lead.Name + ":" + p.Lead.Effort}
		for _, r := range p.Roles {
			settings = append(settings, r.Name+"="+r.Model.Name+":"+r.Model.Effort)
		}
		say("phase %s: %s", p.Name, strings.Join(settings, ", "))
	}
	h := herdr{exec: command, pause: sleep}
	start := 0
	var lead terminal
	if len(args) > 2 {
		var name string
		if len(args) == 4 {
			name = args[3]
		} else {
			lead, err = h.latestLead(ctx, run)
			if err != nil {
				return err
			}
			name = lead.Labels["phase"]
		}
		start = slices.IndexFunc(phases, func(p phase) bool { return p.Name == name })
		if start < 0 {
			return fmt.Errorf("no phase is named %q in %s", name, config)
		}
		if lead.Labels["verdict"] == "done" {
			if err := checkClean(ctx, run.Worktree); err != nil {
				return fmt.Errorf("phase %s: %w. Open it with hc attach %s", name, err, lead.Address)
			}
			start++
			lead = terminal{}
		}
	}
	for _, p := range phases[start:] {
		if err := h.runPhase(ctx, run, p, lead.Address); err != nil {
			return err
		}
		lead = terminal{}
	}
	url, err := run.Repo.gh(ctx, "pr", "view", run.Branch, "--json", "url", "-q", ".url")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		url = "none found for branch " + run.Branch
	}
	say("run #%s: done in %s. PR: %s", issue, time.Since(started).Truncate(time.Second), url)
	return nil
}

func checkClean(ctx context.Context, worktree string) error {
	status, err := command(ctx, worktree, "git", "status", "--porcelain")
	if err == nil && status != "" {
		return fmt.Errorf("phase said done but left uncommitted changes in %s", worktree)
	}
	return err
}

func (h herdr) runPhase(ctx context.Context, run runInfo, p phase, address string) (err error) {
	started := time.Now()
	fresh := address == ""
	if fresh {
		address, err = h.start(ctx, p, run)
		if err != nil {
			return err
		}
	}
	defer func() {
		if ctx.Err() != nil {
			say("phase %s: interrupting agents", p.Name)
			err = errors.Join(ctx.Err(), h.interruptAgents(context.WithoutCancel(ctx), address))
		}
		if err != nil {
			err = fmt.Errorf("phase %s: %w. Open it with hc attach %s", p.Name, err, address)
		}
	}()
	say("phase %s: lead agent %s. Open it with hc attach %s", p.Name, address, address)
	if fresh {
		h.show(ctx, address)
		if parent := os.Getenv("HC_TERMINAL_ID"); parent != "" {
			if _, err := h.hc(ctx, "label", parent, "issue="+run.Issue, "phase="+p.Name, "where=#"+run.Issue+" "+p.Name); err != nil {
				return err
			}
		}
	} else if err := h.continueAgents(ctx, address); err != nil {
		return err
	}
	if err := h.waitVerdict(ctx, address); err != nil {
		return err
	}
	if err := checkClean(ctx, run.Worktree); err != nil {
		return err
	}
	say("phase %s: done in %s", p.Name, time.Since(started).Truncate(time.Second))
	return nil
}
