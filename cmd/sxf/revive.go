package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

const reviveTimeout = 120 * time.Second

func runLabels(t terminal) map[string]string {
	labels := map[string]string{}
	for _, key := range []string{labelIssue, labelPhase, labelWhere, labelLead, labelVerdict, labelInterrupted, labelTranscript, labelRunID, labelAttempt, "sxf-checkout", "sxf-kind", "sxf-agent-id", "sxf-parent-id", "sxf-name", labelTask, labelTaskDetail, labelAssignment, labelStopCascade, "sxf-outcome", "sxf-report", labelReportState} {
		if value := t.Labels[key]; value != "" {
			labels[key] = value
		}
	}
	for _, key := range t.reportHistory() {
		labels[key] = t.Labels[key]
	}
	return labels
}

func (s phaseSupervisor) revival(ctx context.Context, old terminal) (launch, error) {
	command, err := resumeCommand(old.Argv, old.Labels[labelTranscript])
	if err != nil {
		return launch{}, err
	}
	name := old.Name
	if name != "" {
		terms, err := s.hc.list(ctx, nil)
		if err != nil {
			return launch{}, err
		}
		name = nextName(name, terms)
	}
	return launch{dieWithParent: old.DieWithParent, name: name, cwd: old.Cwd, labels: runLabels(old), command: command}, nil
}

var errRevivedExited = errors.New("the revived agent exited")

func (s phaseSupervisor) awaitReady(ctx context.Context, address string) error {
	result, err := s.hc.wait(ctx, address, reviveTimeout, false)
	switch {
	case err != nil:
		return err
	case result.Reason == "exit":
		if term, err := s.hc.get(ctx, address); err == nil {
			if failure := term.Labels[labelStartupFailure]; failure != "" {
				return fmt.Errorf("%w: %s", errRevivedExited, failure)
			}
		}
		if result.Signal != nil {
			return fmt.Errorf("%w on signal %d", errRevivedExited, *result.Signal)
		}
		if result.ExitCode != nil {
			return fmt.Errorf("%w with code %d", errRevivedExited, *result.ExitCode)
		}
		return errRevivedExited
	case result.Reason == "status" && (result.Status == "idle" || result.Status == "done"):
		return nil
	case result.Status == "blocked":
		return errors.New("the revived agent is waiting for a human")
	default:
		return errors.New("the revived agent did not report that it is ready")
	}
}

func (s phaseSupervisor) releaseRunLabels(ctx context.Context, old string) {
	cleared := map[string]string{labelIssue: "", labelPhase: "", labelWhere: "", labelLead: "", labelInterrupted: ""}
	if s.hc.core != nil {
		cleared["sxf-released"] = "true"
	}
	clearing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.hc.label(clearing, old, cleared); err != nil {
		s.output.say("warning: could not clear the run labels of lost terminal %s: %v", old, err)
	}
}

func (s phaseSupervisor) reviveLead(ctx context.Context, run runInfo, p phase, address string) (string, error) {
	old, err := s.hc.get(ctx, address)
	if err != nil {
		return address, fmt.Errorf("phase %s: could not check lead agent %s before revival: %w\nContinue the run: sxf %s %s --resume", p.Name, address, err, run.Kind, run.Issue)
	}
	revived := address
	var previous []string
	report := &resumeReport{lines: []string{"phase " + p.Name + ": the lead agent was lost and could not be revived"}}
	next := "sxf " + run.Kind + " " + run.Issue + " --resume"
	restart := "Start phase " + p.Name + " again with a fresh lead agent: " + next + " " + p.Name
	subject := "Lead agent " + address
	if old.lost() {
		revival, err := s.revival(ctx, old)
		if err == nil {
			if revival.labels[labelInterrupted] == continuationSubmitted {
				revival.labels[labelInterrupted] = continuationReady
			}
			revived, err = s.startTerminal(ctx, revival)
		}
		if err != nil {
			report.fail(subject+": Could not revive it", err)
			report.add(restart)
			return address, report
		}
		previous = []string{address}
	} else {
		if !old.resumedTranscript() {
			return address, nil
		}
		labels := map[string]string{
			labelLead: "true", labelIssue: run.Issue, labelTranscript: old.Labels[labelTranscript],
		}
		for _, key := range []string{labelRunID, labelAttempt} {
			if old.Labels[key] != "" {
				labels[key] = old.Labels[key]
			}
		}
		previous, err = s.lostAddresses(ctx, labels)
		if err != nil || len(previous) == 0 {
			return address, err
		}
	}
	notReady := s.awaitReady(ctx, revived)
	if errors.Is(notReady, errRevivedExited) {
		report.fail(subject+": Could not revive it in terminal "+revived, notReady)
		report.add("Read the screen of the revived agent: " + s.hc.core.command("read", revived))
		report.add(restart)
		return address, report
	}
	if notReady != nil {
		report.lines[0] = "phase " + p.Name + ": the revived lead agent is not ready"
		report.fail("Lead agent "+revived+": Skipped the continue messages", notReady)
		report.add("Open the lead agent: " + s.hc.core.command("attach", revived))
		report.add("Continue the run: " + next)
		report.add(restart)
		return revived, report
	}
	for _, before := range previous {
		s.releaseRunLabels(ctx, before)
		s.output.say("phase %s: lead agent %s was lost. Revived it as %s", p.Name, before, revived)
	}
	s.announce(ctx, run, p, revived)
	return revived, nil
}

type agent struct {
	now    terminal
	before []terminal
}

func agents(terms []terminal) []agent {
	var found []agent
	known := map[string]int{}
	for _, t := range terms {
		transcript := t.Labels[labelTranscript]
		i, grouped := known[transcript]
		if transcript == "" || !grouped {
			if transcript != "" {
				known[transcript] = len(found)
			}
			found = append(found, agent{now: t})
			continue
		}
		a := &found[i]
		switch {
		case !t.lost() && !a.now.lost():
			found = append(found, agent{now: t})
		case t.lost() && (!a.now.lost() || t.CreatedMS < a.now.CreatedMS):
			a.before = append(a.before, t)
		default:
			a.before = append(a.before, a.now)
			a.now = t
		}
	}
	for _, a := range found {
		slices.SortStableFunc(a.before, func(x, y terminal) int { return cmp.Compare(x.CreatedMS, y.CreatedMS) })
	}
	return found
}

func (a agent) unreleased() []string {
	var addresses []string
	for _, old := range a.before {
		if old.Labels[labelInterrupted] != "" {
			addresses = append(addresses, old.Address)
		}
	}
	return addresses
}

func (s phaseSupervisor) lostAddresses(ctx context.Context, labels map[string]string) ([]string, error) {
	terms, err := s.hc.listAll(ctx, labels)
	var addresses []string
	for _, t := range terms {
		if t.lost() {
			addresses = append(addresses, t.Address)
		}
	}
	return addresses, err
}

func (s phaseSupervisor) subAgents(ctx context.Context, address string) (found []agent, err error) {
	parents := []string{address}
	lead, err := s.hc.get(ctx, address)
	if err != nil {
		return nil, err
	}
	if lead.resumedTranscript() {
		labels := map[string]string{labelTranscript: lead.Labels[labelTranscript]}
		for _, key := range []string{labelRunID, labelAttempt} {
			if lead.Labels[key] != "" {
				labels[key] = lead.Labels[key]
			}
		}
		earlier, err := s.lostAddresses(ctx, labels)
		if err != nil {
			return nil, err
		}
		earlier = slices.DeleteFunc(earlier, func(a string) bool { return a == address })

		parents = append(parents, earlier...)
	}
	terms, err := s.hc.listAll(ctx, nil)
	if err != nil {
		return nil, err
	}
	subs, problem := s.hc.getEach(ctx, slices.DeleteFunc(terms, func(t listing) bool {
		return !t.liveOrLost() || !slices.Contains(parents, t.Parent)
	}))
	subs = slices.DeleteFunc(subs, func(t terminal) bool { return t.removed() || t.State != "live" && !t.lost() })
	if problem != nil && (len(parents) > 1 || slices.ContainsFunc(subs, terminal.lost)) {
		return nil, problem
	}
	found = agents(subs)
	if problem != nil {
		return found, problem
	}
	for _, a := range found {
		stale := a.unreleased()
		if a.now.lost() || len(stale) == 0 {
			continue
		}
		if state := a.now.Status.State; state != "idle" && state != "done" && state != "working" {
			if err := s.awaitReady(ctx, a.now.Address); err != nil {
				return nil, fmt.Errorf("check revived sub-agent %s: %w", a.now.Address, err)
			}
		}
		for _, old := range stale {
			s.releaseRunLabels(ctx, old)
		}
	}
	return found, nil
}

func (s phaseSupervisor) continueSubAgents(ctx context.Context, report *resumeReport, lead string, exited []agent) {
	subs, err := s.subAgents(ctx, lead)
	if err != nil {
		report.fail("Some or all sub-agent continuation attempts skipped because sxf could not check their state", err)
	}

	type branch struct {
		parent   agent
		children []agent
		failed   bool
	}
	var branches []branch
	parents := s.reviveSubAgents(ctx, report, lead, subs)
	for _, parent := range append(parents, exited...) {
		if report.unsafeParents[parent.now.Address] {
			continue
		}
		failures := report.failures
		children, err := s.subAgents(ctx, parent.now.Address)
		if err != nil {
			report.fail("Could not check the sub-agents of "+parent.now.Address, err)
		}
		ready := s.reviveSubAgents(ctx, report, parent.now.Address, children)
		branches = append(branches, branch{parent: parent, children: ready, failed: report.failures != failures})
	}
	for _, group := range branches {
		sub := group.parent
		address := sub.now.Address
		failures := report.failures
		if !group.failed {
			for _, child := range group.children {
				message, err := continueMessage()
				if err != nil {
					report.fail("Sub-agent "+child.now.Address+": Could not write the continue message", err)
					continue
				}
				s.continueSubAgent(ctx, report, child.now, message)
			}
		}
		message, err := continueMessage()
		if err != nil {
			report.fail("Sub-agent "+address+": Could not write the continue message", err)
			continue
		}
		if sub.now.State == "live" && !group.failed && report.failures == failures {
			s.continueSubAgent(ctx, report, sub.now, message)
		}
	}
}

func (t terminal) needsRecovery() bool {
	mark := t.Labels[labelInterrupted]
	return !t.removed() && !t.cancelledAssignment() && (mark != "" && mark != "false" || t.taskState().needsReport())
}

func (s phaseSupervisor) reviveSubAgents(ctx context.Context, report *resumeReport, lead string, subs []agent) []agent {
	type started struct {
		old     agent
		address string
	}
	var ready []agent
	var starting []started
	for _, sub := range subs {
		old := sub.now
		if report.unsafeParents[old.Address] {
			continue
		}
		if old.cancelledAssignment() {
			if old.Labels[labelStopCascade] != "" || old.taskState() == taskStopping {
				s.output.say("Sub-agent %s: cancellation pending. Inspect with sxf agent status and retry sxf agent stop %s.", old.Labels["sxf-name"], old.Labels["sxf-name"])
			}
			continue
		}
		if !old.lost() {
			ready = append(ready, sub)
			continue
		}
		mark := old.Labels[labelInterrupted]
		if mark == "" && old.taskState() == taskSubmitted {
			mark = continuationReady
			old.Labels[labelInterrupted] = mark
		}
		if mark == "" && old.taskState() == taskSending {
			report.fail("Sub-agent "+old.Address+": task delivery is uncertain. Inspect its transcript before marking it interrupted=ready", nil)
			continue
		}
		if mark == "" || mark == "false" {
			children, err := s.subAgents(ctx, old.Address)
			if err != nil {
				report.fail("Sub-agent "+old.Address+": Could not check its descendants", err)
				continue
			}
			needsParent := slices.ContainsFunc(children, func(child agent) bool {
				return child.now.State == "live" || child.now.needsRecovery()
			})
			if !needsParent {
				for _, stale := range sub.unreleased() {
					s.releaseRunLabels(ctx, stale)
				}
				continue
			}
		}
		subject := "Sub-agent " + old.Address
		if err := ctx.Err(); err != nil {
			report.fail(subject+": revival skipped after cancellation", err)
			continue
		}
		clear := s.hc.core.command("label", old.Address, "interrupted=")
		revival, err := s.revival(ctx, old)
		if err != nil {
			report.fail(subject+": Lost and not revivable", err)
			report.add("If its work needs no continuation, clear the label with " + clear + " and retry --resume.")
			continue
		}
		revival.parent = lead
		if mark != continuationReady && mark != "" && mark != "false" {
			report.fail(subject+": Lost with an unclear interruption label ("+mark+"). Did not revive it", nil)
			report.add("Revive it with: " + s.hc.core.command(append([]string{"run", "--bg"}, revival.args()...)...))
			report.add("Then inspect the new terminal. If it needs no continuation, clear its label with " + s.hc.core.command("label", "<new address>", "interrupted=") + ". If it still needs a continue message, use " + s.continuationReadyCommand("<new address>") + " and retry --resume.")
			continue
		}
		address, err := s.startTerminal(ctx, revival)
		if err != nil {
			report.fail(subject+": Could not revive it", err)
			continue
		}
		starting = append(starting, started{sub, address})
	}
	for _, sub := range starting {
		old := sub.old.now
		subject := "Sub-agent " + old.Address
		notReady := s.awaitReady(ctx, sub.address)
		if errors.Is(notReady, errRevivedExited) {
			report.fail(subject+": Could not revive it in terminal "+sub.address, notReady)
			report.add("Read the screen of the revived agent: " + s.hc.core.command("read", sub.address))
			continue
		}
		if notReady != nil {
			report.fail("Sub-agent "+sub.address+": Skipped the send", notReady)
			report.add("Open the sub-agent with " + s.hc.core.command("attach", sub.address) + ".")
			continue
		}
		for _, stale := range append(sub.old.unreleased(), old.Address) {
			s.releaseRunLabels(ctx, stale)
		}
		s.output.say("%s was lost. Revived it as %s", subject, sub.address)
		term, err := s.hc.get(ctx, sub.address)
		if err != nil {
			report.fail("Sub-agent "+sub.address+": Skipped the send. Could not check its state", err)
			continue
		}
		ready = append(ready, agent{now: term, before: append(sub.old.before, old)})
	}
	return ready
}
