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

func runCommand(ctx context.Context, inv invocation, hc hcClient, out *terminalOutput, pause func(context.Context, time.Duration) error, selected string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	if selectedRunLock == nil {
		lock, err := lockWorkItem(root, inv)
		if err != nil {
			return err
		}
		defer lock.close()
	}
	records, err := loadIssueRunRecords(root, inv)
	if err != nil {
		return err
	}
	record := records.requested
	recordedResume := inv.Resume && record != nil
	if recordedResume && record.Version != version {
		return fmt.Errorf("run requires sxf version %s; this executable is %s", record.Version, version)
	}
	var dedicated bool
	var recordedCore, sharedCore *checkoutCore
	if recordedResume {
		recordedCore, sharedCore = record.HerdrCore, record.SharedCore
		dedicated = recordedCore != nil
	} else {
		dedicated, err = dedicatedCoreConfigured(root)
		if err != nil {
			return err
		}
	}
	if inv.RefreshAccess && record == nil {
		return fmt.Errorf("--refresh-access requires a local run record for %s #%s", inv.Kind, inv.Issue)
	}
	if record == nil && inv.Resume && inv.Phase == "" {
		if dedicated {
			return missingRunRecord(inv)
		}
		return records.checkAgents(ctx, hc, root, inv)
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
	if recordedResume && !inv.RefreshAccess {
		scope = record.accessScope()
	} else {
		scope, err = readAccessScope(filepath.Dir(config), out, inv.RefreshAccess)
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
			if inv.Phase == "--refresh-access" {
				return errors.New("--refresh-access requires --resume <phase>")
			}
			return unnamedPhase(err, config)
		}
	}
	var core *checkoutCore
	parentTerminal := os.Getenv("HC_TERMINAL_ID")
	releaseCore := func() {}
	if dedicated {
		core, releaseCore, err = selectCheckoutCore(ctx, root, recordedCore, scope.names, out)
		if err != nil {
			if recordedResume {
				err = fmt.Errorf("%w\nInspect the run record %s", err, recordPath(root, inv))
			}
			return stoppedBeforeAgents(ctx, inv.Issue, err)
		}
		defer releaseCore()
		hc = core.client(scope.names)
		parentTerminal = ""
	} else if sharedCore != nil {
		hc, parentTerminal = sharedCore.sharedClient()
		if err := sharedCore.verifyShared(ctx, hc); err != nil {
			return stoppedBeforeAgents(ctx, inv.Issue, fmt.Errorf("%w\nInspect the run record %s", err, recordPath(root, inv)))
		}
	}
	if err := records.checkAgents(ctx, hc, root, inv); err != nil {
		return stoppedBeforeAgents(ctx, inv.Issue, err)
	}
	if !dedicated && sharedCore == nil {
		if recordedResume {
			if err := record.verifyLegacyCore(ctx, hc, inv); err != nil {
				return stoppedBeforeAgents(ctx, inv.Issue, err)
			}
		}
		sharedCore, err = sharedRunCore(ctx, hc)
		if err != nil {
			return stoppedBeforeAgents(ctx, inv.Issue, err)
		}
		if sharedCore != nil {
			hc, parentTerminal = sharedCore.sharedClient()
		}
	}
	run, err := target.prepareRun(ctx, inv, out)
	if err != nil {
		return stoppedBeforeAgents(ctx, inv.Issue, err)
	}
	if recordedResume && record.unfinished() {
		releaseCore()
	}
	run.Kind = inv.Kind
	run.RefreshAccess = inv.RefreshAccess
	run.Executable = selected
	run.EnvNames = scope.names
	run.AccessFolders = scope.folders
	run.HerdrCore = hc.core
	run.DedicatedCore = dedicated

	if recordedResume {
		if run.Branch != record.Branch {
			return fmt.Errorf("run branch %s differs from recorded branch %s", run.Branch, record.Branch)
		}
		run.Worktrees = record.WritableFolders[0]
		if inv.Phase == "" && !record.Completed {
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
	if core != nil {
		out.say("run #%s: dedicated Herdr core %s (%s)", inv.Issue, core.Session, core.Socket)
		out.say("run #%s: inspect with %s", inv.Issue, core.command("ls", "--all"))
	}
	if len(run.EnvNames) > 0 {
		out.say("run #%s: environment passes %s", inv.Issue, strings.Join(run.EnvNames, ", "))
	} else if inv.RefreshAccess {
		out.say("run #%s: no additional environment variable names", inv.Issue)
	}
	out.say("run #%s: writable folders %s", inv.Issue, strings.Join(append([]string{run.GitDir, run.Worktrees}, run.AccessFolders...), ", "))
	for _, p := range phases {
		settings := []string{"skill=" + p.Skill, labelLead + "=" + p.Lead.String()}
		for _, r := range p.Roles {
			settings = append(settings, r.Name+"="+r.Model.String())
		}
		out.say("phase %s: %s", p.Name, strings.Join(settings, ", "))
	}
	supervisor := newPhaseSupervisor(hc, out, pause)
	supervisor.parentTerminal = parentTerminal
	var previousRunID, previousAttempt string
	if record != nil {
		previousRunID, previousAttempt = record.RunID, record.Attempt
	}
	if record == nil || !inv.Resume {
		id, err := newIdentity()
		if err != nil {
			return err
		}
		record = &runRecord{Schema: 1, Checkout: root, Kind: inv.Kind, Issue: inv.Issue, Branch: run.Branch, RunID: id, Version: version, HerdrCore: core}
	}
	record.SharedCore = sharedCore
	run.RunID, run.Attempt, run.RecordedPhase = record.RunID, record.Attempt, record.Phase.Name
	supervisor.beforeLaunch = func(p phase, labels map[string]string) error {
		attempt, err := newIdentity()
		if err != nil {
			return err
		}
		if previousAttempt != "" {
			lock, err := lockAgentPhase(run.GitDir, previousRunID, previousAttempt)
			if err != nil {
				return err
			}
			defer func() { _ = lock.Close() }()
		}
		record.Phase, record.Attempt, record.Completed = p, attempt, false
		record.EnvNames = run.EnvNames
		record.WritableFolders = append([]string{run.Worktrees}, run.AccessFolders...)
		if err := saveRunRecord(root, inv, record); err != nil {
			return err
		}
		if record.HerdrCore != nil || record.SharedCore != nil {
			if err := saveLocalJSON(recordPath(root, inv)+".active", record.RunID); err != nil {
				return err
			}
		}
		releaseCore()
		previousRunID, previousAttempt = record.RunID, attempt
		labels[labelRunID], labels[labelAttempt] = record.RunID, attempt
		labels["sxf-checkout"], labels["sxf-kind"] = root, inv.Kind
		return nil
	}
	lead := ""
	if inv.Resume && inv.Phase == "" && record.Completed {
		start = len(phases)
	} else if inv.Resume && inv.Phase == "" {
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
		run.RefreshAccess = false
	}
	record.Completed = true
	if err := saveRunRecord(root, inv, record); err != nil {
		return err
	}
	if err := os.Remove(recordPath(root, inv) + ".active"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	releaseCore()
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
