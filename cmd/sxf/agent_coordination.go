package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"
)

func agentRead(args []string, hc hcClient, out *terminalOutput) error {
	if len(args) != 1 {
		return errors.New("usage: sxf agent read NAME")
	}
	ctx := context.Background()
	caller, record, depth, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if depth >= 2 {
		return errors.New("you have no sub-agents to inspect; ask your parent for help")
	}
	child, err := directAgent(ctx, hc, caller, record, args[0], false)
	if err != nil {
		return err
	}
	data, err := hc.call(ctx, "read", child.Address, "--lines", "200", "--json")
	if err != nil {
		return fmt.Errorf("cannot read sub-agent activity: %w", err)
	}
	var result struct {
		Text     string
		Complete bool
	}
	if err := json.Unmarshal([]byte(data), &result); err != nil {
		return err
	}
	if !result.Complete {
		out.plain("Activity may be incomplete.")
	}
	out.plain(result.Text)
	return nil
}

func agentWait(args []string, hc hcClient, out *terminalOutput) error {
	seconds := 180
	if len(args) != 0 {
		if len(args) != 2 || args[0] != "--timeout" {
			return errors.New("usage: sxf agent wait [--timeout SECONDS]")
		}
		var err error
		seconds, err = strconv.Atoi(args[1])
		if err != nil || seconds < 1 || seconds > 86400 {
			return errors.New("timeout must be between 1 and 86400 seconds")
		}
	}
	ctx := context.Background()
	caller, _, depth, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if depth >= 2 {
		return errors.New("you have no sub-agents to wait for; ask your parent for help")
	}
	event, err := hc.wait(ctx, caller.Address, time.Duration(seconds)*time.Second, true)
	if err != nil {
		return fmt.Errorf("could not wait for sub-agent activity: %w", err)
	}
	if event.Reason == "timeout" {
		out.plain("Timed out waiting for activity; current status follows.")
	} else {
		out.plain("Sub-agent activity; current status follows.")
	}
	return agentStatus(nil, hc, out)
}

func directAgent(ctx context.Context, hc hcClient, caller terminal, record *runRecord, name string, requireLive bool) (terminal, error) {
	parentID := caller.Labels["sxf-agent-id"]
	if caller.Labels[labelLead] == "true" {
		parentID = "lead"
	}
	items, err := hc.listAll(ctx, map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-parent-id": parentID, "sxf-name": name})
	if err != nil {
		return terminal{}, err
	}
	if len(items) == 0 {
		return terminal{}, errors.New("no unique current direct sub-agent by that name; ask your parent to coordinate other agents")
	}
	var child terminal
	for _, item := range items {
		candidate, err := hc.get(ctx, item.Address)
		if err != nil {
			return terminal{}, err
		}
		if child.Address != "" && child.State == "live" && candidate.State == "live" {
			return terminal{}, errors.New("ambiguous sub-agent; ask your parent for recovery")
		}
		if child.Address == "" || candidate.State == "live" || (child.State != "live" && candidate.CreatedMS > child.CreatedMS) {
			child = candidate
		}
	}
	if requireLive && child.State != "live" || child.Labels[labelRunID] != record.RunID || child.Labels[labelAttempt] != record.Attempt || child.Labels[labelIssue] != record.Issue || child.Labels[labelPhase] != record.Phase.Name || child.Labels["sxf-checkout"] != record.Checkout || child.Labels["sxf-kind"] != record.Kind || child.Labels["sxf-parent-id"] != parentID || child.Labels["sxf-name"] != name {
		return terminal{}, errors.New("sub-agent is stale or unrelated; ask your parent for recovery")
	}
	oldParent, err := hc.get(ctx, child.Parent)
	oldID := oldParent.Labels["sxf-agent-id"]
	if oldParent.Labels[labelLead] == "true" {
		oldID = "lead"
	}
	if err != nil || oldID != parentID || oldParent.Labels[labelRunID] != record.RunID || oldParent.Labels[labelAttempt] != record.Attempt || (oldParent.State == "live" && oldParent.Address != caller.Address) || (oldParent.State != "live" && !oldParent.lost()) {
		return terminal{}, errors.New("sub-agent parent relationship needs recovery; ask your parent for help")
	}
	return child, nil
}

func agentStatus(args []string, hc hcClient, out *terminalOutput) error {
	if len(args) != 0 {
		return errors.New("usage: sxf agent status")
	}
	ctx := context.Background()
	caller, record, depth, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if depth >= 2 {
		return errors.New("you have no sub-agents to inspect; ask your parent for help")
	}
	parentID := caller.Labels["sxf-agent-id"]
	if depth == 0 {
		parentID = "lead"
	}
	items, err := hc.listAll(ctx, map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-parent-id": parentID})
	if err != nil {
		return err
	}
	chosen := map[string]terminal{}
	for _, item := range items {
		child, err := hc.get(ctx, item.Address)
		if err != nil {
			return err
		}
		if child.Labels[labelRunID] != record.RunID || child.Labels[labelAttempt] != record.Attempt || child.Labels[labelIssue] != record.Issue || child.Labels[labelPhase] != record.Phase.Name || child.Labels["sxf-checkout"] != record.Checkout || child.Labels["sxf-kind"] != record.Kind || child.Labels["sxf-parent-id"] != parentID || child.Labels["sxf-agent-id"] == "" {
			continue
		}
		oldParent, err := hc.get(ctx, child.Parent)
		if err != nil {
			return fmt.Errorf("cannot inspect sub-agent parent; ask for recovery: %w", err)
		}
		oldID := oldParent.Labels["sxf-agent-id"]
		if oldParent.Labels[labelLead] == "true" {
			oldID = "lead"
		}
		if oldID != parentID || oldParent.Labels[labelRunID] != record.RunID || oldParent.Labels[labelAttempt] != record.Attempt || (oldParent.State == "live" && oldParent.Address != caller.Address) || (oldParent.State != "live" && !oldParent.lost()) {
			return errors.New("sub-agent parent relationship needs recovery; ask your parent for help")
		}
		id := child.Labels["sxf-agent-id"]
		previous, ok := chosen[id]
		if ok && previous.State == "live" && child.State == "live" {
			return errors.New("ambiguous sub-agent; ask for recovery")
		}
		if !ok || child.State == "live" || (previous.State != "live" && child.CreatedMS > previous.CreatedMS) {
			chosen[id] = child
		}
	}
	if len(chosen) == 0 {
		out.plain("No direct sub-agents.")
	}
	for _, child := range chosen {
		state := child.Status.State
		if child.State != "live" {
			state = "exited"
		} else if state == "" || state == "done" {
			state = "idle"
		}
		line := child.Labels["sxf-name"] + ": " + state
		if outcome := child.Labels["sxf-outcome"]; outcome != "" {
			if child.Labels["sxf-report-state"] == "preparing" {
				line += "\nReport (submission unconfirmed): " + outcome
			} else if child.Labels["sxf-task"] == taskReported {
				line += "\nReport: " + outcome
			} else {
				line += "\nPrevious report: " + outcome
			}
			if report := child.Labels["sxf-report"]; report != "" {
				line += "\n" + report
			}
		}
		out.plain(line)
	}
	return nil
}

func sendAgentFollowup(args []string, hc hcClient, out *terminalOutput) error {
	if len(args) == 0 {
		return errors.New("usage: sxf agent send NAME (message | --stdin)")
	}
	message, err := agentMessage(args[1:], os.Stdin, true)
	if err != nil {
		return err
	}
	ctx := context.Background()
	caller, record, depth, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if depth >= 2 {
		return errors.New("you cannot address sub-agents; ask your parent to coordinate")
	}
	child, err := directAgent(ctx, hc, caller, record, args[0], true)
	if err != nil {
		return err
	}
	lock, err := lockAgentTask(record, child.Labels["sxf-agent-id"])
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	caller, record, _, _, err = resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	child, err = directAgent(ctx, hc, caller, record, args[0], true)
	if err != nil {
		return err
	}
	previous := child.Labels["sxf-task"]
	if err := hc.label(ctx, child.Address, map[string]string{"sxf-task": "sending"}); err != nil {
		return fmt.Errorf("follow-up was not sent: %w", err)
	}
	if err := hc.send(ctx, child.Address, message); err != nil {
		if classifySend(err) == sendUncertain {
			return fmt.Errorf("follow-up delivery is uncertain; inspect the sub-agent before retrying: %w", err)
		}
		if labelErr := hc.label(ctx, child.Address, map[string]string{"sxf-task": previous}); labelErr != nil {
			return errors.Join(fmt.Errorf("follow-up was not sent: %w", err), labelErr)
		}
		return fmt.Errorf("follow-up was not sent: %w", err)
	}
	if err := hc.label(ctx, child.Address, map[string]string{"sxf-task": "submitted"}); err != nil {
		return fmt.Errorf("follow-up was submitted but tracking failed; inspect before retrying: %w", err)
	}
	out.plain("Follow-up submitted; check activity to see whether the sub-agent acted on it.")
	return nil
}
