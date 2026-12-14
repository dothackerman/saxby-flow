package main

import (
	"context"
	"errors"
	"fmt"
)

const (
	labelTask        = "sxf-task"
	labelTaskDetail  = "sxf-task-detail"
	taskPreparing    = "preparing"
	taskNotSubmitted = "not-submitted"
	taskSending      = "sending"
	taskSubmitted    = "submitted"
	taskReported     = "reported"
	taskFailed       = "failed"
)

type taskState string

func (t terminal) taskState() taskState { return taskState(t.Labels[labelTask]) }

func (state taskState) needsReport() bool { return state == taskSubmitted || state == taskSending }

func inspectAgent(name string) string { return "Inspect with sxf agent read " + name + "." }

func (t terminal) acceptsMessage() error {
	name := t.Labels["sxf-name"]
	switch t.taskState() {
	case taskSubmitted, taskReported:
		if t.State != "live" {
			return fmt.Errorf("sub-agent %s has no current live terminal. %s", name, inspectAgent(name))
		}
		switch t.Status.State {
		case "idle", "done", "working":
			return nil
		default:
			return fmt.Errorf("sub-agent %s has no current ready status. %s", name, inspectAgent(name))
		}
	case taskSending:
		return fmt.Errorf("sub-agent %s has an unconfirmed submission. %s Do not resend while delivery is uncertain", name, inspectAgent(name))
	default:
		if t.Labels[labelLead] == "true" {
			return nil
		}
		return fmt.Errorf("sub-agent %s has no confirmed original assignment. %s", name, inspectAgent(name))
	}
}

func (t terminal) confirmedAgentFailure() string {
	if t.State == "live" && t.Status.State == "error" {
		return "harness reported an error (" + t.humanWaitDetail() + ")"
	}
	if t.hasCurrentReport() {
		return ""
	}
	switch {
	case t.State == "finished" && t.Reason == "exited":
		if t.Signal != nil {
			return fmt.Sprintf("terminal exited on signal %d before a report", *t.Signal)
		}
		if t.ExitCode != nil {
			return fmt.Sprintf("terminal exited with code %d before a report", *t.ExitCode)
		}
		return "terminal exited before a report"
	case t.State == "finished" && !t.Keep && t.Reason == "spawn_failed":
		return "herdr reported that the terminal could not start"
	}
	return ""
}

func (t terminal) hasCurrentReport() bool {
	return t.Labels["sxf-outcome"] != "" && (t.taskState() == taskReported || t.Labels["sxf-report-state"] != "")
}

func checkAssignmentReadiness(ctx context.Context, hc hcClient, address, id string, event waitResult) error {
	term, err := hc.get(ctx, address)
	if err != nil {
		return fmt.Errorf("could not verify the new terminal: %w", err)
	}
	if term.agentID() != id {
		return errors.New("could not verify the new terminal's identity")
	}
	if failure := term.confirmedAgentFailure(); failure != "" {
		return errors.New(failure)
	}
	if term.lost() {
		return fmt.Errorf("terminal was lost (%s); startup readiness is unconfirmed", term.Reason)
	}
	if term.State == "live" {
		switch term.Status.State {
		case "blocked":
			return fmt.Errorf("harness reported a startup blocker (%s)", term.humanWaitDetail())
		case "idle", "done":
			if event.Reason == "status" && (event.Status == "idle" || event.Status == "done") {
				return nil
			}
		}
	}
	if event.Reason == "timeout" {
		return errors.New("timed out waiting for readiness (cause unknown)")
	}
	return errors.New("startup readiness was not confirmed (cause unknown)")
}

func (t terminal) assignmentStatus() string {
	detail := t.Labels[labelTaskDetail]
	if detail != "" {
		detail = ": " + detail
	}
	name := t.Labels["sxf-name"]
	switch t.taskState() {
	case taskPreparing:
		return "waiting for readiness or original submission. " + inspectAgent(name)
	case taskNotSubmitted:
		return "assignment was not submitted" + detail + ". " + inspectAgent(name)
	case taskFailed:
		return "assignment was rejected before submission" + detail + ". " + inspectAgent(name)
	case taskSending:
		return "submission is unconfirmed" + detail + ". " + inspectAgent(name) + " Do not resend while delivery is uncertain."
	}
	return ""
}
