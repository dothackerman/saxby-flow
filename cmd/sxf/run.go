package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

func (inv invocation) startCommand(kind string) string {
	args := []string{"sxf", kind, inv.Issue}
	if inv.Adopt {
		args = append(args, "--adopt")
	}
	if inv.Phase != "" {
		args = append(args, "--resume", inv.Phase)
	}
	return shellCommand(args)
}

func (inv invocation) checkIssueRelationships(relationships issueRelationships, out *terminalOutput) error {
	parent := relationships.parent
	switch {
	case inv.Kind == "ticket" && relationships.hasSubIssues:
		return fmt.Errorf("issue #%s has sub-issues. Use %s", inv.Issue, inv.startCommand("spec"))
	case inv.Kind == "spec" && !relationships.hasSubIssues:
		return fmt.Errorf("issue #%s has no sub-issues. Use %s", inv.Issue, inv.startCommand("ticket"))
	case inv.Kind == "ticket" && parent != nil:
		out.plainError(fmt.Errorf("WARNING: issue #%s has parent issue #%d (%s). This ticket will run individually", inv.Issue, parent.Number, parent.URL))
	}
	return nil
}

func runCommand(ctx context.Context, inv invocation, hc hcClient, out *terminalOutput, pause func(context.Context, time.Duration) error) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	lock := selectedRunLock
	selectedRunLock = nil
	if inheritedLockFD != 0 {
		fd := inheritedLockFD
		inheritedLockFD = 0
		defer func() { _ = syscall.Close(fd) }()
	} else if lock == nil {
		lock, err = lockWorkItem(root, inv)
		if err != nil {
			return err
		}
	}
	if lock != nil {
		defer func() { _ = lock.Close() }()
	}
	record, err := loadRunRecord(root, inv)
	if err != nil {
		return err
	}
	if record != nil && !record.Completed && !inv.Resume {
		return fmt.Errorf("unfinished run for %s #%s; continue with --resume or restart a phase with --resume <phase>", inv.Kind, inv.Issue)
	}
	if record == nil && inv.Resume && inv.Phase == "" {
		return fmt.Errorf("no local run record for %s #%s; choose a phase with --resume <phase> on another machine", inv.Kind, inv.Issue)
	}
	recordedResume := inv.Resume && record != nil
	if recordedResume && record.Version != version {
		return fmt.Errorf("run requires sxf version %s; this executable is %s", record.Version, version)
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
	var scope accessScope
	if recordedResume {
		scope = record.accessScope()
	} else {
		scope, err = readAccessScope(filepath.Dir(config), out)
		if err != nil {
			return err
		}
	}
	started := time.Now()
	target, err := readRunTarget(ctx, root, inv, recordedResume, out)
	if err != nil {
		return stoppedBeforeAgents(ctx, inv.Issue, err)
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
	run, err := target.prepareRun(ctx, inv, out)
	if err != nil {
		return stoppedBeforeAgents(ctx, inv.Issue, err)
	}
	run.Kind = inv.Kind
	run.Executable = executable
	run.EnvNames = scope.names
	run.AccessFolders = scope.folders
	if record == nil {
		terms, err := hc.listAll(ctx, map[string]string{labelIssue: inv.Issue})
		if err != nil {
			return err
		}
		for _, term := range terms {
			if !term.liveOrLost() {
				continue
			}
			agent, err := hc.get(ctx, term.Address)
			if err != nil {
				return err
			}
			if agent.Labels["sxf-checkout"] == root && agent.Labels["sxf-kind"] == inv.Kind || agent.Labels["sxf-checkout"] == "" && term.Cwd == run.Worktree {
				return fmt.Errorf("local run record is missing, but agents for %s #%s remain in %s; inspect them before recovery", inv.Kind, inv.Issue, term.Cwd)
			}
		}
	}
	if recordedResume {
		if run.Branch != record.Branch {
			return fmt.Errorf("run branch %s differs from recorded branch %s", run.Branch, record.Branch)
		}
		run.EnvNames = record.EnvNames
		run.Worktrees = record.WritableFolders[0]
		if inv.Phase == "" {
			i, err := phaseIndex(phases, record.Phase.Name)
			if err != nil {
				return fmt.Errorf("%w; restore the phase in the workflow or restart an available phase with --resume <phase>", unnamedPhase(err, config))
			}
			phases[i] = record.Phase
		}
	}
	if err := checkSkills(run.Worktree, phases); err != nil {
		return err
	}
	out.say("run #%s: branch %s, worktree %s, base ref %s", inv.Issue, run.Branch, run.Worktree, run.BaseRef)
	if len(run.EnvNames) > 0 {
		out.say("run #%s: environment passes %s", inv.Issue, strings.Join(run.EnvNames, ", "))
	}
	out.say("run #%s: writable folders %s", inv.Issue, strings.Join(append([]string{run.GitDir, run.Worktrees}, run.AccessFolders...), ", "))
	for _, p := range phases {
		settings := []string{"skill=" + p.Skill, labelLead + "=" + p.Lead.Name + ":" + p.Lead.Effort}
		for _, r := range p.Roles {
			settings = append(settings, r.Name+"="+r.Model.Name+":"+r.Model.Effort)
		}
		out.say("phase %s: %s", p.Name, strings.Join(settings, ", "))
	}
	supervisor := newPhaseSupervisor(hc, out, pause)
	if record == nil || !inv.Resume {
		id, err := newIdentity()
		if err != nil {
			return err
		}
		record = &runRecord{Schema: 1, Checkout: root, Kind: inv.Kind, Issue: inv.Issue, Branch: run.Branch, RunID: id, Version: version, EnvNames: scope.names, WritableFolders: append([]string{run.Worktrees}, scope.folders...)}
	}
	run.RunID, run.Attempt, run.RecordedPhase = record.RunID, record.Attempt, record.Phase.Name
	supervisor.beforeLaunch = func(p phase, labels map[string]string) error {
		attempt, err := newIdentity()
		if err != nil {
			return err
		}
		record.Phase, record.Attempt, record.Completed = p, attempt, false
		if err := saveRunRecord(root, inv, record); err != nil {
			return err
		}
		labels[labelRunID], labels[labelAttempt] = record.RunID, attempt
		labels["sxf-checkout"], labels["sxf-kind"] = root, inv.Kind
		return nil
	}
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
	record.Completed = true
	if err := saveRunRecord(root, inv, record); err != nil {
		return err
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
