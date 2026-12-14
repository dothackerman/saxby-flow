package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxAgentMessage = 32768

func agentMessage(args []string, input io.Reader, required bool) (string, error) {
	var inline string
	var hasInline, stdin, literal bool
	for _, arg := range args {
		if !literal && !stdin && !hasInline && arg == "--" {
			literal = true
			continue
		}
		if !literal && arg == "--stdin" {
			if stdin {
				return "", errors.New("--stdin may only be supplied once")
			}
			stdin = true
		} else {
			if hasInline {
				return "", errors.New("supply one literal message or --stdin")
			}
			inline, hasInline = arg, true
		}
	}
	if stdin && hasInline {
		return "", errors.New("cannot combine a literal message with --stdin")
	}
	if stdin {
		data, err := io.ReadAll(io.LimitReader(input, maxAgentMessage+1))
		if err != nil {
			return "", fmt.Errorf("cannot read message: %w", err)
		}
		inline = string(data)
	}
	if len(inline) > maxAgentMessage {
		return "", errors.New("message exceeds 32,768 bytes; shorten it or refer to a shared artifact")
	}
	if !utf8.ValidString(inline) {
		return "", errors.New("message must be valid UTF-8")
	}
	if required && strings.TrimSpace(inline) == "" {
		return "", errors.New("a non-empty message is required")
	}
	return inline, nil
}

func agentInspectionScope(depth int) string {
	if depth == 0 {
		return "sub-agents at either depth"
	}
	return "direct sub-agents"
}

func agentCLI(args []string, hc hcClient, out *terminalOutput) error {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h")) {
		_, record, depth, _, err := resolveCaller(context.Background(), hc)
		if err != nil {
			return err
		}
		out.plain("usage: sxf agent <command> [options]\n\nAvailable commands:")
		if depth == 0 {
			out.plain(`  done     Report the phase as done.
  blocked  Report the phase as blocked.
  message  Ask sub-agents at either depth a question with --to NAME.`)
		} else {
			out.plain(`  done     Report completion to your parent.
  blocked  Report a blocker to your parent.
  message  Send progress to your parent or reply to the lead with --lead.`)
		}
		if canDelegate(depth) {
			scope := agentInspectionScope(depth)
			out.plain(`  start    Start a direct sub-agent.
  send     Assign follow-up work to a direct sub-agent.`)
			out.plain("  wait     Wait for activity from " + scope + ".\n  status   List status and reports for " + scope + ".\n  read     Read recent activity from " + scope + ".\n  stop     Cancel assignments and their delegated work for " + scope + ".")
			out.plain("  remove   Retire confirmed failures among " + scope + " and keep their history.")
		}
		if canUseRoles(depth) {
			var roles []string
			for _, role := range record.Phase.Roles {
				roles = append(roles, role.Name)
			}
			if len(roles) == 0 {
				roles = append(roles, "none")
			}
			out.plain("\nConfigured roles: " + strings.Join(roles, ", "))
		}
		out.plain("\nUse sxf agent <command> --help for usage.")
		return nil
	}
	if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") && args[0] == "start" {
		_, _, depth, _, err := resolveCaller(context.Background(), hc)
		selection := "--model MODEL --effort EFFORT"
		switch {
		case err != nil:
			out.plain("Run this command in an agent terminal to check available launch options.")
		case !canDelegate(depth):
			out.plain(agentDelegationDisabled)
			return nil
		case canUseRoles(depth):
			selection = "(--role ROLE | " + selection + ")"
		}
		out.plain("usage: sxf agent start " + selection + " [--name NAME] [--cwd DIRECTORY] (task | --stdin)\nTasks are limited to 32,768 UTF-8 bytes. Start prints the sub-agent name and waits for readiness before submitting its assignment. Inspect with sxf agent read NAME before retrying an uncertain submission.")
		return nil
	}
	if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") && (args[0] == "done" || args[0] == "blocked") {
		out.plain("usage: sxf agent " + args[0] + " [message | --stdin]\nUse --stdin to read multiline text. Messages are limited to 32,768 UTF-8 bytes; shorten a longer message or refer to a shared artifact. Blocked requires a reason.")
		return nil
	}
	if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
		switch args[0] {
		case "send":
			out.plain("usage: sxf agent send NAME (message | --stdin)\nAssign follow-up work to a direct sub-agent after its original assignment is submitted. Send a new assignment to reuse a stopped sub-agent. Inspect activity to see whether the sub-agent acted on it.")
		case "message", "wait", "status", "read", "stop", "remove":
			return agentCoordinationHelp(args[0], hc, out)
		default:
			return errors.New("unknown operation; see sxf agent --help")
		}
		return nil
	}
	switch args[0] {
	case "start":
		return startAgent(args[1:], hc, out)
	case "stop":
		return stopAgent(args[1:], hc, out)
	case "remove":
		return removeAgent(args[1:], hc, out)
	case "send":
		return sendAgentFollowup(args[1:], hc, out)
	case "status":
		return agentStatus(args[1:], hc, out)
	case "wait":
		return agentWait(args[1:], hc, out)
	case "read":
		return agentRead(args[1:], hc, out)
	case "message":
		return sendAgentMessage(args[1:], hc, out)
	case "done", "blocked":
		message, err := agentMessage(args[1:], os.Stdin, args[0] == "blocked")
		if err != nil {
			return err
		}
		caller, record, depth, _, err := resolveCaller(context.Background(), hc)
		if err != nil {
			return err
		}
		if depth > 0 {
			lock, err := lockAgentCoordination(context.Background(), record)
			if err != nil {
				return err
			}
			defer func() { _ = lock.Close() }()
			previous := caller
			caller, _, depth, parent, err := resolveCaller(context.Background(), hc)
			if err != nil {
				return err
			}
			if depth == 0 || !sameAssignment(previous, caller) {
				return errors.New("agent assignment changed; check status before reporting")
			}
			if caller.cancelledAssignment() || parent.cancelledAssignment() {
				return errors.New("this assignment was cancelled; ask your parent for a new assignment")
			}
			if parent.State != "live" {
				return errors.New("missing or unrelated current parent; ask for recovery")
			}
			if parent.taskState() != "" {
				if err := parent.acceptsMessage(); err != nil {
					return err
				}
			}
			text := fmt.Sprintf("Sub-agent %s: %s", caller.Labels["sxf-name"], args[0])
			if message != "" {
				text += "\n" + message
			}
			report := map[string]string{"sxf-outcome": args[0], "sxf-report": message, "sxf-report-state": "preparing"}
			finished := map[string]string{"sxf-report-state": "submitted"}
			switch caller.taskState() {
			case "", taskSubmitted, taskReported:
				report[labelTask] = taskSending
				finished = map[string]string{labelTask: taskReported, "sxf-report-state": ""}
			}
			if err := hc.label(context.Background(), caller.Address, report); err != nil {
				return fmt.Errorf("report was not sent because its content could not be recorded: %w", err)
			}
			if err := hc.send(context.Background(), parent.Address, text); err != nil {
				if classifySend(err) == sendUncertain {
					return fmt.Errorf("report delivery is uncertain; ask your parent to inspect before retrying: %w", err)
				}
				return fmt.Errorf("could not deliver report to parent: %w", err)
			}
			if err := hc.label(context.Background(), caller.Address, finished); err != nil {
				return fmt.Errorf("report was delivered but tracking could not be recorded; do not resend: %w", err)
			}
			out.plain("Report submitted; your parent may not have read it yet.")
			return nil
		}
		lead := caller
		verdict := args[0]
		if verdict == "blocked" {
			verdict += ": " + message
		}
		return hc.label(context.Background(), lead.Address, map[string]string{labelVerdict: verdict, "sxf-report": message})
	default:
		return errors.New("unknown operation; see sxf agent --help")
	}
}

func agentCoordinationHelp(operation string, hc hcClient, out *terminalOutput) error {
	_, _, depth, _, err := resolveCaller(context.Background(), hc)
	if err != nil {
		return err
	}
	if operation == "message" {
		if depth == 0 {
			out.plain("usage: sxf agent message --to NAME (message | --stdin)\nAsk a question of a sub-agent at either depth in this phase attempt.")
		} else {
			out.plain("usage: sxf agent message (message | --stdin)\nSend progress to your immediate parent.\n\nusage: sxf agent message --lead (message | --stdin)\nReply directly to the lead agent.")
		}
		out.plain("Messages leave assignments and reports intact. A sub-agent can receive messages after its original assignment is submitted.")
		return nil
	}
	if !canDelegate(depth) {
		if operation == "stop" || operation == "remove" {
			out.plain("You have no sub-agents to " + operation + ".")
			return nil
		}
		out.plain("You have no sub-agents to inspect.")
		return nil
	}
	scope := agentInspectionScope(depth)
	switch operation {
	case "wait":
		out.plain("usage: sxf agent wait [--timeout SECONDS]\nWait for activity from " + scope + " and show delivery evidence, failures and reports.")
	case "status":
		out.plain("usage: sxf agent status\nList status, delivery evidence, failures and reports for " + scope + ".")
	case "read":
		out.plain("usage: sxf agent read NAME\nRead recent activity from " + scope + ".")
	case "stop":
		out.plain("usage: sxf agent stop NAME\nCancel an assignment and its delegated work. You can stop " + scope + ". Use status or read to inspect an unresolved stop, then retry it.")
	case "remove":
		out.plain("usage: sxf agent remove NAME\nRetire confirmed failures among " + scope + " once their delegated work is resolved. Use status or read to inspect the work, and stop to cancel a descendant explicitly. Removed names and history remain available for this phase attempt.")
	}
	return nil
}

func (t terminal) matchesAttempt(record *runRecord) bool {
	l := t.Labels
	if l[labelRunID] != record.RunID || l[labelAttempt] != record.Attempt || l["sxf-checkout"] != record.Checkout || l["sxf-kind"] != record.Kind {
		return false
	}
	if t.lost() && l[labelPhase] == "" {
		return l[labelIssue] == "" || l[labelIssue] == record.Issue
	}
	return l[labelPhase] == record.Phase.Name && l[labelIssue] == record.Issue
}

func (t terminal) agentID() string {
	if t.Labels[labelLead] == "true" {
		return "lead"
	}
	return t.Labels["sxf-agent-id"]
}

func currentLead(ctx context.Context, hc hcClient, record *runRecord) (terminal, error) {
	leads, err := hc.list(ctx, map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, labelLead: "true"})
	if err != nil {
		return terminal{}, err
	}
	if len(leads) != 1 {
		return terminal{}, errors.New("ambiguous or unrelated lead terminal; inspect the run")
	}
	lead, err := hc.get(ctx, leads[0].Address)
	if err != nil {
		return terminal{}, err
	}
	if lead.State != "live" || lead.Labels[labelLead] != "true" || !lead.matchesAttempt(record) {
		return terminal{}, errors.New("ambiguous or unrelated lead terminal; inspect the run")
	}
	return lead, nil
}

func verifyCurrentSubAgent(ctx context.Context, hc hcClient, record *runRecord, candidate terminal) error {
	id := candidate.Labels["sxf-agent-id"]
	if id == "" || id == "lead" {
		return errors.New("invalid agent identity; ask for recovery")
	}
	matches, err := hc.list(ctx, map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-agent-id": id})
	if err != nil {
		return err
	}
	if len(matches) != 1 || matches[0].Address != candidate.Address || matches[0].State != "live" {
		return errors.New("ambiguous or stale agent terminal; ask for recovery")
	}
	return nil
}

func resolveCaller(ctx context.Context, hc hcClient) (terminal, *runRecord, int, terminal, error) {
	address := os.Getenv("HC_TERMINAL_ID")
	if address == "" {
		return terminal{}, nil, 0, terminal{}, errors.New("no agent terminal association; run this command in an agent terminal")
	}
	caller, err := hc.get(ctx, address)
	if err != nil {
		return terminal{}, nil, 0, terminal{}, fmt.Errorf("cannot identify agent terminal: %w", err)
	}
	labels := caller.Labels
	root, kind, issue := labels["sxf-checkout"], labels["sxf-kind"], labels[labelIssue]
	number, numberErr := strconv.ParseUint(issue, 10, 64)
	if caller.State != "live" || !filepath.IsAbs(root) || (kind != "ticket" && kind != "spec") || numberErr != nil || number == 0 || strconv.FormatUint(number, 10) != issue {
		return terminal{}, nil, 0, terminal{}, errors.New("this terminal is not a current run agent")
	}
	if caller.removed() {
		return terminal{}, nil, 0, terminal{}, errors.New("this sub-agent was removed; ask your parent for help")
	}
	record, err := loadRunRecord(root, invocation{Kind: kind, Issue: issue})
	if err != nil {
		return terminal{}, nil, 0, terminal{}, err
	}
	if record == nil || record.Completed || record.RunID != labels[labelRunID] || record.Attempt != labels[labelAttempt] || record.Phase.Name != labels[labelPhase] {
		return terminal{}, nil, 0, terminal{}, errors.New("this agent belongs to a missing or stale run or phase")
	}
	lead, err := currentLead(ctx, hc, record)
	if err != nil {
		return terminal{}, nil, 0, terminal{}, err
	}
	if labels[labelLead] != "true" {
		if err := verifyCurrentSubAgent(ctx, hc, record, caller); err != nil {
			return terminal{}, nil, 0, terminal{}, err
		}
	}
	current := caller
	var immediate terminal
	depth := 0
	for current.Labels[labelLead] != "true" {
		if depth >= 2 || current.Parent == "" || current.Labels["sxf-agent-id"] == "" || current.Labels["sxf-parent-id"] == "" {
			return terminal{}, nil, 0, terminal{}, errors.New("invalid agent relationship; ask your parent for help")
		}
		oldParent, err := hc.get(ctx, current.Parent)
		if err != nil {
			return terminal{}, nil, 0, terminal{}, fmt.Errorf("cannot identify immediate parent: %w", err)
		}
		id := oldParent.agentID()
		if id != current.Labels["sxf-parent-id"] || !oldParent.matchesAttempt(record) {
			return terminal{}, nil, 0, terminal{}, errors.New("missing or unrelated parent; ask for recovery")
		}
		parent := lead
		if id != "lead" {
			parent, err = currentSubAgentParent(ctx, hc, record, oldParent, id)
			if err != nil {
				return terminal{}, nil, 0, terminal{}, err
			}
		}
		if (oldParent.Address != parent.Address && !oldParent.canHaveReplacement()) || parent.agentID() != id || !parent.matchesAttempt(record) {
			return terminal{}, nil, 0, terminal{}, errors.New("missing or unrelated current parent; ask for recovery")
		}
		if depth == 0 {
			immediate = parent
		}
		current = parent
		depth++
	}
	if current.Address != lead.Address {
		return terminal{}, nil, 0, terminal{}, errors.New("ambiguous or unrelated lead terminal; inspect the run")
	}
	return caller, record, depth, immediate, nil
}

func currentSubAgentParent(ctx context.Context, hc hcClient, record *runRecord, oldParent terminal, id string) (terminal, error) {
	filter := map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-agent-id": id}
	candidates, err := hc.list(ctx, filter)
	if err != nil {
		return terminal{}, err
	}
	if len(candidates) == 0 && oldParent.State == "finished" {
		filter[labelPhase] = record.Phase.Name
		candidates, err = hc.listAll(ctx, filter)
		if err != nil {
			return terminal{}, err
		}
	}
	if len(candidates) != 1 {
		return terminal{}, errors.New("missing or ambiguous current parent; ask for recovery")
	}
	parent, err := hc.get(ctx, candidates[0].Address)
	if err != nil {
		return terminal{}, fmt.Errorf("cannot identify current parent: %w", err)
	}
	if parent.State != "live" && (parent.State != "finished" || parent.lost()) {
		return terminal{}, errors.New("missing or unrelated current parent; ask for recovery")
	}
	return parent, nil
}
