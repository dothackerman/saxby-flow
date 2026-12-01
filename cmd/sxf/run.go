package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	usage := errors.New("usage: sxf ticket|spec <number> | sxf install | sxf --version")
	if len(args) != 2 || (args[0] != "ticket" && args[0] != "spec") {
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
	for _, p := range phases {
		start := time.Now()
		address, err := h.start(ctx, p, run)
		if err != nil {
			return err
		}
		h.show(ctx, address)
		if parent := os.Getenv("HC_TERMINAL_ID"); parent != "" {
			_, err = h.hc(ctx, "label", parent, "issue="+issue, "phase="+p.Name, "where=#"+issue+" "+p.Name)
		}
		say("phase %s: lead agent %s. Open it with hc attach %s", p.Name, address, address)
		if err == nil {
			err = h.waitVerdict(ctx, address)
		}
		if err == nil {
			err = checkClean(ctx, run.Worktree)
		}
		if err != nil {
			return fmt.Errorf("phase %s: %w. Open it with hc attach %s", p.Name, err, address)
		}
		say("phase %s: done in %s", p.Name, time.Since(start).Truncate(time.Second))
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
