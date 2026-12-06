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

func runCommand(ctx context.Context, inv invocation, h herdr) error {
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
	envNames, err := readEnvConfig(filepath.Join(filepath.Dir(config), "env.md"))
	if err != nil {
		return err
	}
	start := 0
	if inv.Phase != "" {
		start, err = phaseIndex(phases, inv.Phase)
		if err != nil {
			return unnamedPhase(err, config)
		}
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	started := time.Now()
	run, err := prepareRun(ctx, root, inv)
	if err != nil {
		return stoppedBeforeAgents(ctx, inv.Issue, err)
	}
	run.Kind = inv.Kind
	run.Executable = executable
	run.EnvNames = envNames
	if err := checkSkills(run.Worktree, phases); err != nil {
		return err
	}
	say("run #%s: branch %s, worktree %s, base ref %s", inv.Issue, run.Branch, run.Worktree, run.BaseRef)
	if len(run.EnvNames) > 0 {
		say("run #%s: env.md passes %s", inv.Issue, strings.Join(run.EnvNames, ", "))
	}
	for _, p := range phases {
		settings := []string{"skill=" + p.Skill, "lead=" + p.Lead.Name + ":" + p.Lead.Effort}
		for _, r := range p.Roles {
			settings = append(settings, r.Name+"="+r.Model.Name+":"+r.Model.Effort)
		}
		say("phase %s: %s", p.Name, strings.Join(settings, ", "))
	}
	lead := ""
	if inv.Resume && inv.Phase == "" {
		start, lead, err = h.resumePoint(ctx, run, phases)
		if err != nil {
			return stoppedBeforeAgents(ctx, inv.Issue, unnamedPhase(err, config))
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
		return fmt.Errorf("run #%s: all phases are done. Stopped before looking up the pull request", inv.Issue)
	}
	if err != nil {
		url = "none found for branch " + run.Branch
	}
	say("run #%s: done in %s. PR: %s", inv.Issue, time.Since(started).Truncate(time.Second), url)
	return nil
}

func stoppedBeforeAgents(ctx context.Context, issue string, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("run #%s: stopped before an agent started", issue)
	}
	return err
}

func interruptNotice(phase string) string {
	return fmt.Sprintf("phase %s: Ctrl-C received. Interrupting the lead agent and its sub-agents. This takes 15 to 60 seconds. They stay open in herdr.\n"+
		"phase %[1]s: Press Ctrl-C again to stop sxf at once. Agents not yet interrupted then keep working and nothing watches them.", phase)
}

func stoppedError(run runInfo, phase, address string, interruptErr error) error {
	lines := []string{fmt.Sprintf("run #%s: stopped in phase %s. The agents are interrupted and stay open in herdr.", run.Issue, phase)}
	if interruptErr != nil {
		lines = []string{fmt.Sprintf("run #%s: stopped in phase %s, but interrupting the agents failed. Some may still be working.", run.Issue, phase), interruptErr.Error()}
	}
	lines = append(lines, "Open the lead agent: hc attach "+address, fmt.Sprintf("Continue the run: ./sxf %s %s --resume", run.Kind, run.Issue))
	return errors.New(strings.Join(lines, "\n"))
}

func checkClean(ctx context.Context, worktree string) *phaseStop {
	status, err := command(ctx, worktree, "git", "status", "--porcelain")
	if err != nil {
		return &phaseStop{reason: worktreeUnreadable, cause: err}
	}
	if status != "" {
		return &phaseStop{reason: worktreeDirty}
	}
	return nil
}

func (h herdr) runPhase(ctx context.Context, run runInfo, p phase, address string) (err error) {
	started := time.Now()
	fresh := address == ""
	if fresh {
		var stop *phaseStop
		address, stop = h.start(ctx, p, run)
		if stop != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("run #%s: stopped before the lead agent of phase %s started", run.Issue, p.Name)
			}
			return stop.report(run, p.Name, address)
		}
	}
	defer func() {
		if ctx.Err() != nil {
			say("%s", interruptNotice(p.Name))
			err = stoppedError(run, p.Name, address, h.interruptAgents(context.WithoutCancel(ctx), address))
		}
	}()
	say("phase %s: lead agent %s. Open it with hc attach %s", p.Name, address, address)
	if fresh {
		h.show(ctx, address)
		if parent := os.Getenv("HC_TERMINAL_ID"); parent != "" {
			_, _ = h.hc(ctx, "label", parent, "issue="+run.Issue, "phase="+p.Name, "where=#"+run.Issue+" "+p.Name)
		}
	} else if err := h.continueAgents(ctx, address); err != nil {
		stop := phaseStop{reason: continuationFailed, cause: err}
		if ctx.Err() == nil {
			lead, getErr := h.get(ctx, address)
			switch {
			case getErr != nil:
				stop.reason = verdictWatchFailed
			case lead.State != "live":
				stop = phaseStop{reason: leadExited}
			case lead.Status.State == "blocked":
				stop.detail = lead.humanWaitDetail()
			}
		}
		return stop.report(run, p.Name, address)
	}
	if stop := h.waitVerdict(ctx, address); stop != nil {
		return stop.report(run, p.Name, address)
	}
	if stop := checkClean(ctx, run.Worktree); stop != nil {
		return stop.report(run, p.Name, address)
	}
	say("phase %s: done in %s", p.Name, time.Since(started).Truncate(time.Second))
	return nil
}
