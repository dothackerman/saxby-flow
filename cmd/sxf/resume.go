package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

type resumeReport struct {
	lines         []string
	causes        []error
	incomplete    bool
	failures      int
	leadGone      bool
	leadCommand   string
	unsafeParents map[string]bool
}

func (r *resumeReport) add(line string) {
	r.lines = append(r.lines, line)
}

func (r *resumeReport) fail(line string, cause error) {
	r.incomplete = true
	r.failures++
	if cause != nil {
		r.causes = append(r.causes, cause)
		line += ": " + cause.Error()
	}
	r.add(line)
}

func (r *resumeReport) Error() string   { return strings.Join(r.lines, "\n") }
func (r *resumeReport) Unwrap() []error { return r.causes }

func (s phaseSupervisor) continueAgents(ctx context.Context, run runInfo, phase, address string) error {
	report := &resumeReport{lines: []string{"phase " + phase + ": agent continuation incomplete"}}

	if ctxErr := ctx.Err(); ctxErr != nil {
		report.fail("Sub-agent continuation skipped after cancellation", ctxErr)
	} else {
		if run.GitDir != "" && run.RunID != "" && run.Attempt != "" {
			lock, err := lockAgentPhase(run.GitDir, run.RunID, run.Attempt)
			if err != nil {
				report.fail("Could not coordinate sub-agent recovery", err)
				return report
			}
			defer func() { _ = lock.Close() }()
		}
		lead, err := s.hc.get(ctx, address)
		if err == nil && lead.Labels[labelVerdict] == doneVerdict {
			return nil
		}
		var exited []agent
		if run.RunID != "" && run.Attempt != "" {
			var parentErr error
			exited, parentErr = s.exitedRecoveryParents(ctx, run, report)
			if parentErr != nil {
				report.fail("Agent relationship recovery is incomplete", parentErr)
				return report
			}
		}
		labels := map[string]string{labelVerdict: ""}
		if lead.Labels[labelVerdict] != "" && lead.Labels[labelInterrupted] == continuationSubmitted {
			labels[labelInterrupted] = continuationReady
		}
		if err != nil {
			report.fail("Sub-agent continuation skipped. Could not check the lead agent's phase verdict", err)
		} else if err := s.hc.label(ctx, address, labels); err != nil {
			report.fail("Sub-agent continuation skipped. Could not clear the lead agent's phase verdict", err)
		} else {
			s.continueSubAgents(ctx, report, address, exited)
		}
	}
	if message, err := leadContinueMessage(); err != nil {
		report.fail("Lead agent "+address+": Could not write the continue message", err)
	} else {
		s.continueLead(ctx, report, address, message)
	}
	if !report.incomplete {
		return nil
	}
	if ctx.Err() != nil {
		return report
	}
	next := "sxf " + run.Kind + " " + run.Issue + " --resume"
	if !report.leadGone {
		report.add("Phase supervision paused. Agents can still be working.")
	}
	if report.leadCommand != "" {
		report.add(report.leadCommand)
	}
	if report.leadGone {
		report.add("Read the screen of the lead agent: " + s.hc.core.command("read", address))
		report.add("Start phase " + phase + " again with a fresh lead agent: " + next + " " + phase)
	} else {
		report.add("Continue the run: " + next)
	}
	return report
}

func (s phaseSupervisor) exitedRecoveryParents(ctx context.Context, run runInfo, report *resumeReport) ([]agent, error) {
	items, err := s.hc.listAll(ctx, map[string]string{labelRunID: run.RunID, labelAttempt: run.Attempt})
	if err != nil {
		return nil, err
	}
	byAddress := make(map[string]terminal, len(items))
	for _, item := range items {
		term, err := s.hc.get(ctx, item.Address)
		if err != nil {
			return nil, err
		}
		byAddress[item.Address] = term
	}
	exited := map[string]agent{}
	report.unsafeParents = map[string]bool{}
	skip := func(term terminal) {
		report.fail(fmt.Sprintf("sub-agent %s has a missing or unrelated parent; inspect it in herdr before resuming", term.Address), nil)
		report.unsafeParents[term.Address] = true
		report.unsafeParents[term.Parent] = true
		for _, other := range byAddress {
			if other.agentID() == term.Labels["sxf-parent-id"] {
				report.unsafeParents[other.Address] = true
			}
		}
	}
	for _, term := range byAddress {
		if term.Labels[labelLead] == "true" || term.removed() || term.cancelledAssignment() || (term.State != "live" && term.Labels[labelInterrupted] == "") {
			continue
		}
		parent, ok := byAddress[term.Parent]
		if term.Labels["sxf-agent-id"] == "" || !ok || parent.agentID() != term.Labels["sxf-parent-id"] || term.Labels["sxf-parent-id"] == "" {
			skip(term)
			continue
		}
		if parent.State == "live" || parent.lost() || parent.cancelledAssignment() || parent.removed() && term.resolvedForRemoval() {
			continue
		}
		if parent.State != "finished" || parent.removed() || parent.Labels["sxf-parent-id"] != "lead" || byAddress[parent.Parent].agentID() != "lead" {
			skip(term)
			continue
		}
		exited[parent.Address] = agent{now: parent}
	}
	return slices.Collect(maps.Values(exited)), nil
}

func (s phaseSupervisor) continueSubAgent(ctx context.Context, report *resumeReport, sub terminal, message string) {
	address := sub.Address
	subject := "Sub-agent " + address
	decision := decideResume(sub)
	if decision == resumeNotInterrupted {
		return
	}
	if err := ctx.Err(); err != nil {
		report.fail(subject+": continuation skipped after cancellation", err)
		return
	}
	interruption := interruptionOf(s.hc, sub)
	switch decision {
	case resumeClearOnly:
		if err := interruption.clear(ctx); err != nil {
			report.fail(subject+": Herdr submitted the continue message earlier. Could not clear the interruption label", err)
			report.add("Retry --resume to clear the interruption label without another send.")
		} else {
			report.add(subject + ": Herdr submitted the continue message earlier. Cleared the interruption label.")
		}
		return
	case resumeInspectPending:
		report.fail(subject+": Continue message delivery is uncertain. Skipped the send", nil)
		report.add(s.inspectContinuation("sub-agent", address))
		return
	case resumeInspectLegacy:
		report.fail(subject+": Legacy interruption label leaves continue message delivery uncertain. Skipped the send", nil)
		report.add(s.inspectContinuation("sub-agent", address))
		return
	case resumeInspectWorking:
		report.fail(subject+": Herdr reports the sub-agent is working despite its interruption label. Skipped the send", nil)
		report.add(s.inspectContinuation("sub-agent", address))
		return
	case resumeInspectUnknown:
		report.fail(subject+": Interruption is uncertain. Skipped the send", nil)
		report.add(s.inspectContinuation("sub-agent", address))
		return
	}

	if err := interruption.recordPending(ctx); err != nil {
		report.fail(subject+": Send skipped. Could not record the pending attempt", err)
		report.add("Check the interruption label with " + s.hc.core.command("get", address, "--json") + ". If the label is resuming, restore it with " + s.continuationReadyCommand(address) + " before retrying --resume.")
		return
	}
	if err := ctx.Err(); err != nil {
		report.fail(subject+": Send skipped after cancellation", err)
		report.add("Restore the interruption label with " + s.continuationReadyCommand(address) + " before retrying --resume.")
		return
	}
	sendErr := s.hc.send(ctx, address, message)
	record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	switch classifySend(sendErr) {
	case sendSubmitted:
		markerErr := interruption.recordSubmitted(record)
		if clearErr := interruption.clear(record); clearErr != nil {
			report.fail(subject+": Herdr submitted the continue message. Could not clear the interruption label", clearErr)
			if markerErr != nil {
				report.fail(subject+": could not record the confirmed submission", markerErr)
				report.add("If the interruption label remains set, clear it with " + s.hc.core.command("label", address, "interrupted=") + " before resuming.")
			} else {
				report.add("Retry --resume to clear the interruption label without another send.")
			}
			return
		}
		report.add(subject + ": Herdr submitted the continue message. Cleared the interruption label.")
		return
	case sendDidNotStart:
		report.fail(subject+": Could not start hc send", sendErr)
		report.add("Restore access to hc before retrying --resume.")
	case sendBlocked:
		report.fail(subject+": Herdr rejected the continue message because the sub-agent is blocked", sendErr)
		report.add("Open the sub-agent with " + s.hc.core.command("attach", address) + ". Resolve the block before retrying --resume.")
	case sendUnavailable:
		report.fail(subject+": Herdr rejected the continue message because the sub-agent is unavailable", sendErr)
		report.add("Check whether the sub-agent is still available with " + s.hc.core.command("get", address, "--json") + " before retrying --resume.")
	case sendUncertain:
		report.fail(subject+": Continue message delivery is uncertain", sendErr)
		report.add(s.inspectContinuation("sub-agent", address))
		return
	}
	if err := interruption.restoreReady(record); err != nil {
		report.fail(subject+": Could not restore the interruption label for retry", err)
		report.add("If the sub-agent still needs a continue message, restore the label with " + s.continuationReadyCommand(address) + " before retrying --resume.")
	}
}

func leadContinueMessage() (string, error) {
	return renderContinueMessage("continue-lead.md")
}

func continueMessage() (string, error) {
	return renderContinueMessage("continue.md")
}

func renderContinueMessage(name string) (string, error) {
	var b strings.Builder
	err := instructions.ExecuteTemplate(&b, name, nil)
	return strings.TrimSpace(b.String()), err
}

func (s phaseSupervisor) inspectContinuation(role, address string) string {
	return "Inspect the " + role + " with " + s.hc.core.command("attach", address) + ". If it is already working or needs no continuation, clear the label with " + s.hc.core.command("label", address, "interrupted=") + "." +
		" If you confirm it still needs a continue message, use " + s.continuationReadyCommand(address) + " and retry --resume."
}

func (s phaseSupervisor) continueLead(ctx context.Context, report *resumeReport, address, message string) {
	subject := "Lead agent " + address
	if err := ctx.Err(); err != nil {
		report.fail(subject+": continue message skipped after cancellation", err)
		return
	}
	lead, err := s.hc.get(ctx, address)
	if exitCode(err, 3) || exitCode(err, 11) || (err == nil && lead.State == "finished") {
		report.fail(subject+": The lead agent exited or is unavailable. Skipped the continue message", err)
		report.leadGone = true
		return
	}
	if err != nil || lead.State != "live" {
		report.fail(subject+": Could not check its state. Skipped the continue message", err)
		report.add("Look in herdr for the lead agent before resuming.")
		return
	}
	if lead.Status.State == "blocked" {
		report.fail(subject+": Waiting for a human ("+lead.humanWaitDetail()+"). Skipped the continue message", nil)
		report.leadCommand = "Open the lead agent: " + s.hc.core.command("attach", address)
		report.add("Answer in the lead agent before continuing the run.")
		return
	}
	if report.incomplete {
		report.add(subject + ": Continue message skipped while sub-agent recovery is incomplete.")
		if lead.Status.State != "" {
			report.add("The lead agent reports " + lead.Status.State + ".")
		}
		report.leadCommand = "Open the lead agent: " + s.hc.core.command("attach", address)
		return
	}
	interruption := interruptionOf(s.hc, lead)
	switch interruption.found {
	case continuationSubmitted:
		return
	case "", "false", continuationReady:
	default:
		report.fail(subject+": Continue message delivery is uncertain. Skipped the send", nil)
		report.add(s.inspectLeadContinuation(address))
		return
	}
	if lead.Status.State == "working" || lead.Labels[labelVerdict] != "" {
		return
	}
	if err := interruption.recordPending(ctx); err != nil {
		report.fail(subject+": Send skipped. Could not record the pending attempt", err)
		report.add(s.inspectLeadContinuation(address))
		return
	}
	if err := ctx.Err(); err != nil {
		report.fail(subject+": Send skipped after cancellation", err)
		report.add("Restore the interruption label with " + s.continuationReadyCommand(address) + " before retrying --resume.")
		return
	}
	sendErr := s.hc.send(ctx, address, message)
	record, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	switch classifySend(sendErr) {
	case sendSubmitted:
		if err := interruption.recordSubmitted(record); err != nil {
			report.fail(subject+": Herdr submitted the continue message, but sxf could not record confirmation", err)
			report.add(s.inspectLeadContinuation(address))
		}
		return
	case sendBlocked:
		report.fail(subject+": Herdr rejected the continue message because the lead agent is waiting for a human", sendErr)
		report.leadCommand = "Open the lead agent: " + s.hc.core.command("attach", address)
		report.add("Answer in the lead agent before continuing the run.")
	case sendUnavailable:
		report.fail(subject+": The lead agent exited or is unavailable. Herdr rejected the continue message", sendErr)
		report.leadGone = true
	case sendDidNotStart:
		report.fail(subject+": Could not start hc send. The continue message was unsent", sendErr)
		report.add("Restore access to hc before continuing the run.")
	case sendUncertain:
		report.fail(subject+": Continue message delivery is uncertain", sendErr)
		report.add(s.inspectLeadContinuation(address))
		return
	}
	if err := interruption.restoreReady(record); err != nil {
		report.fail(subject+": Could not restore the interruption label for retry", err)
		report.add("Restore the interruption label with " + s.continuationReadyCommand(address) + " before retrying --resume.")
	}
}

func (s phaseSupervisor) inspectLeadContinuation(address string) string {
	return "Inspect the lead agent with " + s.hc.core.command("attach", address) + ". If its work is underway or it needs no continue message, use " + s.hc.core.command("label", address, "interrupted="+continuationSubmitted) + "." +
		" If you confirm it still needs a continue message, use " + s.continuationReadyCommand(address) + " and retry --resume."
}
