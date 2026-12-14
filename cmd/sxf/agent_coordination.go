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
	child, err := directAgent(ctx, hc, caller, record, args[0])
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
	caller, record, depth, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if depth >= 2 {
		return errors.New("you have no sub-agents to wait for; ask your parent for help")
	}
	children, err := directAgents(ctx, hc, caller, record, "")
	if err != nil {
		return err
	}
	event, err := waitForDirectAgents(ctx, hc, caller, children, seconds)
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

func waitForDirectAgents(ctx context.Context, hc hcClient, caller terminal, children map[string]terminal, seconds int) (waitResult, error) {
	var live []terminal
	moved := false
	hasFailure := false
	for _, child := range children {
		if child.confirmedAgentFailure() != "" || child.taskState() == taskFailed || child.taskState() == taskNotSubmitted {
			hasFailure = true
			continue
		}
		if child.State == "live" {
			live = append(live, child)
			moved = moved || child.Parent != caller.Address
		}
	}
	if len(live) == 0 && hasFailure {
		return waitResult{Reason: "status"}, nil
	}
	if !moved {
		return hc.wait(ctx, caller.Address, time.Duration(seconds)*time.Second, true)
	}
	for _, child := range live {
		if child.Status.State != "working" {
			return waitResult{Reason: "status"}, nil
		}
	}
	for i := range seconds {
		event, err := hc.wait(ctx, live[i%len(live)].Address, time.Second, false)
		if err != nil || event.Reason != "timeout" {
			return event, err
		}
	}
	return waitResult{Reason: "timeout"}, nil
}

func directAgent(ctx context.Context, hc hcClient, caller terminal, record *runRecord, name string) (terminal, error) {
	children, err := directAgents(ctx, hc, caller, record, name)
	if err != nil {
		return terminal{}, err
	}
	child, ok := children[name]
	if !ok || name == "" {
		return terminal{}, errors.New("no unique current direct sub-agent by that name; ask your parent to coordinate other agents")
	}
	return child, nil
}

func directAgents(ctx context.Context, hc hcClient, caller terminal, record *runRecord, name string) (map[string]terminal, error) {
	parentID := caller.agentID()
	filter := map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-parent-id": parentID}
	if name != "" {
		filter["sxf-name"] = name
	}
	items, err := hc.listAll(ctx, filter)
	if err != nil {
		return nil, err
	}
	chosen := map[string]terminal{}
	for _, item := range items {
		child, err := hc.get(ctx, item.Address)
		if err != nil {
			return nil, err
		}
		if !child.matchesAttempt(record) || child.Labels[labelPhase] == "" || child.Labels["sxf-parent-id"] != parentID || child.Labels["sxf-agent-id"] == "" {
			continue
		}
		oldParent, err := hc.get(ctx, child.Parent)
		if err != nil {
			return nil, fmt.Errorf("cannot inspect sub-agent parent; ask for recovery: %w", err)
		}
		if oldParent.agentID() != parentID || !oldParent.matchesAttempt(record) || (oldParent.State == "live" && oldParent.Address != caller.Address) || (oldParent.State != "live" && !oldParent.lost()) {
			return nil, errors.New("sub-agent parent relationship needs recovery; ask your parent for help")
		}
		childName := child.Labels["sxf-name"]
		previous, ok := chosen[childName]
		if ok && (previous.Labels["sxf-agent-id"] != child.Labels["sxf-agent-id"] || previous.State == "live" && child.State == "live") {
			return nil, errors.New("ambiguous sub-agent; ask for recovery")
		}
		if !ok || child.State == "live" || (previous.State != "live" && child.CreatedMS > previous.CreatedMS) {
			chosen[childName] = child
		}
	}
	return chosen, nil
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
	chosen, err := directAgents(ctx, hc, caller, record, "")
	if err != nil {
		return err
	}
	if len(chosen) == 0 {
		out.plain("No direct sub-agents.")
	}
	for _, child := range chosen {
		state := child.Status.State
		if child.lost() {
			state = "lost (" + child.Reason + ")"
		} else if child.State != "live" {
			state = "finished"
			if child.Reason != "" {
				state = child.Reason
			}
		} else if state == "" {
			state = "no status reported"
		} else if state == "done" {
			state = "idle"
		}
		line := child.Labels["sxf-name"] + ": " + state
		if task := child.Labels[labelTask]; task != "" {
			line += " (task " + task + ")"
		}
		if delivery := child.assignmentStatus(); delivery != "" {
			line += "\n" + delivery
		}
		if failure := child.confirmedAgentFailure(); failure != "" {
			line += "\nConfirmed agent failure: " + failure + ". " + inspectAgent(child.Labels["sxf-name"])
		} else if state == "blocked" {
			line += "\nHarness blocker: " + child.humanWaitDetail() + ". " + inspectAgent(child.Labels["sxf-name"])
		}
		if outcome := child.Labels["sxf-outcome"]; outcome != "" {
			if child.Labels["sxf-report-state"] == "preparing" {
				line += "\nReport (submission unconfirmed): " + outcome
			} else if child.hasCurrentReport() {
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
	child, err := directAgent(ctx, hc, caller, record, args[0])
	if err != nil {
		return err
	}
	if err := child.acceptsMessage(); err != nil {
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
	child, err = directAgent(ctx, hc, caller, record, args[0])
	if err != nil {
		return err
	}
	if err := child.acceptsMessage(); err != nil {
		return err
	}
	previous := child.Labels[labelTask]
	if err := hc.label(ctx, child.Address, map[string]string{labelTask: taskSending}); err != nil {
		return fmt.Errorf("follow-up was not sent: %w", err)
	}
	if err := hc.send(ctx, child.Address, message); err != nil {
		if classifySend(err) == sendUncertain {
			return fmt.Errorf("follow-up delivery is uncertain; inspect the sub-agent before retrying: %w", err)
		}
		if labelErr := hc.label(ctx, child.Address, map[string]string{labelTask: previous}); labelErr != nil {
			return errors.Join(fmt.Errorf("follow-up was not sent: %w", err), labelErr)
		}
		return fmt.Errorf("follow-up was not sent: %w", err)
	}
	if err := hc.label(ctx, child.Address, map[string]string{labelTask: taskSubmitted, labelTaskDetail: "", "sxf-report-state": ""}); err != nil {
		return fmt.Errorf("follow-up was submitted but tracking failed; inspect before retrying: %w", err)
	}
	out.plain("Follow-up submitted; check activity to see whether the sub-agent acted on it.")
	return nil
}
