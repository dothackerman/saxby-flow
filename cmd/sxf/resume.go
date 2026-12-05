package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

func (h herdr) latestLead(ctx context.Context, run runInfo) (terminal, error) {
	terms, err := h.list(ctx, "--label", "issue="+run.Issue, "--label", "lead=true")
	var latest terminal
	if err != nil {
		return latest, err
	}
	for _, t := range terms {
		if t.State != "live" || t.Cwd != run.Worktree {
			continue
		}
		lead, err := h.get(ctx, t.Address)
		if err != nil {
			return latest, err
		}
		if latest.Address == "" || lead.CreatedMS > latest.CreatedMS {
			latest = lead
		}
	}
	if latest.Address == "" {
		return latest, errors.New("no live lead agent for this run. Start a fresh lead with --resume <phase>")
	}
	return latest, nil
}

func (h herdr) continueAgents(ctx context.Context, address string) error {
	if _, err := h.hc(ctx, "label", address, "verdict="); err != nil {
		return err
	}
	children, err := h.children(ctx, address)
	if err != nil {
		return err
	}
	message, err := instructionFiles.ReadFile("instructions/continue.md")
	if err != nil {
		return err
	}
	resume := func(t string) error {
		_, err := h.hc(ctx, "send", t, strings.TrimSpace(string(message)))
		return err
	}
	for _, child := range children {
		if child.Labels["interrupted"] != "true" {
			continue
		}
		if err := resume(child.Address); err != nil {
			return err
		}
		if _, err := h.hc(ctx, "label", child.Address, "interrupted="); err != nil {
			return err
		}
	}
	lead, err := h.get(ctx, address)
	if err != nil || lead.Status.State == "working" {
		return err
	}
	return resume(address)
}

func (h herdr) interruptAgents(ctx context.Context, address string) error {
	children, err := h.children(ctx, address)
	problems := []error{err}
	var working []string
	for _, child := range children {
		if child.Status.State != "working" {
			continue
		}
		_, err := h.hc(ctx, "label", child.Address, "interrupted=true")
		problems = append(problems, err)
		working = append(working, child.Address)
	}
	var group sync.WaitGroup
	failures := make([]error, len(working))
	for i, child := range working {
		group.Go(func() { _, failures[i] = h.hc(ctx, "interrupt", child) })
	}
	group.Wait()
	problems = append(problems, failures...)
	_, err = h.hc(ctx, "interrupt", address)
	problems = append(problems, err)
	if err := h.pause(ctx, 15*time.Second); err != nil {
		return errors.Join(append(problems, err)...)
	}
	lead, err := h.get(ctx, address)
	problems = append(problems, err)
	if err == nil && lead.Status.State == "working" {
		_, err = h.hc(ctx, "interrupt", address)
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}

type noPhaseError struct{ name string }

func (e *noPhaseError) Error() string { return fmt.Sprintf("no phase is named %q", e.name) }

func unnamedPhase(err error, config string) error {
	if missing, ok := errors.AsType[*noPhaseError](err); ok {
		return fmt.Errorf("no phase is named %q in %s", missing.name, config)
	}
	return err
}

func phaseIndex(phases []phase, name string) (int, error) {
	i := slices.IndexFunc(phases, func(p phase) bool { return p.Name == name })
	if i < 0 {
		return 0, &noPhaseError{name}
	}
	return i, nil
}

func (h herdr) resumePoint(ctx context.Context, run runInfo, phases []phase) (start int, lead string, err error) {
	latest, err := h.latestLead(ctx, run)
	if err != nil {
		return 0, "", err
	}
	start, err = phaseIndex(phases, latest.Labels["phase"])
	if err != nil {
		return 0, "", err
	}
	if latest.Labels["verdict"] != "done" {
		return start, latest.Address, nil
	}
	if err := checkClean(ctx, run.Worktree); err != nil {
		return 0, "", fmt.Errorf("phase %s: %w. Open it with hc attach %s", phases[start].Name, err, latest.Address)
	}
	return start + 1, "", nil
}
