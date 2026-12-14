package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	reportHistoryPrefix = "sxf-prior-report-"
	labelReportState    = "sxf-report-state"
	reportRecorded      = "recorded"
	reportAttempted     = "preparing"
	reportRetained      = "retained"
)

func reportAgent(ctx context.Context, hc hcClient, out *terminalOutput, outcome, message string) error {
	previous, current, err := agentRunRecord(ctx, hc)
	if err != nil {
		return err
	}
	if current == nil {
		return errors.New("this agent belongs to a missing run")
	}
	attempt := *current
	attempt.RunID, attempt.Attempt, attempt.Phase.Name = previous.Labels[labelRunID], previous.Labels[labelAttempt], previous.Labels[labelPhase]
	if !validIdentity(attempt.RunID) || !validIdentity(attempt.Attempt) {
		return errors.New("this agent has no valid phase attempt")
	}
	lock, err := lockAgentCoordination(ctx, &attempt)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()

	caller, current, err := agentRunRecord(ctx, hc)
	if err != nil {
		return err
	}
	if !sameAssignment(previous, caller) || !caller.matchesAttempt(&attempt) {
		return errors.New("agent assignment changed; check status before reporting")
	}
	active := current != nil && !current.Completed && caller.matchesAttempt(current)
	lead, leadErr := reportLead(ctx, hc, &attempt)
	phaseDone := leadErr == nil && lead.Labels[labelVerdict] == doneVerdict
	if caller.Labels[labelLead] == "true" {
		if !active || lead.Address != caller.Address {
			return errors.New("this lead belongs to a missing, stale or ambiguous phase")
		}
		if phaseDone {
			if outcome != doneVerdict {
				return errors.New("the lead already reported done for this phase attempt")
			}
			return nil
		}
		verdict := outcome
		if outcome == blockedVerdict {
			verdict += ": " + message
		}
		return hc.label(ctx, caller.Address, map[string]string{labelVerdict: verdict, "sxf-report": message})
	}
	if !active && !phaseDone {
		return errors.New("this agent belongs to a missing or stale run or phase")
	}
	if err := verifyCurrentSubAgent(ctx, hc, &attempt, caller); err != nil {
		return err
	}
	if caller.cancelledAssignment() {
		return errors.New("this assignment was cancelled; ask your parent for a new assignment")
	}
	return recordAndDeliverReport(ctx, hc, out, &attempt, caller, lead, phaseDone, leadErr, outcome, message)
}

func reportLead(ctx context.Context, hc hcClient, attempt *runRecord) (terminal, error) {
	lead, err := currentLead(ctx, hc, attempt)
	if err == nil {
		return lead, nil
	}
	items, err := hc.listAll(ctx, map[string]string{labelRunID: attempt.RunID, labelAttempt: attempt.Attempt, labelPhase: attempt.Phase.Name, labelLead: "true"})
	if err != nil {
		return terminal{}, err
	}
	if len(items) == 1 {
		lead, err = hc.get(ctx, items[0].Address)
		if err != nil {
			return terminal{}, err
		}
		if lead.matchesAttempt(attempt) && lead.Labels[labelLead] == "true" && lead.Labels[labelVerdict] == doneVerdict && lead.State == "finished" {
			return lead, nil
		}
	}
	return terminal{}, errors.New("missing or ambiguous current lead; ask for recovery")
}

func recordAndDeliverReport(ctx context.Context, hc hcClient, out *terminalOutput, attempt *runRecord, caller, lead terminal, phaseDone bool, leadErr error, outcome, message string) error {
	if caller.hasCurrentReport() {
		state := caller.Labels[labelReportState]
		if state == reportAttempted && !phaseDone {
			return errors.New("report delivery is uncertain; use sxf agent status from the parent or lead to inspect the recorded report")
		}
		if caller.Labels["sxf-outcome"] == outcome && caller.Labels["sxf-report"] == message && state != reportRecorded {
			out.plain("Report already recorded.")
			return nil
		}
	}
	state := reportRecorded
	if phaseDone {
		state = reportRetained
	}
	labels := map[string]string{labelTask: taskReported, labelReportState: state, "sxf-outcome": outcome, "sxf-report": message}
	if previous := caller.Labels["sxf-outcome"]; previous != "" && (!caller.hasCurrentReport() || previous != outcome || caller.Labels["sxf-report"] != message) {
		key := fmt.Sprintf("%s%08d", reportHistoryPrefix, len(caller.reportHistory())+1)
		labels[key] = previous + "\n" + caller.Labels["sxf-report"]
	}
	if err := hc.label(ctx, caller.Address, labels); err != nil {
		return fmt.Errorf("could not record report: %w", err)
	}
	if phaseDone {
		out.plain("Report retained in the original phase attempt. The lead has reported done.")
		return nil
	}
	if leadErr != nil {
		return fmt.Errorf("report recorded; notification withheld: %w", leadErr)
	}
	return notifySubAgentReport(ctx, hc, out, attempt, caller, lead, outcome, message)
}

func notifySubAgentReport(ctx context.Context, hc hcClient, out *terminalOutput, attempt *runRecord, caller, lead terminal, outcome, message string) error {
	recipient, depth, err := reportRecipient(ctx, hc, attempt, caller, lead)
	if err != nil {
		return fmt.Errorf("report recorded; notification withheld for %s: %w", caller.Address, err)
	}
	text := fmt.Sprintf("Sub-agent %s: %s", caller.Labels["sxf-name"], outcome)
	if message != "" {
		text += "\n" + message
	}
	if depth == 1 && outcome == doneVerdict {
		text += unresolvedSubAgents(ctx, hc, caller, attempt)
	}
	if err := hc.label(ctx, caller.Address, map[string]string{labelReportState: reportAttempted}); err != nil {
		return fmt.Errorf("report recorded; could not mark the notification attempt: %w", err)
	}
	sendErr := hc.send(ctx, recipient.Address, text)
	if classifySend(sendErr) == sendUnavailable {
		current, err := currentLead(ctx, hc, attempt)
		if err == nil && current.Labels[labelVerdict] != doneVerdict {
			replacement, _, err := reportRecipient(ctx, hc, attempt, caller, current)
			if err == nil && replacement.Address != recipient.Address {
				lead, recipient = current, replacement
				sendErr = hc.send(ctx, recipient.Address, text)
			}
		}
	}
	destination := "your parent"
	if depth == 2 && recipient.Address == lead.Address {
		destination = "the lead"
	}
	if sendErr != nil {
		if classifySend(sendErr) == sendUncertain {
			return fmt.Errorf("report delivery is uncertain; inspect the recorded report before retrying: %w", sendErr)
		}
		return errors.Join(fmt.Errorf("report recorded; could not notify %s: %w", destination, sendErr),
			hc.label(ctx, caller.Address, map[string]string{labelReportState: reportRecorded}))
	}
	if err := hc.label(ctx, caller.Address, map[string]string{labelReportState: ""}); err != nil {
		return fmt.Errorf("report was submitted but tracking could not be recorded; do not resend: %w", err)
	}
	out.plain("Report submitted; " + destination + " may not have read it yet.")
	return nil
}

func reportRecipient(ctx context.Context, hc hcClient, attempt *runRecord, caller, lead terminal) (terminal, int, error) {
	depth, parent, err := callerRelationship(ctx, hc, attempt, caller, lead)
	if err != nil {
		return terminal{}, 0, err
	}
	if parent.cancelledAssignment() {
		return terminal{}, 0, errors.New("the parent assignment is cancelled")
	}
	if depth == 2 && (parent.hasCurrentReport() && parent.Labels["sxf-outcome"] == doneVerdict || parent.removed() || parent.confirmedAgentFailure() != "") {
		return lead, depth, nil
	}
	if parent.State != "live" {
		return terminal{}, 0, errors.New("the immediate parent has no current live terminal")
	}
	if parent.taskState() != "" {
		if err := parent.acceptsMessage(); err != nil {
			return terminal{}, 0, err
		}
	}
	return parent, depth, nil
}

func unresolvedSubAgents(ctx context.Context, hc hcClient, parent terminal, record *runRecord) string {
	children, err := directAgents(ctx, hc, parent, record, "")
	if err != nil {
		return "\n\nCould not inspect unresolved sub-agents: " + err.Error()
	}
	var names []string
	for name, child := range children {
		if child.unresolvedAssignment() {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	slices.Sort(names)
	return "\n\nUnresolved sub-agents: " + strings.Join(names, ", ")
}

func (t terminal) reportHistory() []string {
	var keys []string
	for key := range t.Labels {
		if strings.HasPrefix(key, reportHistoryPrefix) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}
