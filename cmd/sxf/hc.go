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
	labelIssue       = "issue"
	labelPhase       = "phase"
	labelWhere       = "where"
	labelLead        = "lead"
	labelVerdict     = "verdict"
	labelInterrupted = "interrupted"
	labelTranscript  = "transcript"
)

type hcClient struct {
	exec func(context.Context, string, string, ...string) (string, error)
}

func newHCClient() hcClient {
	return hcClient{exec: herdrCommand}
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
	Address, Name, Parent, Cwd, State string
}

type terminal struct {
	Address   string
	Name      string
	State     string
	Status    struct{ State, Msg, Kind string }
	Labels    map[string]string
	CreatedMS int64 `json:"created_ms"`
	Reported  bool
}

func (t terminal) humanWaitDetail() string {
	detail := strings.TrimSpace(t.Status.Kind + " " + t.Status.Msg)
	if detail == "" {
		return "no details reported"
	}
	return detail
}

func (h hcClient) call(ctx context.Context, args ...string) (string, error) {
	return h.exec(ctx, "", "hc", args...)
}

func (h hcClient) list(ctx context.Context, labels map[string]string) ([]listing, error) {
	out, err := h.call(ctx, append([]string{"ls", "--json"}, labelArgs("--label", labels)...)...)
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
	var children []terminal
	var problems []error
	for _, t := range terms {
		if t.State != "live" || t.Parent != parent {
			continue
		}
		if err := ctx.Err(); err != nil {
			problems = append(problems, fmt.Errorf("sub-agent %s: interruption state check skipped: %w", t.Address, err))
			continue
		}
		child, err := h.get(ctx, t.Address)
		if exitCode(err, 3) || exitCode(err, 11) {
			continue
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("sub-agent %s: could not check interruption state: %w", t.Address, err))
			continue
		}
		children = append(children, child)
	}
	return children, errors.Join(problems...)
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

func (h hcClient) run(ctx context.Context, name, cwd string, labels map[string]string, command []string) (string, error) {
	args := []string{"run", "--json", "--bg", "--outlive-parent", "--name", name, "--cwd", cwd}
	args = append(args, labelArgs("--label", labels)...)
	args = append(args, "--")
	out, err := h.call(ctx, append(args, command...)...)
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
	_, err := h.call(ctx, "send", address, message)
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

func (h hcClient) placeTab(ctx context.Context, address string) (bool, error) {
	out, err := h.exec(ctx, "", "herdr-app", "do", "terminal.keep", "--terminal", address, "--place", "tab")
	return strings.Contains(out, `"pane"`), err
}

type waitResult struct {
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
