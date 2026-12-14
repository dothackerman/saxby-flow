package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const labelRemovedFailure = "sxf-removed-failure"

func (t terminal) removed() bool {
	return t.Labels[labelRemovedFailure] != "" && !t.hasCurrentReport() && t.State == "finished" &&
		(t.Reason == "killed" || t.Reason == "exited" || t.Reason == "spawn_failed")
}

func removeAgent(args []string, hc hcClient, out *terminalOutput) error {
	if len(args) != 1 || !agentNamePattern.MatchString(args[0]) {
		return errors.New("usage: sxf agent remove NAME")
	}
	ctx := context.Background()
	caller, record, depth, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if !canDelegate(depth) {
		return errors.New("you have no sub-agents to remove; ask your parent for help")
	}
	name := args[0]
	target, err := visibleAgent(ctx, hc, caller, record, depth, name)
	if err != nil {
		return err
	}
	lock, err := lockAgentCoordination(ctx, record)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	currentCaller, current, currentDepth, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if current.Attempt != record.Attempt || currentDepth != depth || !sameAssignment(caller, currentCaller) {
		return errors.New("agent scope changed; inspect status before retrying")
	}
	if currentCaller.cancelledAssignment() {
		return errors.New("this assignment was cancelled; ask your parent for help")
	}
	selected, err := visibleAgent(ctx, hc, currentCaller, current, currentDepth, name)
	if err != nil {
		return err
	}
	if !sameRemovalTarget(target.terminal, selected.terminal, current) {
		return errors.New("the selected assignment changed; inspect status before retrying")
	}
	if selected.removed() {
		out.plain(name + ": already removed. " + inspectAgent(name))
		return nil
	}
	if selected.confirmedAgentFailure() == "" {
		return removalWithoutFailure(selected.terminal)
	}
	if err := checkRemovalDescendants(ctx, hc, current, selected.terminal); err != nil {
		return err
	}
	if err := verifyRemovalTarget(ctx, hc, current, selected.terminal); err != nil {
		return err
	}
	latest, err := loadRunRecord(current.Checkout, invocation{Kind: current.Kind, Issue: current.Issue})
	if err != nil {
		return err
	}
	if latest == nil || latest.Completed || !currentCaller.matchesAttempt(latest) {
		return errors.New("this agent belongs to a missing or stale run or phase")
	}
	fresh, err := hc.get(ctx, selected.Address)
	if err != nil {
		return err
	}
	if !sameRemovalTarget(selected.terminal, fresh, latest) || fresh.State != selected.State {
		return errors.New("the selected assignment changed; inspect status before retrying")
	}
	failure := fresh.confirmedAgentFailure()
	if failure == "" {
		return removalWithoutFailure(fresh)
	}
	if err := hc.label(ctx, fresh.Address, map[string]string{labelRemovedFailure: failure}); err != nil {
		return fmt.Errorf("could not confirm removal of %s: %w. %s", name, err, inspectAgent(name))
	}
	if fresh.State == "live" {
		if err := endFailedAgent(ctx, hc, latest, fresh); err != nil {
			return fmt.Errorf("could not confirm removal of %s: %w. %s Check sxf agent status before retrying", name, err, inspectAgent(name))
		}
	}
	out.plain(fmt.Sprintf("%s: removed (%s). %s", name, failure, inspectAgent(name)))
	return nil
}

func endFailedAgent(ctx context.Context, hc hcClient, record *runRecord, target terminal) error {
	current, err := hc.get(ctx, target.Address)
	if err != nil {
		return err
	}
	if !sameRemovalTarget(target, current, record) {
		return errors.New("the selected assignment changed")
	}
	if current.removed() {
		return nil
	}
	if current.confirmedAgentFailure() == "" {
		err := removalWithoutFailure(current)
		if clearErr := hc.label(ctx, current.Address, map[string]string{labelRemovedFailure: ""}); clearErr != nil {
			return errors.Join(err, fmt.Errorf("could not clear the removal record: %w", clearErr))
		}
		return err
	}
	return hc.endTerminal(ctx, current.Address)
}

func sameRemovalTarget(before, after terminal, record *runRecord) bool {
	return sameAssignment(before, after) && after.matchesAttempt(record) && before.Parent == after.Parent &&
		before.Labels["sxf-parent-id"] == after.Labels["sxf-parent-id"] &&
		before.Labels["sxf-name"] == after.Labels["sxf-name"]
}

func verifyRemovalTarget(ctx context.Context, hc hcClient, record *runRecord, target terminal) error {
	if err := verifyAssignmentTarget(ctx, hc, record, target); err != nil {
		return err
	}
	items, err := hc.listAll(ctx, map[string]string{
		labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-agent-id": target.agentID(),
	})
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.Address == target.Address {
			continue
		}
		earlier, err := hc.get(ctx, item.Address)
		if err != nil {
			return err
		}
		if !earlier.canHaveReplacement() || target.State != "live" && earlier.CreatedMS >= target.CreatedMS ||
			earlier.Labels["sxf-name"] != target.Labels["sxf-name"] ||
			earlier.Labels["sxf-parent-id"] != target.Labels["sxf-parent-id"] {
			return errors.New("ambiguous sub-agent identity; inspect with sxf agent status and ask for recovery")
		}
	}
	return nil
}

func checkRemovalDescendants(ctx context.Context, hc hcClient, record *runRecord, target terminal) error {
	if target.Labels["sxf-parent-id"] != "lead" {
		return nil
	}
	children, err := directAgents(ctx, hc, target, record, "")
	if err != nil {
		return fmt.Errorf("cannot verify delegated work for %s: %w. Inspect with sxf agent status", target.Labels["sxf-name"], err)
	}
	var unresolved []string
	for _, name := range slices.Sorted(maps.Keys(children)) {
		child := children[name]
		if child.resolvedForRemoval() {
			if err := verifyRemovalTarget(ctx, hc, record, child); err != nil {
				return fmt.Errorf("cannot verify delegated work for %s: %w. %s", name, err, inspectAgent(name))
			}
			continue
		}
		unresolved = append(unresolved, fmt.Sprintf("%s (%s)", name, child.observedAgentState()))
	}
	if len(unresolved) == 0 {
		return nil
	}
	name := target.Labels["sxf-name"]
	return fmt.Errorf("cannot remove %s while delegated work is unresolved: %s. Inspect with sxf agent read NAME or cancel a descendant with sxf agent stop NAME", name, strings.Join(unresolved, ", "))
}

func (t terminal) resolvedForRemoval() bool {
	if t.Labels[labelStopCascade] != "" || t.Status.State == "working" {
		return false
	}
	return t.removed() || t.taskState() == taskStopped ||
		t.hasCurrentReport() && t.Labels["sxf-outcome"] == "done" &&
			(t.State == "finished" || t.Status.State == "idle" || t.Status.State == "done")
}

func removalWithoutFailure(target terminal) error {
	name := target.Labels["sxf-name"]
	state := target.observedAgentState()
	if target.hasCurrentReport() {
		state += " (reported " + target.Labels["sxf-outcome"] + ")"
	}
	if detail := target.assignmentStatus(); detail != "" {
		return fmt.Errorf("cannot remove %s: %s, no confirmed failure. %s", name, state, detail)
	}
	return fmt.Errorf("cannot remove %s: %s, no confirmed failure. %s Check sxf agent status before retrying", name, state, inspectAgent(name))
}
