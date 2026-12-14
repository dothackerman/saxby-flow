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

const (
	agentStatusDescription = "List direct sub-agent status, delivery evidence and reports."
	agentReadDescription   = "Read recent activity of a direct sub-agent."
)

func agentCLI(args []string, hc hcClient, out *terminalOutput) error {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h")) {
		_, record, depth, _, err := resolveCaller(context.Background(), hc)
		if err != nil {
			return err
		}
		out.plain("usage: sxf agent <command> [options]\n\nAvailable commands:")
		if depth == 0 {
			out.plain(`  done     Report the phase as done.
  blocked  Report the phase as blocked.`)
		} else {
			out.plain(`  done     Report completion to your parent.
  blocked  Report a blocker to your parent.
  message  Send a progress update to your parent.`)
		}
		if canDelegate(depth) {
			out.plain(`  start    Start a direct sub-agent.
  send     Send a follow-up to a direct sub-agent.
  wait     Wait for direct sub-agent activity.
  status   ` + agentStatusDescription + "\n  read     " + agentReadDescription)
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
			out.plain("usage: sxf agent send NAME (message | --stdin)\nSend a follow-up after the original assignment is submitted. Inspect activity to see whether the sub-agent acted on it.")
		case "message":
			out.plain("usage: sxf agent message (message | --stdin)\nSend a progress update to your immediate parent. A sub-agent parent must have a confirmed assignment.")
		case "wait":
			out.plain("usage: sxf agent wait [--timeout SECONDS]\nWait for direct sub-agent activity and show current delivery evidence, failures and reports.")
		case "status":
			out.plain("usage: sxf agent status\n" + agentStatusDescription)
		case "read":
			out.plain("usage: sxf agent read NAME\n" + agentReadDescription)
		default:
			return errors.New("unknown operation; see sxf agent --help")
		}
		return nil
	}
	switch args[0] {
	case "start":
		return startAgent(args[1:], hc, out)
	case "send":
		return sendAgentFollowup(args[1:], hc, out)
	case "status":
		return agentStatus(args[1:], hc, out)
	case "wait":
		return agentWait(args[1:], hc, out)
	case "read":
		return agentRead(args[1:], hc, out)
	case "message":
		message, err := agentMessage(args[1:], os.Stdin, true)
		if err != nil {
			return err
		}
		caller, _, depth, parent, err := resolveCaller(context.Background(), hc)
		if err != nil {
			return err
		}
		if depth == 0 {
			return errors.New("the lead has no parent; address a direct sub-agent instead")
		}
		if err := parent.acceptsMessage(); err != nil {
			return err
		}
		text := fmt.Sprintf("Sub-agent %s update:\n%s", caller.Labels["sxf-name"], message)
		if err := hc.send(context.Background(), parent.Address, text); err != nil {
			if classifySend(err) == sendUncertain {
				return fmt.Errorf("update delivery is uncertain; ask your parent to inspect before retrying: %w", err)
			}
			return fmt.Errorf("could not deliver update to parent: %w", err)
		}
		out.plain("Update submitted; your parent may not have read it yet.")
		return nil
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
			taskLock, err := lockAgentTask(record, caller.Labels["sxf-agent-id"])
			if err != nil {
				return err
			}
			defer func() { _ = taskLock.Close() }()
			caller, _, depth, parent, err := resolveCaller(context.Background(), hc)
			if err != nil {
				return err
			}
			if depth == 0 {
				return errors.New("agent relationship changed; retry after recovery")
			}
			if err := parent.acceptsMessage(); err != nil {
				return err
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
	record, err := loadRunRecord(root, invocation{Kind: kind, Issue: issue})
	if err != nil {
		return terminal{}, nil, 0, terminal{}, err
	}
	if record == nil || record.Completed || record.RunID != labels[labelRunID] || record.Attempt != labels[labelAttempt] || record.Phase.Name != labels[labelPhase] {
		return terminal{}, nil, 0, terminal{}, errors.New("this agent belongs to a missing or stale run or phase")
	}
	leads, err := hc.list(ctx, map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, labelLead: "true"})
	if err != nil {
		return terminal{}, nil, 0, terminal{}, err
	}
	if len(leads) != 1 {
		return terminal{}, nil, 0, terminal{}, errors.New("ambiguous or unrelated lead terminal; inspect the run")
	}
	if labels[labelLead] != "true" {
		id := labels["sxf-agent-id"]
		if id == "" {
			return terminal{}, nil, 0, terminal{}, errors.New("invalid agent identity; ask your parent for help")
		}
		matches, err := hc.list(ctx, map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-agent-id": id})
		if err != nil {
			return terminal{}, nil, 0, terminal{}, err
		}
		if len(matches) != 1 || matches[0].Address != caller.Address {
			return terminal{}, nil, 0, terminal{}, errors.New("ambiguous or stale agent terminal; ask for recovery")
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
		if (oldParent.State != "live" && !oldParent.lost()) || id != current.Labels["sxf-parent-id"] || !oldParent.matchesAttempt(record) {
			return terminal{}, nil, 0, terminal{}, errors.New("missing or unrelated parent; ask for recovery")
		}
		candidates := leads
		if id != "lead" {
			candidates, err = hc.list(ctx, map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-agent-id": id})
			if err != nil {
				return terminal{}, nil, 0, terminal{}, err
			}
		}
		if len(candidates) != 1 {
			return terminal{}, nil, 0, terminal{}, errors.New("missing or ambiguous current parent; ask for recovery")
		}
		parent, err := hc.get(ctx, candidates[0].Address)
		if err != nil {
			return terminal{}, nil, 0, terminal{}, fmt.Errorf("cannot identify current parent: %w", err)
		}
		if oldParent.State == "live" && oldParent.Address != parent.Address || parent.State != "live" || parent.agentID() != id || !parent.matchesAttempt(record) {
			return terminal{}, nil, 0, terminal{}, errors.New("missing or unrelated current parent; ask for recovery")
		}
		if depth == 0 {
			immediate = parent
		}
		current = parent
		depth++
	}
	if current.Address != leads[0].Address {
		return terminal{}, nil, 0, terminal{}, errors.New("ambiguous or unrelated lead terminal; inspect the run")
	}
	return caller, record, depth, immediate, nil
}
