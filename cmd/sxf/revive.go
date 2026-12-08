package main

import (
	"context"
	"errors"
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
	return launch{name: name, cwd: old.Cwd, labels: runLabels(old), command: command}, nil
}

func (s phaseSupervisor) startRevived(ctx context.Context, l launch) (string, error) {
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

var errRevivedExited = errors.New("the revived agent exited")

func (s phaseSupervisor) awaitReady(ctx context.Context, address string) error {
	result, err := s.hc.wait(ctx, address, reviveTimeout, false)
	switch {
	case err != nil:
		return err
	case result.Reason == "exit":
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
	if err != nil || !old.lost() {
		return address, nil
	}
	report := &resumeReport{lines: []string{"phase " + p.Name + ": the lead agent was lost and could not be revived"}}
	next := "./sxf " + run.Kind + " " + run.Issue + " --resume"
	restart := "Start phase " + p.Name + " again with a fresh lead agent: " + next + " " + p.Name
	subject := "Lead agent " + address
	revival, err := s.revival(ctx, old)
	var revived string
	if err == nil {
		revived, err = s.startRevived(ctx, revival)
	}
	if err != nil {
		report.fail(subject+": Could not revive it", err)
		report.add(restart)
		return address, report
	}
	notReady := s.awaitReady(ctx, revived)
	if errors.Is(notReady, errRevivedExited) {
		report.fail(subject+": Could not revive it in terminal "+revived, notReady)
		report.add("Read the screen of the revived agent: hc read " + revived)
		report.add(restart)
		return address, report
	}
	s.releaseRunLabels(ctx, address)
	s.output.say("phase %s: lead agent %s was lost. Revived it as %s", p.Name, address, revived)
	s.announce(ctx, run, p, revived)
	if notReady != nil {
		report.lines[0] = "phase " + p.Name + ": the revived lead agent is not ready"
		report.fail("Lead agent "+revived+": Skipped the continue messages", notReady)
		report.add("Open the lead agent: hc attach " + revived)
		report.add("Continue the run: " + next)
		return revived, report
	}
	return revived, nil
}

type subAgents struct {
	live, lost []terminal
	leadMoved  bool
}

func (s phaseSupervisor) predecessors(ctx context.Context, transcript string) ([]string, error) {
	if transcript == "" {
		return nil, nil
	}
	terms, err := s.hc.listAll(ctx, map[string]string{labelTranscript: transcript})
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
	if lead, err := s.hc.get(ctx, address); err == nil {
		earlier, err := s.predecessors(ctx, lead.Labels[labelTranscript])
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
	problems := []error{problem}
	var superseded []string
	for _, sub := range subs {
		if sub.lost() {
			continue
		}
		found.live = append(found.live, sub)
		earlier, err := s.predecessors(ctx, sub.Labels[labelTranscript])
		problems = append(problems, err)
		superseded = append(superseded, earlier...)
	}
	for _, sub := range subs {
		switch {
		case !sub.lost():
		case !slices.Contains(superseded, sub.Address):
			found.lost = append(found.lost, sub)
		case sub.Labels[labelInterrupted] != "":
			s.releaseRunLabels(ctx, sub.Address)
		}
	}
	return found, errors.Join(problems...)
}

func (s phaseSupervisor) continueSubAgents(ctx context.Context, report *resumeReport, lead string, verdictDone bool) []move {
	subs, err := s.subAgents(ctx, lead)
	if err != nil {
		report.fail("Some or all sub-agent continuation attempts skipped because sxf could not check their state", err)
	}
	ready := append(subs.live, s.reviveSubAgents(ctx, report, lead, subs.lost, verdictDone)...)
	var moved []move
	for _, sub := range ready {
		earlier, err := s.predecessors(ctx, sub.Labels[labelTranscript])
		if err != nil {
			report.fail("Sub-agent "+sub.Address+": Skipped the send. Could not look up its old address", err)
			continue
		}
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
		address, err := s.startRevived(ctx, revival)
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
		s.releaseRunLabels(ctx, sub.old)
		s.output.say("%s was lost. Revived it as %s", subject, sub.address)
		if notReady != nil {
			report.fail("Sub-agent "+sub.address+": Skipped the send", notReady)
			report.add("Open the sub-agent with hc attach " + sub.address + ".")
			continue
		}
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
	return shellCommand(append([]string{"hc", "run", "--bg", "--outlive-parent"}, l.args()...))
}
