package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

const reviveTimeout = 120 * time.Second

func runLabels(t terminal) map[string]string {
	labels := map[string]string{}
	for _, key := range []string{labelIssue, labelPhase, labelWhere, labelLead, labelInterrupted, labelTranscript} {
		if value := t.Labels[key]; value != "" {
			labels[key] = value
		}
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
	clearing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.hc.label(clearing, old, cleared); err != nil {
		s.output.say("warning: could not clear the run labels of lost terminal %s: %v", old, err)
	}
}

func (s phaseSupervisor) reviveLead(ctx context.Context, run runInfo, p phase, address string) (string, error) {
	old, err := s.hc.get(ctx, address)
	if err != nil {
		return address, fmt.Errorf("phase %s: could not check lead agent %s before revival: %w\nContinue the run: ./sxf %s %s --resume", p.Name, address, err, run.Kind, run.Issue)
	}
	revived := address
	var previous []string
	report := &resumeReport{lines: []string{"phase " + p.Name + ": the lead agent was lost and could not be revived"}}
	next := "./sxf " + run.Kind + " " + run.Issue + " --resume"
	restart := "Start phase " + p.Name + " again with a fresh lead agent: " + next + " " + p.Name
	subject := "Lead agent " + address
	if old.lost() {
		revival, err := s.revival(ctx, old)
		if err == nil {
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
		previous, err = s.lostAddresses(ctx, map[string]string{
			labelLead: "true", labelIssue: run.Issue, labelTranscript: old.Labels[labelTranscript],
		})
		if err != nil || len(previous) == 0 {
			return address, err
		}
	}
	notReady := s.awaitReady(ctx, revived)
	if errors.Is(notReady, errRevivedExited) {
		report.fail(subject+": Could not revive it in terminal "+revived, notReady)
		report.add("Read the screen of the revived agent: hc read " + revived)
		report.add(restart)
		return address, report
	}
	if notReady != nil {
		report.lines[0] = "phase " + p.Name + ": the revived lead agent is not ready"
		report.fail("Lead agent "+revived+": Skipped the continue messages", notReady)
		report.add("Open the lead agent: hc attach " + revived)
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

type subAgents struct {
	live, lost []terminal
	leadMoved  bool
	previous   map[string][]string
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

func (s phaseSupervisor) subAgents(ctx context.Context, address string) (subAgents, error) {
	var found subAgents
	parents := []string{address}
	lead, leadErr := s.hc.get(ctx, address)
	if leadErr != nil {
		return found, leadErr
	}
	if lead.resumedTranscript() {
		earlier, err := s.lostAddresses(ctx, map[string]string{labelTranscript: lead.Labels[labelTranscript]})
		if err != nil {
			return found, err
		}
		earlier = slices.DeleteFunc(earlier, func(a string) bool { return a == address })
		found.leadMoved = len(earlier) > 0
		parents = append(parents, earlier...)
	}
	terms, err := s.hc.listAll(ctx, nil)
	if err != nil {
		return found, err
	}
	subs, problem := s.hc.getEach(ctx, slices.DeleteFunc(terms, func(t listing) bool {
		return !t.liveOrLost() || !slices.Contains(parents, t.Parent)
	}))
	replacements := map[string]terminal{}
	found.previous = map[string][]string{}
	for _, sub := range subs {
		transcript := sub.Labels[labelTranscript]
		if sub.lost() {
			if transcript != "" {
				found.previous[transcript] = append(found.previous[transcript], sub.Address)
			}
		} else if sub.State == "live" {
			found.live = append(found.live, sub)
			if transcript != "" {
				replacements[transcript] = sub
			}
		}
	}
	if problem != nil {
		if found.leadMoved || slices.ContainsFunc(subs, terminal.lost) {
			return subAgents{}, problem
		}
		return found, problem
	}
	for _, sub := range subs {
		if !sub.lost() {
			continue
		}
		replacement, ok := replacements[sub.Labels[labelTranscript]]
		if !ok {
			found.lost = append(found.lost, sub)
		} else if sub.Labels[labelInterrupted] != "" {
			if replacement.Status.State != "idle" && replacement.Status.State != "done" && replacement.Status.State != "working" {
				if err := s.awaitReady(ctx, replacement.Address); err != nil {
					return subAgents{}, fmt.Errorf("check revived sub-agent %s: %w", replacement.Address, err)
				}
			}
			s.releaseRunLabels(ctx, sub.Address)
		}
	}
	return found, nil
}

func (s phaseSupervisor) continueSubAgents(ctx context.Context, report *resumeReport, lead string, verdictDone bool) []move {
	subs, err := s.subAgents(ctx, lead)
	if err != nil {
		report.fail("Some or all sub-agent continuation attempts skipped because sxf could not check their state", err)
	}
	ready := append(subs.live, s.reviveSubAgents(ctx, report, lead, subs.lost, verdictDone)...)
	var moved []move
	for _, sub := range ready {
		earlier := subs.previous[sub.Labels[labelTranscript]]
		for _, old := range earlier {
			moved = append(moved, move{old, sub.Address})
		}
		leadNow := ""
		if subs.leadMoved || len(earlier) > 0 {
			leadNow = lead
		}
		message, err := continueMessage(leadNow, nil)
		if err != nil {
			report.fail("Sub-agent "+sub.Address+": Could not write the continue message", err)
			continue
		}
		s.continueSubAgent(ctx, report, sub, message, verdictDone)
	}
	return moved
}

func (s phaseSupervisor) reviveSubAgents(ctx context.Context, report *resumeReport, lead string, lostSubs []terminal, verdictDone bool) []terminal {
	type started struct {
		old     string
		address string
	}
	var starting []started
	for _, old := range lostSubs {
		mark := old.Labels[labelInterrupted]
		if mark == "" || mark == "false" {
			continue
		}
		subject := "Sub-agent " + old.Address
		if err := ctx.Err(); err != nil {
			report.fail(subject+": revival skipped after cancellation", err)
			continue
		}
		clear := "hc label " + old.Address + " interrupted="
		revival, err := s.revival(ctx, old)
		if err != nil {
			report.fail(subject+": Lost and not revivable", err)
			report.add("If its work needs no continuation, clear the label with " + clear + " and retry --resume.")
			continue
		}
		if verdictDone {
			revival.noParent = true
			delete(revival.labels, labelInterrupted)
			report.fail(subject+": Lost. Recovery is pending in a completed phase", nil)
			report.add("Revive it with: " + reviveByHand(revival))
			report.add("Continue its work in the new terminal, then clear the label with " + clear + ".")
			continue
		}
		revival.parent = lead
		if mark != continuationReady {
			report.fail(subject+": Lost with an unclear interruption label ("+mark+"). Did not revive it", nil)
			report.add("Revive it with: " + reviveByHand(revival))
			report.add("Then inspect the new terminal. If it needs no continuation, clear its label with hc label <new address> interrupted=. If it still needs a continue message, use " + markSubAgentReady("<new address>") + " and retry --resume.")
			continue
		}
		address, err := s.startTerminal(ctx, revival)
		if err != nil {
			report.fail(subject+": Could not revive it", err)
			continue
		}
		starting = append(starting, started{old.Address, address})
	}
	var revived []terminal
	for _, sub := range starting {
		subject := "Sub-agent " + sub.old
		notReady := s.awaitReady(ctx, sub.address)
		if errors.Is(notReady, errRevivedExited) {
			report.fail(subject+": Could not revive it in terminal "+sub.address, notReady)
			report.add("Read the screen of the revived agent: hc read " + sub.address)
			continue
		}
		if notReady != nil {
			report.fail("Sub-agent "+sub.address+": Skipped the send", notReady)
			report.add("Open the sub-agent with hc attach " + sub.address + ".")
			continue
		}
		s.releaseRunLabels(ctx, sub.old)
		s.output.say("%s was lost. Revived it as %s", subject, sub.address)
		term, err := s.hc.get(ctx, sub.address)
		if err != nil {
			report.fail("Sub-agent "+sub.address+": Skipped the send. Could not check its state", err)
			continue
		}
		revived = append(revived, term)
	}
	return revived
}

func reviveByHand(l launch) string {
	return shellCommand(append([]string{"hc", "run", "--bg"}, l.args()...))
}
