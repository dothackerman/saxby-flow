package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

type phaseSupervisor struct {
	hc             hcClient
	output         *terminalOutput
	pause          func(context.Context, time.Duration) error
	parentTerminal string
	beforeLaunch   func(phase, map[string]string) error
}

func newPhaseSupervisor(hc hcClient, out *terminalOutput, pause func(context.Context, time.Duration) error) phaseSupervisor {
	return phaseSupervisor{hc: hc, output: out, pause: pause, parentTerminal: os.Getenv("HC_TERMINAL_ID")}
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (s phaseSupervisor) resumePoint(ctx context.Context, run runInfo, phases []phase) (start int, lead string, err error) {
	latest, err := s.latestLead(ctx, run)
	if err != nil {
		return 0, "", err
	}
	start, err = phaseIndex(phases, latest.Labels[labelPhase])
	if err != nil {
		return 0, "", err
	}
	if latest.Labels[labelVerdict] != doneVerdict {
		return start, latest.Address, nil
	}
	if latest.lost() && run.RunID != "" {
		needed, err := s.needsReportingParent(ctx, latest)
		if err != nil {
			return 0, "", err
		}
		if needed {
			address, err := s.reviveLead(ctx, run, phases[start], latest.Address)
			if err != nil {
				return 0, "", err
			}
			latest, err = s.hc.get(ctx, address)
			if err != nil {
				return 0, "", err
			}
		}
	}
	if err := s.continueAgents(ctx, run, phases[start].Name, latest.Address, true); err != nil {
		return 0, "", err
	}
	if err := s.waitForOutstandingAgents(ctx, latest); err != nil {
		if ctx.Err() != nil {
			return 0, "", errors.Join(err, s.interruptAgents(context.WithoutCancel(ctx), latest.Address))
		}
		return 0, "", err
	}
	if stop := checkClean(ctx, run.Worktree); stop != nil {
		return 0, "", stop.report(run, phases[start].Name, latest.Address)
	}
	return start + 1, "", nil
}

func (s phaseSupervisor) needsReportingParent(ctx context.Context, lead terminal) (bool, error) {
	items, err := s.hc.listAll(ctx, map[string]string{labelRunID: lead.Labels[labelRunID], labelAttempt: lead.Labels[labelAttempt]})
	if err != nil {
		return false, err
	}
	for _, item := range items {
		if item.Address == lead.Address || !item.liveOrLost() {
			continue
		}
		child, err := s.hc.get(ctx, item.Address)
		if err != nil {
			return false, err
		}
		if child.Labels[labelPhase] != "" && !child.cancelledAssignment() && (child.needsRecovery() || child.Status.State == "working") {
			return true, nil
		}
	}
	return false, nil
}

func (s phaseSupervisor) waitForOutstandingAgents(ctx context.Context, lead terminal) error {
	for {
		pending, err := s.pendingPhaseTasks(ctx, lead)
		if err != nil || !pending {
			return err
		}
		agents, err := s.descendants(ctx, lead.Address)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(agents, func(agent terminal) bool { return agent.Status.State == "working" })
		if i < 0 {
			pending, err = s.pendingPhaseTasks(ctx, lead)
			if err != nil || !pending {
				return err
			}
			return fmt.Errorf("phase %s has outstanding sub-agent work after the lead reported done; inspect the agents in herdr and retry --resume after they report", lead.Labels[labelPhase])
		}
		if _, err := s.hc.wait(ctx, agents[i].Address, 120*time.Second, false); err != nil {
			return err
		}
	}
}

func (s phaseSupervisor) runPhase(ctx context.Context, run runInfo, p phase, address string) (err error) {
	started := time.Now()
	stopSpinner := s.output.spin(ctx, p.Name, started)
	defer stopSpinner()
	fresh := address == ""
	if fresh {
		var stop *phaseStop
		address, stop = s.start(ctx, p, run)
		if stop != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("run #%s: stopped before the lead agent of phase %s started", run.Issue, p.Name)
			}
			return stop.report(run, p.Name, address)
		}
	}
	defer func() {
		if ctx.Err() != nil {
			stopSpinner()
			s.output.say("%s", interruptNotice(p.Name))
			stopped := stoppedError(run, p.Name, address, s.interruptAgents(context.WithoutCancel(ctx), address))
			if _, incomplete := errors.AsType[*resumeReport](err); incomplete {
				err = errors.Join(err, stopped)
			} else {
				err = stopped
			}
		}
	}()
	if !fresh {
		if address, err = s.reviveLead(ctx, run, p, address); err != nil {
			return err
		}
	}
	s.output.say("phase %s: lead agent %s. Open it with hc attach %s", p.Name, address, address)
	if fresh {
		s.announce(ctx, run, p, address)
	} else if err := s.continueAgents(ctx, run, p.Name, address, false); err != nil {
		return err
	}
	if stop := s.waitVerdict(ctx, address); stop != nil {
		descendants, err := s.descendants(ctx, address)
		if err != nil {
			stop.cause = errors.Join(stop.cause, fmt.Errorf("could not check descendant agents: %w", err))
			return stop.report(run, p.Name, address)
		}
		var problems []error
		for _, child := range descendants {
			if child.Status.State == "working" {
				problems = append(problems, s.interruptSubAgent(ctx, child))
			}
		}
		if len(problems) > 0 {
			stop.descendantsInterrupted = true
			return errors.Join(stop.report(run, p.Name, address), errors.Join(problems...))
		}
		return stop.report(run, p.Name, address)
	}
	if stop := checkClean(ctx, run.Worktree); stop != nil {
		return stop.report(run, p.Name, address)
	}
	stopSpinner()
	s.output.say("phase %s: done in %s", p.Name, time.Since(started).Truncate(time.Second))
	return nil
}

func (s phaseSupervisor) start(ctx context.Context, p phase, run runInfo) (string, *phaseStop) {
	terms, err := s.hc.list(ctx, nil)
	if err != nil {
		return "", &phaseStop{reason: leadPreparationFailed, cause: err}
	}
	prompt, err := buildPrompt(p, run)
	if err != nil {
		return "", &phaseStop{reason: leadPreparationFailed, cause: err}
	}
	name := nextName("run"+run.Issue+"-"+p.Name, terms)
	labels := phaseLabels(run, p)
	labels[labelLead] = "true"
	labels["sxf-agent-id"] = "lead"
	command := run.leadCommand(p.Lead, prompt, labels)
	if err := ctx.Err(); err != nil {
		return "", &phaseStop{reason: leadPreparationFailed, cause: err}
	}
	if s.beforeLaunch != nil {
		if err := s.beforeLaunch(p, labels); err != nil {
			return "", &phaseStop{reason: leadPreparationFailed, cause: err}
		}
	}
	address, err := s.startTerminal(ctx, launch{name: name, cwd: run.Worktree, labels: labels, command: command})
	if err != nil {
		return "", &phaseStop{reason: leadLaunchFailed, cause: err}
	}
	return address, nil
}

func phaseLabels(run runInfo, p phase) map[string]string {
	return map[string]string{
		labelIssue: run.Issue,
		labelPhase: p.Name,
		labelWhere: "#" + run.Issue + " " + p.Name,
	}
}

func (s phaseSupervisor) announce(ctx context.Context, run runInfo, p phase, address string) {
	s.releaseLeadKeep(ctx, address)
	if s.parentTerminal != "" {
		_ = s.hc.label(ctx, s.parentTerminal, phaseLabels(run, p))
	}
}

func (s phaseSupervisor) releaseLeadKeep(ctx context.Context, address string) {
	if s.parentTerminal != "" {
		s.awaitAdoptionIntoSpace(ctx, address)
	}
	_ = s.hc.releaseKeep(ctx, address)
}

func (s phaseSupervisor) awaitAdoptionIntoSpace(ctx context.Context, address string) {
	for range 6 {
		lead, err := s.hc.get(ctx, address)
		if err != nil || lead.Keep || lead.Labels[labelSpace] == "" || lead.State != "live" {
			return
		}
		if s.pause(ctx, 500*time.Millisecond) != nil {
			return
		}
	}
}

func (s phaseSupervisor) waitVerdict(ctx context.Context, address string) *phaseStop {
	quiet := 0
	countedTurn := 0
	for ctx.Err() == nil {
		event, err := s.hc.wait(ctx, address, 120*time.Second, false)
		if err != nil {
			return &phaseStop{reason: verdictWatchFailed, cause: err}
		}
		switch event.Reason {
		case "exit":
			return &phaseStop{reason: leadExited}
		case "timeout":
			lead, err := s.hc.get(ctx, address)
			if err != nil {
				return &phaseStop{reason: verdictWatchFailed, cause: err}
			}
			if !lead.Reported {
				return &phaseStop{reason: leadSilent}
			}
		}
		switch event.Status {
		case "blocked":
			lead, err := s.hc.get(ctx, address)
			if err != nil {
				return &phaseStop{reason: verdictWatchFailed, cause: err}
			}
			return &phaseStop{reason: leadWaiting, detail: lead.humanWaitDetail()}
		case "error":
			return &phaseStop{reason: leadError}
		case "done", "idle":
			if event.Turn == 0 {
				if err := s.pause(ctx, 2*time.Second); err != nil {
					return &phaseStop{reason: verdictWatchFailed, cause: err}
				}
				continue
			}
			if event.Turn != countedTurn {
				quiet = 0
				countedTurn = event.Turn
			}
			lead, err := s.hc.get(ctx, address)
			if err != nil {
				return &phaseStop{reason: verdictWatchFailed, cause: err}
			}
			pending, err := s.pendingPhaseTasks(ctx, lead)
			if err != nil {
				return &phaseStop{reason: verdictWatchFailed, cause: err}
			}
			if pending {
				quiet = 0
				if err := s.pause(ctx, 2*time.Second); err != nil {
					return &phaseStop{reason: verdictWatchFailed, cause: err}
				}
				continue
			}
			switch verdict := lead.Labels[labelVerdict]; verdict {
			case doneVerdict:
				return nil
			case "":
			default:
				return &phaseStop{reason: verdictNotDone, detail: verdict}
			}
			children, err := s.hc.children(ctx, address)
			if err != nil {
				return &phaseStop{reason: verdictWatchFailed, cause: err}
			}
			working := false
			for _, child := range children {
				if child.Status.State == "working" {
					working = true
					break
				}
			}
			if working {
				quiet = 0
				if _, err := s.hc.wait(ctx, address, 600*time.Second, true); err != nil {
					return &phaseStop{reason: verdictWatchFailed, cause: err}
				}
				continue
			}
			quiet++
			if quiet > 3 {
				return &phaseStop{reason: verdictMissing}
			}
			if err := s.pause(ctx, 20*time.Second); err != nil {
				return &phaseStop{reason: verdictWatchFailed, cause: err}
			}
		}
	}
	return &phaseStop{reason: verdictWatchFailed, cause: ctx.Err()}
}

func (s phaseSupervisor) pendingPhaseTasks(ctx context.Context, lead terminal) (bool, error) {
	runID, attempt := lead.Labels[labelRunID], lead.Labels[labelAttempt]
	if runID == "" || attempt == "" {
		return false, nil
	}
	terms, err := s.hc.listAll(ctx, map[string]string{labelRunID: runID, labelAttempt: attempt})
	if err != nil {
		return false, err
	}
	agents := map[string]terminal{}
	for _, item := range terms {
		if item.Address == lead.Address {
			continue
		}
		term, err := s.hc.get(ctx, item.Address)
		if err != nil {
			return false, err
		}
		if term.Labels[labelTask] == "" {
			continue
		}
		id := term.Labels["sxf-agent-id"]
		if id == "" {
			id = term.Address
		}
		previous, exists := agents[id]
		if exists && previous.State == "live" && term.State == "live" {
			return false, fmt.Errorf("sub-agent %s has ambiguous live terminals", term.Name)
		}
		if !exists || term.State == "live" || (previous.State != "live" && term.CreatedMS > previous.CreatedMS) {
			agents[id] = term
		}
	}
	pending := false
	var failure error
	for _, term := range agents {
		if term.removed() {
			continue
		}
		state := term.taskState()
		switch state {
		case taskStopped:
		case taskStopping:
			failure = errors.Join(failure, fmt.Errorf("sub-agent %s has an unresolved stop", term.Name))
		case taskReported:
			if term.State == "live" && term.Status.State == "working" {
				pending = true
			}
		case taskPreparing, taskSending, taskSubmitted:
			if reason := term.confirmedAgentFailure(); reason != "" {
				failure = errors.Join(failure, fmt.Errorf("sub-agent %s: %s", term.Name, reason))
				continue
			}
			pending = true
		case taskFailed, taskNotSubmitted:
			continue
		default:
			failure = errors.Join(failure, fmt.Errorf("sub-agent %s has an unknown task state %q", term.Name, state))
		}
	}
	if pending {
		return true, nil
	}
	return false, failure
}

func (s phaseSupervisor) latestLead(ctx context.Context, run runInfo) (terminal, error) {
	terms, err := s.hc.listAll(ctx, map[string]string{labelIssue: run.Issue, labelLead: "true"})
	var latest terminal
	if err != nil {
		return latest, err
	}
	for _, t := range terms {
		if !t.liveOrLost() || t.Cwd != run.Worktree {
			continue
		}
		lead, err := s.hc.get(ctx, t.Address)
		if exitCode(err, 3) {
			continue
		}
		if err != nil {
			return latest, err
		}
		if lead.State != "live" && !lead.lost() {
			continue
		}
		if run.RunID != "" && (lead.Labels[labelRunID] != run.RunID || lead.Labels[labelAttempt] != run.Attempt || lead.Labels[labelPhase] != run.RecordedPhase) {
			continue
		}
		if latest.Address == "" || lead.CreatedMS > latest.CreatedMS {
			latest = lead
		}
	}
	if latest.Address == "" {
		return latest, errors.New("no live lead agent for this run. Start a fresh lead with --resume <phase>")
	}
	return latest, nil
}

func (s phaseSupervisor) interruptAgents(ctx context.Context, address string) error {
	lead, err := s.hc.get(ctx, address)
	problems := []error{err}
	var working []terminal
	if err == nil && lead.Labels[labelRunID] != "" && lead.Labels[labelAttempt] != "" {
		scoped, listErr := s.phaseDescendants(ctx, lead)
		problems = append(problems, listErr)
		for _, term := range scoped {
			if !term.cancelledAssignment() && term.Status.State == "working" {
				working = append(working, term)
			}
		}
	} else {
		all, listErr := s.hc.listAll(ctx, nil)
		problems = append(problems, listErr)
		for _, child := range all {
			if child.Parent != address {
				continue
			}
			if child.State == "live" {
				term, getErr := s.hc.get(ctx, child.Address)
				problems = append(problems, getErr)
				if getErr == nil && term.Status.State == "working" {
					working = append(working, term)
				}
			}
			grandchildren, childErr := s.hc.children(ctx, child.Address)
			problems = append(problems, childErr)
			for _, grandchild := range grandchildren {
				if grandchild.Status.State == "working" {
					working = append(working, grandchild)
				}
			}
		}
	}
	var group sync.WaitGroup
	failures := make([]error, len(working))
	for i, child := range working {
		group.Go(func() { failures[i] = s.interruptSubAgent(ctx, child) })
	}
	group.Wait()
	problems = append(problems, failures...)
	_, err = s.hc.interrupt(ctx, address)
	problems = append(problems, err)
	if err := s.pause(ctx, 15*time.Second); err != nil {
		return errors.Join(append(problems, err)...)
	}
	lead, err = s.hc.get(ctx, address)
	problems = append(problems, err)
	if err == nil && lead.Status.State == "working" {
		_, err = s.hc.interrupt(ctx, address)
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}

func (s phaseSupervisor) phaseDescendants(ctx context.Context, lead terminal) ([]terminal, error) {
	items, err := s.hc.list(ctx, map[string]string{labelRunID: lead.Labels[labelRunID], labelAttempt: lead.Labels[labelAttempt]})
	if err != nil {
		return nil, err
	}
	descendants, err := s.hc.getEach(ctx, slices.DeleteFunc(items, func(item listing) bool { return item.Address == lead.Address }))
	return slices.DeleteFunc(descendants, terminal.removed), err
}

func (s phaseSupervisor) descendants(ctx context.Context, address string) ([]terminal, error) {
	lead, err := s.hc.get(ctx, address)
	if err != nil {
		return nil, err
	}
	if lead.Labels[labelRunID] != "" && lead.Labels[labelAttempt] != "" {
		return s.phaseDescendants(ctx, lead)
	}
	items, err := s.hc.listAll(ctx, nil)
	if err != nil {
		return nil, err
	}
	parents := map[string]bool{address: true}
	var live []listing
	for changed := true; changed; {
		changed = false
		for _, item := range items {
			if !parents[item.Address] && parents[item.Parent] {
				parents[item.Address] = true
				changed = true
				if item.State == "live" {
					live = append(live, item)
				}
			}
		}
	}
	return s.hc.getEach(ctx, live)
}

func (s phaseSupervisor) interruptSubAgent(ctx context.Context, sub terminal) error {
	address := sub.Address
	interruption := interruptionOf(s.hc, sub)
	if err := interruption.recordAttempt(ctx); err != nil {
		guidance := "Inspect the sub-agent with hc attach " + address + ". If you stop it manually and confirm it needs a continue message, use " +
			markSubAgentReady(address) + " before retrying --resume."
		return fmt.Errorf("sub-agent %s: skipped interruption because sxf could not record the attempt: %w\n%s", address, err, guidance)
	}
	outcome, err := s.hc.interrupt(ctx, address)
	if err != nil {
		return fmt.Errorf("sub-agent %s: could not confirm interruption: %w\n%s", address, err, inspectSubAgent(address, false))
	}
	switch outcome {
	case "exited":
		return nil
	case "stopped":
		if err := interruption.recordStopped(ctx); err != nil {
			return fmt.Errorf("sub-agent %s: could not record the confirmed interruption: %w\n%s", address, err, inspectSubAgent(address, false))
		}
		return nil
	default:
		return fmt.Errorf("sub-agent %s: herdr did not confirm interruption (outcome %q)\n%s", address, outcome, inspectSubAgent(address, false))
	}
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
	lines = append(lines, "Open the lead agent: hc attach "+address, fmt.Sprintf("Continue the run: sxf %s %s --resume", run.Kind, run.Issue))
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

func (s phaseSupervisor) startTerminal(ctx context.Context, l launch) (string, error) {
	if l.labels[labelLead] == "true" && s.parentTerminal != "" {
		if parent, err := s.hc.get(ctx, s.parentTerminal); err == nil && parent.Labels[labelSpace] != "" {
			l.labels[labelSpace] = parent.Labels[labelSpace]
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	starting, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	address, err := s.hc.run(starting, l)
	if err == nil && address == "" {
		err = errors.New("hc run returned no address")
	}
	return address, err
}
