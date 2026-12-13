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
	var hasInline, stdin bool
	for _, arg := range args {
		if arg == "--stdin" {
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

func agentCLI(args []string, hc hcClient, out *terminalOutput) error {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h")) {
		_, record, err := resolveAgent(context.Background(), hc)
		if err != nil {
			return err
		}
		out.plain("Lead operations: sxf agent done, sxf agent blocked. Use sxf agent <operation> --help for usage.")
		var roles []string
		for _, role := range record.Phase.Roles {
			roles = append(roles, role.Name)
		}
		if len(roles) == 0 {
			out.plain("Configured roles: none")
		} else {
			out.plain("Configured roles: " + strings.Join(roles, ", "))
		}
		return nil
	}
	if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") && (args[0] == "done" || args[0] == "blocked") {
		out.plain("usage: sxf agent " + args[0] + " [message | --stdin]\nUse --stdin to read multiline text. Messages are limited to 32,768 UTF-8 bytes; shorten a longer message or refer to a shared artifact. Blocked requires a reason.")
		return nil
	}
	switch args[0] {
	case "done", "blocked":
		message, err := agentMessage(args[1:], os.Stdin, args[0] == "blocked")
		if err != nil {
			return err
		}
		lead, _, err := resolveAgent(context.Background(), hc)
		if err != nil {
			return err
		}
		verdict := args[0]
		if verdict == "blocked" {
			verdict += ": " + message
		}
		return hc.label(context.Background(), lead.Address, map[string]string{labelVerdict: verdict, "sxf-report": message})
	default:
		return errors.New("usage: sxf agent done|blocked [message | --stdin]")
	}
}

func resolveAgent(ctx context.Context, hc hcClient) (terminal, *runRecord, error) {
	address := os.Getenv("HC_TERMINAL_ID")
	if address == "" {
		return terminal{}, nil, errors.New("no agent terminal association; run this command in the current lead terminal")
	}
	lead, err := hc.get(ctx, address)
	if err != nil {
		return terminal{}, nil, fmt.Errorf("cannot identify agent terminal: %w", err)
	}
	labels := lead.Labels
	root, kind, issue := labels["sxf-checkout"], labels["sxf-kind"], labels[labelIssue]
	number, numberErr := strconv.ParseUint(issue, 10, 64)
	if lead.State != "live" || labels[labelLead] != "true" || !filepath.IsAbs(root) || (kind != "ticket" && kind != "spec") || numberErr != nil || number == 0 || strconv.FormatUint(number, 10) != issue {
		return terminal{}, nil, errors.New("this terminal is not a current lead agent")
	}
	record, err := loadRunRecord(root, invocation{Kind: kind, Issue: issue})
	if err != nil {
		return terminal{}, nil, err
	}
	if record == nil || record.Completed || record.RunID != labels[labelRunID] || record.Attempt != labels[labelAttempt] || record.Phase.Name != labels[labelPhase] {
		return terminal{}, nil, errors.New("this lead belongs to a missing or stale run or phase")
	}
	terms, err := hc.list(ctx, map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, labelLead: "true"})
	if err != nil {
		return terminal{}, nil, err
	}
	if len(terms) != 1 || terms[0].Address != address {
		return terminal{}, nil, errors.New("ambiguous or unrelated lead terminal; inspect the run before reporting")
	}
	return lead, record, nil
}
