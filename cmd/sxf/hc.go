package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	labelSpace          = "herdr.space"
	labelIssue          = "issue"
	labelPhase          = "phase"
	labelWhere          = "where"
	labelLead           = "lead"
	labelVerdict        = "verdict"
	labelStartupFailure = "sxf-startup-failure"
	labelInterrupted    = "interrupted"
	labelTranscript     = "transcript"
	labelRunID          = "sxf-run"
	labelAttempt        = "sxf-attempt"
)

const (
	doneVerdict    = "done"
	blockedVerdict = "blocked"
)

type verdictCommands struct{ Done, Blocked string }

func leadVerdictCommands() verdictCommands {
	return verdictCommands{
		Done:    "sxf agent done",
		Blocked: "sxf agent blocked '<reason>'",
	}
}

type hcClient struct {
	exec func(context.Context, string, []string, string, ...string) (string, error)
	env  []string
	core *checkoutCore
}

func newHCClient() hcClient {
	return hcClient{exec: herdrCommandEnv}
}

func newAgentHCClient() hcClient {
	return hcClient{exec: herdrCommandEnv, env: agentCoreEnvironment(os.Environ())}
}

func agentCoreEnvironment(env []string) []string {
	if socket := os.Getenv("HC_TERMINAL_SOCKET"); socket != "" && os.Getenv("HC_TERMINAL_ID") != "" {
		env = slices.DeleteFunc(env, func(entry string) bool { return strings.HasPrefix(entry, "HC_SOCKET=") })
		env = append(env, "HC_SOCKET="+socket)
	}
	return env
}

func labelArgs(flag string, labels map[string]string) []string {
	order := []string{labelIssue, labelPhase, labelWhere, labelLead, labelVerdict, labelInterrupted, labelTranscript}
	keys := slices.Sorted(maps.Keys(labels))
	slices.SortStableFunc(keys, func(a, b string) int {
		return cmp.Compare(slices.Index(order, a), slices.Index(order, b))
	})
	var args []string
	for _, key := range keys {
		if flag != "" {
			args = append(args, flag)
		}
		args = append(args, key+"="+labels[key])
	}
	return args
}

type listing struct {
	Address, Name, Parent, Cwd, State, Reason string
}

type terminal struct {
	Address       string
	Name          string
	Parent        string
	Cwd           string
	State         string
	Reason        string
	Argv          []string
	Status        struct{ State, Msg, Kind string }
	Foreground    struct{ Cwd string }
	Labels        map[string]string
	CreatedMS     int64 `json:"created_ms"`
	ExitCode      *int  `json:"exit_code"`
	Signal        *int
	DieWithParent bool `json:"die_with_parent"`
	Keep          bool
	Reported      bool
}

func lost(state, reason string) bool {
	return state == "finished" && (reason == "stopped_by_restart" || reason == "server_stop")
}

func (l listing) lost() bool { return lost(l.State, l.Reason) }

func (t terminal) lost() bool { return lost(t.State, t.Reason) }

func (l listing) liveOrLost() bool { return l.State == "live" || l.lost() }

func (t terminal) humanWaitDetail() string {
	detail := strings.TrimSpace(t.Status.Kind + " " + t.Status.Msg)
	if detail == "" {
		return "no details reported"
	}
	return detail
}

func (h hcClient) call(ctx context.Context, args ...string) (string, error) {
	return h.exec(ctx, "", h.env, "hc", args...)
}

func (h hcClient) list(ctx context.Context, labels map[string]string) ([]listing, error) {
	return h.listWith(ctx, []string{"ls", "--json"}, labels)
}

func (h hcClient) listAll(ctx context.Context, labels map[string]string) ([]listing, error) {
	return h.listWith(ctx, []string{"ls", "--all", "--json"}, labels)
}

func (h hcClient) listWith(ctx context.Context, args []string, labels map[string]string) ([]listing, error) {
	out, err := h.call(ctx, append(args, labelArgs("--label", labels)...)...)
	if err != nil {
		return nil, err
	}
	var result struct{ Terminals []listing }
	err = json.Unmarshal([]byte(out), &result)
	return result.Terminals, err
}

func (h hcClient) get(ctx context.Context, address string) (terminal, error) {
	var term terminal
	out, err := h.call(ctx, "get", address, "--json")
	if err == nil {
		err = json.Unmarshal([]byte(out), &term)
	}
	term.Address = address
	return term, err
}

func (h hcClient) children(ctx context.Context, parent string) ([]terminal, error) {
	terms, err := h.list(ctx, nil)
	if err != nil {
		return nil, err
	}
	return h.getEach(ctx, slices.DeleteFunc(terms, func(t listing) bool { return t.State != "live" || t.Parent != parent }))
}

func (h hcClient) getEach(ctx context.Context, terms []listing) ([]terminal, error) {
	var found []terminal
	var problems []error
	for _, t := range terms {
		if err := ctx.Err(); err != nil {
			problems = append(problems, fmt.Errorf("sub-agent %s: interruption state check skipped: %w", t.Address, err))
			continue
		}
		sub, err := h.get(ctx, t.Address)
		if exitCode(err, 3) || exitCode(err, 11) {
			continue
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("sub-agent %s: could not check interruption state: %w", t.Address, err))
			continue
		}
		sub.Parent = t.Parent
		found = append(found, sub)
	}
	return found, errors.Join(problems...)
}

const maxTerminalName = 32

func nextName(base string, terms []listing) string {
	used := map[string]bool{}
	for _, t := range terms {
		if t.State == "live" {
			used[t.Name] = true
		}
	}
	suffix := ""
	for n := 2; ; n++ {
		name := base[:min(len(base), maxTerminalName-len(suffix))] + suffix
		if !used[name] {
			return name
		}
		suffix = "-" + strconv.Itoa(n)
	}
}

type launch struct {
	name, cwd, parent       string
	noParent, dieWithParent bool
	labels                  map[string]string
	command                 []string
}

func (l launch) args() []string {
	var args []string
	if !l.dieWithParent || l.noParent {
		args = append(args, "--outlive-parent")
	}
	if l.parent != "" {
		args = append(args, "--parent", l.parent)
	}
	if l.noParent {
		args = append(args, "--no-parent")
	}
	if l.name != "" {
		args = append(args, "--name", l.name)
	}
	args = append(args, "--cwd", l.cwd)
	args = append(args, labelArgs("--label", l.labels)...)
	args = append(args, "--")
	return append(args, l.command...)
}

func (h hcClient) run(ctx context.Context, l launch) (string, error) {
	out, err := h.call(ctx, append([]string{"run", "--json", "--bg"}, l.args()...)...)
	if err != nil {
		return "", err
	}
	var term terminal
	if err := json.Unmarshal([]byte(out), &term); err != nil {
		return "", err
	}
	return term.Address, nil
}

func (h hcClient) label(ctx context.Context, address string, labels map[string]string) error {
	_, err := h.call(ctx, append([]string{"label", address}, labelArgs("", labels)...)...)
	return err
}

func (h hcClient) send(ctx context.Context, address, message string) error {
	args := []string{"send", address}
	if strings.HasPrefix(message, "-") {
		args = append(args, "--")
	}
	_, err := h.call(ctx, append(args, message)...)
	return err
}

type sendOutcome int

const (
	sendSubmitted sendOutcome = iota
	sendDidNotStart
	sendBlocked
	sendUnavailable
	sendUncertain
)

type herdrError struct{ Kind, Message, Hint string }

func (e herdrError) outputUnsettled(address string) bool {
	hint, _, _ := strings.Cut(e.Hint, ";")
	return e.Kind == "unavailable" && e.Message == address+" is still starting: its output has not settled" && hint == "nothing was typed"
}

func reportedHerdrError(err error) herdrError {
	var result struct{ Error herdrError }
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if err := json.Unmarshal(exit.Stderr, &result); err != nil {
			return herdrError{}
		}
	}
	return result.Error
}

func sendDetail(err error) string {
	reported := reportedHerdrError(err)
	if reported.Message != "" {
		if strings.HasPrefix(reported.Hint, "nothing was typed") {
			return reported.Message + " (nothing was typed)"
		}
		return reported.Message
	}
	return err.Error()
}

func classifySend(err error) sendOutcome {
	if err == nil {
		return sendSubmitted
	}
	_, lookupFailed := errors.AsType[*exec.Error](err)
	pathErr, pathFailed := errors.AsType[*os.PathError](err)
	switch {
	case lookupFailed, errors.Is(err, exec.ErrNotFound), errors.Is(err, exec.ErrDot), pathFailed && pathErr.Op == "fork/exec":
		return sendDidNotStart
	case exitCode(err, 9):
		return sendBlocked
	case exitCode(err, 3), exitCode(err, 11):
		return sendUnavailable
	case strings.HasPrefix(reportedHerdrError(err).Hint, "nothing was typed"):
		return sendUnavailable
	default:
		return sendUncertain
	}
}

func (h hcClient) interrupt(ctx context.Context, address string) (string, error) {
	out, err := h.call(ctx, "interrupt", address)
	if err != nil {
		return "", err
	}
	var result struct{ Outcome string }
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		return "", err
	}
	return result.Outcome, nil
}

func (h hcClient) releaseKeep(ctx context.Context, address string) error {
	_, err := h.call(ctx, "keep", address, "--off")
	return err
}

func (h hcClient) endTerminal(ctx context.Context, address string) error {
	out, err := h.call(ctx, "kill", address, "--json")
	if err != nil {
		return err
	}
	var result terminal
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		return err
	}
	if result.Address != address || result.State != "finished" {
		return errors.New("herdr did not confirm that the terminal ended")
	}
	return nil
}

type waitResult struct {
	ExitCode       *int `json:"exit_code"`
	Signal         *int
	Reason, Status string
	Turn           int
}

func (h hcClient) wait(ctx context.Context, address string, timeout time.Duration, anyChild bool) (waitResult, error) {
	args := []string{"wait", address}
	if anyChild {
		args = append(args, "--children", "any")
	}
	args = append(args, "--timeout", strconv.FormatInt(int64(timeout/time.Second), 10), "--json")
	out, err := h.call(ctx, args...)
	var result waitResult
	parseErr := json.Unmarshal([]byte(out), &result)
	if parseErr == nil && result.Reason != "" {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if parseErr != nil {
		return result, parseErr
	}
	return result, errors.New("hc wait returned no reason")
}
