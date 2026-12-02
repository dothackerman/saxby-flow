package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func logLines(w io.Writer, message string) {
	for line := range strings.SplitSeq(message, "\n") {
		_, _ = fmt.Fprintf(w, "%s %s\n", time.Now().Format("15:04:05"), line)
	}
}

func say(format string, args ...any) { logLines(os.Stdout, fmt.Sprintf(format, args...)) }

func runCommand(ctx context.Context, inv invocation) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	config := filepath.Join(root, ".sxf/config", inv.Kind+".md")
	source, err := os.ReadFile(config)
	if err != nil {
		return err
	}
	phases, err := parseConfig(string(source))
	if err != nil {
		return fmt.Errorf("%s:\n%w", config, err)
	}
	start := 0
	if inv.Phase != "" {
		start, err = phaseIndex(phases, inv.Phase)
		if err != nil {
			return unnamedPhase(err, config)
		}
	}
	started := time.Now()
	run, err := prepareRun(ctx, root, inv.Issue)
	if err != nil {
		return err
	}
	if err := checkSkills(run.Worktree, phases); err != nil {
		return err
	}
	say("run #%s: branch %s, worktree %s, base ref %s", inv.Issue, run.Branch, run.Worktree, run.BaseRef)
	for _, p := range phases {
		settings := []string{"skill=" + p.Skill, "lead=" + p.Lead.Name + ":" + p.Lead.Effort}
		for _, r := range p.Roles {
			settings = append(settings, r.Name+"="+r.Model.Name+":"+r.Model.Effort)
		}
		say("phase %s: %s", p.Name, strings.Join(settings, ", "))
	}
	h := herdr{exec: command, pause: sleep}
	lead := ""
	if inv.Resume && inv.Phase == "" {
		start, lead, err = h.resumePoint(ctx, run, phases)
		if err != nil {
			return unnamedPhase(err, config)
		}
	}
	for _, p := range phases[start:] {
		if err := h.runPhase(ctx, run, p, lead); err != nil {
			return err
		}
		lead = ""
	}
	url, err := run.Repo.gh(ctx, "pr", "view", run.Branch, "--json", "url", "-q", ".url")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		url = "none found for branch " + run.Branch
	}
	say("run #%s: done in %s. PR: %s", inv.Issue, time.Since(started).Truncate(time.Second), url)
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
