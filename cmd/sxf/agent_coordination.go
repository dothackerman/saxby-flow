package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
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
	child, err := visibleAgent(ctx, hc, caller, record, depth, args[0])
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
	out.plain(fmt.Sprintf("Activity for %s (parent %s)", child.Labels["sxf-name"], child.parentName))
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
	children, err := visibleAgents(ctx, hc, caller, record, depth, "")
	if err != nil {
		return err
	}
	event, err := waitForAgents(ctx, hc, children, seconds)
	if err != nil {
		return fmt.Errorf("could not wait for sub-agent activity: %w", err)
	}
	switch event.Reason {
	case "none":
		out.plain("No active sub-agents to wait for; current status follows.")
	case "timeout":
		out.plain("Timed out waiting for activity; current status follows.")
	default:
		out.plain("Sub-agent activity; current status follows.")
	}
	return agentStatus(nil, hc, out)
}

func waitForAgents(ctx context.Context, hc hcClient, children map[string]visibleSubAgent, seconds int) (waitResult, error) {
	var addresses []string
	for _, child := range children {
		state := child.Status.State
		if child.removed() || child.taskState() == taskStopped || child.State != "live" || (state != "working" && child.taskState() == taskReported) {
			continue
		}
		if child.confirmedAgentFailure() != "" || child.taskState() == taskFailed || child.taskState() == taskNotSubmitted {
			continue
		}
		if state != "working" && state != "" {
			return waitResult{Reason: "status"}, nil
		}
		addresses = append(addresses, child.Address)
	}
	timeout := time.Duration(seconds) * time.Second
	switch len(addresses) {
	case 0:
		return waitResult{Reason: "none"}, nil
	case 1:
		return hc.wait(ctx, addresses[0], timeout, false)
	}
	type observation struct {
		event waitResult
		err   error
	}
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	observed := make(chan observation)
	for _, address := range addresses {
		go func() {
			event, err := hc.wait(waitCtx, address, timeout, false)
			observed <- observation{event, err}
		}()
	}
	result := observation{event: waitResult{Reason: "timeout"}}
	for range addresses {
		next := <-observed
		if result.err == nil && result.event.Reason == "timeout" && (next.err != nil || next.event.Reason != "timeout") {
			result = next
			cancel()
		}
	}
	return result.event, result.err
}

type visibleSubAgent struct {
	terminal
	parentName string
}

func visibleAgent(ctx context.Context, hc hcClient, caller terminal, record *runRecord, depth int, name string) (visibleSubAgent, error) {
	children, err := visibleAgents(ctx, hc, caller, record, depth, name)
	if err != nil {
		return visibleSubAgent{}, err
	}
	child, ok := children[name]
	if !ok {
		return visibleSubAgent{}, errors.New("no unique current sub-agent by that name within your scope")
	}
	if child.State == "live" {
		if err := verifyCurrentSubAgent(ctx, hc, record, child.terminal); err != nil {
			return visibleSubAgent{}, err
		}
	}
	return child, nil
}

func visibleAgents(ctx context.Context, hc hcClient, caller terminal, record *runRecord, depth int, name string) (map[string]visibleSubAgent, error) {
	parentName, directName := caller.Labels["sxf-name"], name
	if depth == 0 {
		parentName, directName = "lead agent", ""
	}
	direct, err := directAgents(ctx, hc, caller, record, directName)
	if err != nil {
		return nil, err
	}
	visible := make(map[string]visibleSubAgent, len(direct))
	for childName, child := range direct {
		if name == "" || childName == name {
			visible[childName] = visibleSubAgent{child, parentName}
		}
	}
	if depth == 0 {
		for childName, child := range direct {
			nested, err := directAgents(ctx, hc, child, record, name)
			if err != nil {
				return nil, err
			}
			for nestedName, investigator := range nested {
				if _, exists := visible[nestedName]; exists {
					return nil, errors.New("ambiguous sub-agent; ask for recovery")
				}
				visible[nestedName] = visibleSubAgent{investigator, childName}
			}
		}
	}
	ids := make(map[string]bool, len(visible))
	for _, child := range visible {
		id := child.agentID()
		if ids[id] {
			return nil, errors.New("ambiguous sub-agent; ask for recovery")
		}
		ids[id] = true
	}
	return visible, nil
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
	if child.State == "live" {
		if err := verifyCurrentSubAgent(ctx, hc, record, child); err != nil {
			return terminal{}, err
		}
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
		if !child.matchesAttempt(record) || child.Labels[labelPhase] == "" || child.Labels["sxf-parent-id"] != parentID || child.Labels["sxf-agent-id"] == "" || child.agentID() == "lead" || !agentNamePattern.MatchString(child.Labels["sxf-name"]) {
			continue
		}
		oldParent, err := hc.get(ctx, child.Parent)
		if err != nil {
			return nil, fmt.Errorf("cannot inspect sub-agent parent; ask for recovery: %w", err)
		}
		if oldParent.agentID() != parentID || !oldParent.matchesAttempt(record) || (oldParent.Address != caller.Address && !oldParent.canHaveReplacement()) {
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
	chosen, err := visibleAgents(ctx, hc, caller, record, depth, "")
	if err != nil {
		return err
	}
	if len(chosen) == 0 {
		out.plain("No sub-agents.")
	}
	for _, name := range slices.Sorted(maps.Keys(chosen)) {
		child := chosen[name]
		state := child.observedAgentState()
		line := name + ": " + state
		if child.Labels[labelStopCascade] != "" {
			line += " (cancellation pending)"
		}
		if task := child.Labels[labelTask]; task != "" && task != taskStopped {
			line += " (task " + task + ")"
		}
		line += " (parent " + child.parentName + ")"
		if delivery := child.assignmentStatus(); delivery != "" {
			line += "\n" + delivery
		}
		if child.removed() {
			line += "\nRemoved after confirmed agent failure: " + child.Labels[labelRemovedFailure] + ". " + inspectAgent(name)
		} else if failure := child.confirmedAgentFailure(); failure != "" {
			line += "\nConfirmed agent failure: " + failure + ". " + inspectAgent(child.Labels["sxf-name"])
		} else if state == "blocked" {
			line += "\nHarness blocker: " + child.humanWaitDetail() + ". " + inspectAgent(child.Labels["sxf-name"])
		}
		var history strings.Builder
		for _, key := range child.reportHistory() {
			history.WriteString("\nPrevious report: ")
			history.WriteString(child.Labels[key])
		}
		line += history.String()
		if outcome := child.Labels["sxf-outcome"]; outcome != "" {
			switch {
			case child.Labels[labelReportState] == reportAttempted:
				line += "\nReport (submission unconfirmed): " + outcome
			case child.Labels[labelReportState] == reportRecorded:
				line += "\nReport (notification not submitted): " + outcome
			case child.Labels[labelReportState] == reportRetained:
				line += "\nReport (retained after phase completion): " + outcome
			case child.hasCurrentReport() || child.taskState() == taskStopped:
				line += "\nReport: " + outcome
			default:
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

func (t terminal) observedAgentState() string {
	switch {
	case t.removed():
		return "removed"
	case t.taskState() == taskStopped:
		return "stopped"
	case t.lost():
		return "lost (" + t.Reason + ")"
	case t.State != "live" && t.Reason != "":
		return t.Reason
	case t.State != "live":
		return "finished"
	case t.Status.State == "":
		return "no status reported"
	case t.Status.State == "done":
		return "idle"
	default:
		return t.Status.State
	}
}

func sendAgentMessage(args []string, hc hcClient, out *terminalOutput) error {
	var to string
	var reply bool
	if len(args) > 0 {
		switch args[0] {
		case "--to":
			if len(args) < 2 || !agentNamePattern.MatchString(args[1]) {
				return errors.New("--to requires a sub-agent name")
			}
			to, args = args[1], args[2:]
		case "--lead":
			reply, args = true, args[1:]
		}
	}
	if len(args) > 0 && strings.HasPrefix(args[0], "--") && args[0] != "--" && args[0] != "--stdin" {
		return fmt.Errorf("unknown message option %q; put -- before a literal message that starts with --", args[0])
	}
	message, err := agentMessage(args, os.Stdin, true)
	if err != nil {
		return err
	}
	ctx := context.Background()
	caller, record, _, _, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	lock, err := lockAgentCoordination(ctx, record)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	previous := caller
	caller, current, depth, parent, err := resolveCaller(ctx, hc)
	if err != nil {
		return err
	}
	if record.Attempt != current.Attempt || !sameAssignment(previous, caller) {
		return errors.New("agent assignment changed; check status before messaging")
	}
	if caller.cancelledAssignment() || parent.cancelledAssignment() {
		return errors.New("this assignment was cancelled; ask your parent for a new assignment")
	}
	if depth == 0 && to == "" {
		return errors.New("use sxf agent message --to NAME to contact a sub-agent")
	}
	if depth != 0 && to != "" {
		return errors.New("only the lead can use sxf agent message --to NAME")
	}
	recipient, destination := parent, "your parent"
	name := caller.Labels["sxf-name"]
	text := fmt.Sprintf("Sub-agent %s update:\n%s", name, message)
	switch {
	case to != "":
		child, err := visibleAgent(ctx, hc, caller, record, depth, to)
		if err != nil {
			return err
		}
		if child.Labels["sxf-parent-id"] != "lead" {
			parent, err := directAgent(ctx, hc, caller, record, child.parentName)
			if err != nil {
				return err
			}
			if parent.Labels[labelStopCascade] != "" {
				return fmt.Errorf("cannot deliver a question to %s while its cancellation is pending", to)
			}
		}
		recipient, destination = child.terminal, child.Labels["sxf-name"]
		text = "Lead agent question:\n" + message + "\n\nReply with `sxf agent message --lead 'your reply'`."
	case reply:
		recipient, err = currentLead(ctx, hc, record)
		if err != nil {
			return err
		}
		destination = "the lead"
		text = fmt.Sprintf("Sub-agent %s reply to the lead:\n%s", name, message)
	}
	if recipient.cancelledAssignment() {
		return fmt.Errorf("cannot deliver message to %s because the assignment is stopped or stopping", destination)
	}
	if recipient.removed() {
		return fmt.Errorf("cannot deliver message to %s because the sub-agent was removed. %s", destination, inspectAgent(destination))
	}
	if recipient.State != "live" {
		return fmt.Errorf("cannot deliver message to %s because the terminal has exited", destination)
	}
	if err := recipient.acceptsMessage(); err != nil {
		return err
	}
	current, err = loadRunRecord(record.Checkout, invocation{Kind: record.Kind, Issue: record.Issue})
	if err != nil {
		return err
	}
	if current == nil || current.Completed || !caller.matchesAttempt(current) {
		return errors.New("this agent belongs to a missing or stale run or phase")
	}
	if err := hc.send(ctx, recipient.Address, text); err != nil {
		if classifySend(err) == sendUncertain {
			return fmt.Errorf("message delivery to %s is uncertain; check activity before retrying: %w", destination, err)
		}
		return fmt.Errorf("could not deliver message to %s: %w", destination, err)
	}
	out.plain(fmt.Sprintf("Message submitted to %s. Check activity for a response.", destination))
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
	lock, err := lockAgentCoordination(ctx, record)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err := checkDelegatingAssignment(ctx, hc, caller, record); err != nil {
		return err
	}
	child, err := directAgent(ctx, hc, caller, record, args[0])
	if err != nil {
		return err
	}
	if child.removed() {
		return fmt.Errorf("sub-agent %s was removed. Start a replacement with a new name. %s", args[0], inspectAgent(args[0]))
	}
	if child.Labels[labelStopCascade] != "" || child.taskState() == taskStopping {
		return fmt.Errorf("cancellation of %s is pending; finish it with sxf agent stop %s", args[0], args[0])
	}
	if child.taskState() == taskStopped {
		if child.State == "finished" {
			child, err = reopenStoppedAgent(ctx, hc, out, caller, child)
			if err != nil {
				return err
			}
		}
		if child.State != "live" || child.Status.State != "done" && child.Status.State != "idle" {
			return fmt.Errorf("sub-agent %s needs a live, idle terminal for a new assignment. %s", args[0], inspectAgent(args[0]))
		}
	} else if err := child.acceptsMessage(); err != nil {
		return err
	}
	previous := child.Labels[labelTask]
	assignment, err := newIdentity()
	if err != nil {
		return err
	}
	if err := hc.label(ctx, child.Address, map[string]string{labelTask: taskSending, labelAssignment: assignment, labelFailureNotice: "", labelReportState: "", labelRemovedFailure: ""}); err != nil {
		return fmt.Errorf("follow-up was not sent: %w", err)
	}
	if err := hc.send(ctx, child.Address, message); err != nil {
		if classifySend(err) == sendUncertain {
			return fmt.Errorf("follow-up delivery is uncertain; inspect the sub-agent before retrying: %w", err)
		}
		if labelErr := hc.label(ctx, child.Address, map[string]string{labelTask: previous, labelAssignment: child.Labels[labelAssignment], labelFailureNotice: child.Labels[labelFailureNotice], labelReportState: child.Labels[labelReportState]}); labelErr != nil {
			return errors.Join(fmt.Errorf("follow-up was not sent: %w", err), labelErr)
		}
		return fmt.Errorf("follow-up was not sent: %w", err)
	}
	if err := hc.label(ctx, child.Address, map[string]string{labelTask: taskSubmitted, labelTaskDetail: ""}); err != nil {
		return fmt.Errorf("follow-up was submitted but tracking failed; inspect before retrying: %w", err)
	}
	out.plain("Follow-up submitted; check activity to see whether the sub-agent acted on it.")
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

func sameAssignment(before, after terminal) bool {
	return before.Address == after.Address && before.agentID() == after.agentID() &&
		before.Labels[labelAssignment] == after.Labels[labelAssignment]
}
