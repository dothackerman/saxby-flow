package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type herdr struct {
	exec  func(context.Context, string, string, ...string) (string, error)
	pause func(context.Context, time.Duration) error
}

type terminal struct {
	Address, Name, Parent, Cwd, State string
	Status                            struct{ State, Msg, Kind string }
	Labels                            map[string]string
	CreatedMS                         int64 `json:"created_ms"`
	Reported                          bool
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (h herdr) hc(ctx context.Context, args ...string) (string, error) {
	return h.exec(ctx, "", "hc", args...)
}

func (h herdr) list(ctx context.Context, filters ...string) ([]terminal, error) {
	out, err := h.hc(ctx, append([]string{"ls", "--json"}, filters...)...)
	if err != nil {
		return nil, err
	}
	var result struct{ Terminals []terminal }
	err = json.Unmarshal([]byte(out), &result)
	return result.Terminals, err
}

func (h herdr) get(ctx context.Context, address string) (terminal, error) {
	var term terminal
	out, err := h.hc(ctx, "get", address, "--json")
	if err == nil {
		err = json.Unmarshal([]byte(out), &term)
	}
	term.Address = address
	return term, err
}

func (h herdr) children(ctx context.Context, parent string) ([]terminal, error) {
	terms, err := h.list(ctx)
	if err != nil {
		return nil, err
	}
	var children []terminal
	var problems []error
	for _, t := range terms {
		if t.State != "live" || t.Parent != parent {
			continue
		}
		child, err := h.get(ctx, t.Address)
		if exitCode(err, 3) || exitCode(err, 11) {
			continue
		}
		if err != nil {
			problems = append(problems, err)
			continue
		}
		children = append(children, child)
	}
	return children, errors.Join(problems...)
}

func nextName(base string, terms []terminal) string {
	used := map[string]bool{}
	for _, t := range terms {
		if t.State == "live" {
			used[t.Name] = true
		}
	}
	suffix := ""
	for n := 2; ; n++ {
		name := base[:min(len(base), 32-len(suffix))] + suffix
		if !used[name] {
			return name
		}
		suffix = "-" + strconv.Itoa(n)
	}
}

func (h herdr) start(ctx context.Context, p phase, run runInfo) (string, error) {
	terms, err := h.list(ctx)
	if err != nil {
		return "", err
	}
	prompt, err := buildPrompt(p, run)
	if err != nil {
		return "", err
	}
	name := nextName("run"+run.Issue+"-"+p.Name, terms)
	args := []string{"run", "--json", "--bg", "--outlive-parent", "--name", name, "--cwd", run.Worktree, "--label", "issue=" + run.Issue, "--label", "phase=" + p.Name, "--label", "where=#" + run.Issue + " " + p.Name, "--label", "lead=true", "--"}
	args = append(args, p.Lead.command(run.GitDir)...)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	launch, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	out, err := h.hc(launch, append(args, prompt)...)
	if err != nil {
		return "", err
	}
	var term terminal
	if err := json.Unmarshal([]byte(out), &term); err != nil {
		return "", err
	}
	if term.Address == "" {
		return "", errors.New("hc run returned no lead agent address")
	}
	return term.Address, nil
}

func (h herdr) show(ctx context.Context, address string) {
	for range 6 {
		out, err := h.exec(ctx, "", "herdr-app", "do", "terminal.keep", "--terminal", address, "--place", "tab")
		if strings.Contains(out, `"pane"`) || errors.Is(err, exec.ErrNotFound) {
			break
		}
		if h.pause(ctx, 500*time.Millisecond) != nil {
			break
		}
	}
	_, _ = h.hc(ctx, "keep", address, "--off")
}

type waitResult struct {
	Reason, Status string
	Turn           int
}

func (h herdr) wait(ctx context.Context, address string, options ...string) (waitResult, error) {
	out, err := h.hc(ctx, append([]string{"wait", address}, options...)...)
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

func (h herdr) waitVerdict(ctx context.Context, address string) error {
	quiet := 0
	countedTurn := 0
	for ctx.Err() == nil {
		event, err := h.wait(ctx, address, "--timeout", "120", "--json")
		if err != nil {
			return err
		}
		switch event.Reason {
		case "exit":
			return errors.New("lead agent exited")
		case "timeout":
			lead, err := h.get(ctx, address)
			if err != nil {
				return err
			}
			if !lead.Reported {
				return errors.New("lead agent reported no status for 2 minutes; a \"trust this folder\" dialog is likely open")
			}
		}
		switch event.Status {
		case "blocked":
			lead, err := h.get(ctx, address)
			if err != nil {
				return err
			}
			return fmt.Errorf("lead agent is waiting for a human: %s", strings.TrimSpace(lead.Status.Kind+" "+lead.Status.Msg))
		case "error":
			return errors.New("lead agent reports an error")
		case "done", "idle":
			if event.Turn == 0 {
				if err := h.pause(ctx, 2*time.Second); err != nil {
					return err
				}
				continue
			}
			if event.Turn != countedTurn {
				quiet = 0
				countedTurn = event.Turn
			}
			lead, err := h.get(ctx, address)
			if err != nil {
				return err
			}
			switch verdict := lead.Labels["verdict"]; verdict {
			case "done":
				return nil
			case "":
			default:
				return fmt.Errorf("phase verdict: %s", verdict)
			}
			children, err := h.children(ctx, address)
			if err != nil {
				return err
			}
			working := false
			for _, child := range children {
				if child.Status.State == "working" {
					working = true
					break
				}
			}
			if working {
				quiet = 0
				if _, err := h.wait(ctx, address, "--children", "any", "--timeout", "600", "--json"); err != nil {
					return err
				}
				continue
			}
			quiet++
			if quiet > 3 {
				return errors.New("lead agent stopped without setting its verdict label")
			}
			if err := h.pause(ctx, 20*time.Second); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}
