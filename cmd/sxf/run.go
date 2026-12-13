package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func runCommand(ctx context.Context, inv invocation, hc hcClient, out *terminalOutput, pause func(context.Context, time.Duration) error) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	lock, err := lockWorkItem(root, inv)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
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
	run, err := prepareRun(ctx, root, inv, out)
	if err != nil {
		return stoppedBeforeAgents(ctx, inv.Issue, err)
	}
	run.Kind = inv.Kind
	run.Executable = executable
	run.EnvNames = envNames
	if err := checkSkills(run.Worktree, phases); err != nil {
		return err
	}
	out.say("run #%s: branch %s, worktree %s, base ref %s", inv.Issue, run.Branch, run.Worktree, run.BaseRef)
	if len(run.EnvNames) > 0 {
		out.say("run #%s: env.md passes %s", inv.Issue, strings.Join(run.EnvNames, ", "))
	}
	for _, p := range phases {
		settings := []string{"skill=" + p.Skill, labelLead + "=" + p.Lead.Name + ":" + p.Lead.Effort}
		for _, r := range p.Roles {
			settings = append(settings, r.Name+"="+r.Model.Name+":"+r.Model.Effort)
		}
		out.say("phase %s: %s", p.Name, strings.Join(settings, ", "))
	}
	supervisor := newPhaseSupervisor(hc, out, pause)
	lead := ""
	if inv.Resume && inv.Phase == "" {
		start, lead, err = supervisor.resumePoint(ctx, run, phases)
		if err != nil {
			if _, incomplete := errors.AsType[*resumeReport](err); incomplete {
				return err
			}
			return stoppedBeforeAgents(ctx, inv.Issue, unnamedPhase(err, config))
		}
	}
	for _, p := range phases[start:] {
		if err := supervisor.runPhase(ctx, run, p, lead); err != nil {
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
	out.say("run #%s: done in %s. PR: %s", inv.Issue, time.Since(started).Truncate(time.Second), url)
	return nil
}

func stoppedBeforeAgents(ctx context.Context, issue string, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("run #%s: stopped before an agent started", issue)
	}
	return err
}

type noPhaseError struct{ name string }

func (e *noPhaseError) Error() string { return fmt.Sprintf("no phase is named %q", e.name) }

func unnamedPhase(err error, config string) error {
	if missing, ok := errors.AsType[*noPhaseError](err); ok {
		return fmt.Errorf("no phase is named %q in %s", missing.name, config)
	}
	return err
}

func phaseIndex(phases []phase, name string) (int, error) {
	i := slices.IndexFunc(phases, func(p phase) bool { return p.Name == name })
	if i < 0 {
		return 0, &noPhaseError{name}
	}
	return i, nil
}
