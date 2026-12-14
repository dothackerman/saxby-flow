package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
)

const (
	taskStopping     = "stopping"
	taskStopped      = "stopped"
	labelStopCascade = "sxf-stop-cascade"
)

func stopAgent(args []string, hc hcClient, out *terminalOutput) error {
	if len(args) != 1 || !agentNamePattern.MatchString(args[0]) {
		return errors.New("usage: sxf agent stop NAME")
	}
	ctx := context.Background()
	caller, record, depth, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if !canDelegate(depth) {
		return errors.New("you have no sub-agents to stop; ask your parent for help")
	}
	target, err := visibleAgent(ctx, hc, caller, record, depth, args[0])
	if err != nil {
		return err
	}
	lock, err := lockAgentCoordination(ctx, record)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	previousCaller := caller
	caller, current, depth, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if current.Attempt != record.Attempt || !canDelegate(depth) || !sameAssignment(previousCaller, caller) {
		return errors.New("agent scope changed; inspect status before retrying")
	}
	selected, err := visibleAgent(ctx, hc, caller, current, depth, args[0])
	if err != nil {
		return err
	}
	if !sameAssignment(target.terminal, selected.terminal) {
		return errors.New("the selected assignment changed; inspect status before retrying")
	}
	target = selected
	cascade := target.Labels["sxf-parent-id"] == "lead"
	var children map[string]terminal
	if cascade {
		children, err = directAgents(ctx, hc, target.terminal, record, "")
		if err != nil {
			return err
		}
	}
	if target.removed() {
		return fmt.Errorf("sub-agent %s was removed. %s", args[0], inspectAgent(args[0]))
	}
	if err := verifyAssignmentTarget(ctx, hc, record, target.terminal); err != nil {
		return err
	}
	for child := range maps.Values(children) {
		if child.removed() {
			continue
		}
		if err := verifyAssignmentTarget(ctx, hc, record, child); err != nil {
			return err
		}
	}
	latest, err := loadRunRecord(record.Checkout, invocation{Kind: record.Kind, Issue: record.Issue})
	if err != nil {
		return err
	}
	if latest == nil || latest.Completed || !caller.matchesAttempt(latest) {
		return errors.New("this agent belongs to a missing or stale run or phase")
	}
	if cascade {
		if err := hc.label(ctx, target.Address, map[string]string{labelStopCascade: "true"}); err != nil {
			return fmt.Errorf("could not record cancellation of %s: %w", args[0], err)
		}
	}
	var problems []error
	stop := func(name string, term terminal) {
		if err := stopAssignment(ctx, hc, term); err != nil {
			problems = append(problems, fmt.Errorf("%s: stop unresolved: %w", name, err))
			return
		}
		out.plain(name + ": stopped")
	}
	stop(args[0], target.terminal)
	for _, name := range slices.Sorted(maps.Keys(children)) {
		if child := children[name]; !child.removed() {
			stop(name, child)
		}
	}
	if len(problems) != 0 {
		return errors.Join(append(problems, fmt.Errorf("inspect with sxf agent status or sxf agent read NAME, then retry sxf agent stop %s", args[0]))...)
	}
	if cascade {
		if err := hc.label(ctx, target.Address, map[string]string{labelStopCascade: ""}); err != nil {
			return fmt.Errorf("could not finalize cancellation; retry sxf agent stop %s: %w", args[0], err)
		}
	}
	return nil
}

func verifyAssignmentTarget(ctx context.Context, hc hcClient, record *runRecord, term terminal) error {
	if term.State == "live" {
		return verifyCurrentSubAgent(ctx, hc, record, term)
	}
	items, err := hc.list(ctx, map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-agent-id": term.agentID()})
	if err != nil {
		return err
	}
	if term.State != "finished" || len(items) != 0 {
		return fmt.Errorf("ambiguous or stale agent terminal for %s; inspect status before retrying", term.Labels["sxf-name"])
	}
	return nil
}

func stopAssignment(ctx context.Context, hc hcClient, term terminal) error {
	if term.taskState() == taskStopped {
		return nil
	}
	if term.State == "live" {
		if err := hc.label(ctx, term.Address, map[string]string{labelTask: taskStopping}); err != nil {
			return fmt.Errorf("could not record the stop attempt: %w", err)
		}
		outcome, err := hc.interrupt(ctx, term.Address)
		if err != nil {
			return fmt.Errorf("could not confirm interruption: %w", err)
		}
		if outcome != "stopped" && outcome != "exited" {
			return fmt.Errorf("herdr returned %q", outcome)
		}
	}
	if err := hc.label(ctx, term.Address, map[string]string{labelTask: taskStopped, labelInterrupted: "", labelRemovedFailure: ""}); err != nil {
		return fmt.Errorf("could not record the confirmed stop: %w", err)
	}
	return nil
}

func sameAssignment(before, after terminal) bool {
	return before.Address == after.Address && before.agentID() == after.agentID() &&
		before.Labels[labelAssignment] == after.Labels[labelAssignment]
}

func (t terminal) cancelledAssignment() bool {
	return t.taskState() == taskStopped || t.taskState() == taskStopping || t.Labels[labelStopCascade] != ""
}

func (t terminal) canHaveReplacement() bool {
	return t.lost() || t.State == "finished" && t.taskState() == taskStopped
}

func reopenStoppedAgent(ctx context.Context, hc hcClient, out *terminalOutput, parent, old terminal) (terminal, error) {
	s := newPhaseSupervisor(hc, out, sleep)
	l, err := s.revival(ctx, old)
	if err != nil {
		return terminal{}, fmt.Errorf("could not revive stopped sub-agent %s: %w", old.Labels["sxf-name"], err)
	}
	l.parent = parent.Address
	address, err := s.startTerminal(ctx, l)
	if err != nil {
		return terminal{}, err
	}
	if err := s.awaitReady(ctx, address); err != nil {
		return terminal{}, fmt.Errorf("could not confirm readiness of revived sub-agent %s: %w", old.Labels["sxf-name"], err)
	}
	revived, err := hc.get(ctx, address)
	if err != nil {
		return terminal{}, err
	}
	if old.lost() {
		s.releaseRunLabels(ctx, old.Address)
	}
	return revived, nil
}
