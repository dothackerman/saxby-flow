package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
)

type issueRunRecords struct {
	requested, other *runRecord
}

func loadIssueRunRecords(root string, inv invocation) (issueRunRecords, error) {
	var records issueRunRecords
	var err error
	records.requested, err = loadRunRecord(root, inv)
	if err != nil {
		return records, err
	}
	other := invocation{Kind: otherKind(inv.Kind), Issue: inv.Issue}
	records.other, err = loadRunRecord(root, other)
	if err != nil {
		return records, fmt.Errorf("cannot verify the %s run record for #%s; inspect %s and herdr before recovery: %w", other.Kind, inv.Issue, recordPath(root, other), err)
	}
	if records.other.unfinished() && records.requested.unfinished() {
		return records, fmt.Errorf("conflicting unfinished runs for #%s; inspect %s and %s and their agents in herdr before recovery", inv.Issue, recordPath(root, inv), recordPath(root, other))
	}
	if records.other.unfinished() {
		return records, unfinishedRunError(records.other)
	}
	if records.requested.unfinished() && !inv.Resume {
		return records, unfinishedRunError(records.requested)
	}
	return records, nil
}

func (r *runRecord) unfinished() bool {
	return r != nil && !r.Completed
}

func unfinishedRunError(record *runRecord) error {
	command := "sxf " + record.Kind + " " + record.Issue + " --resume"
	return fmt.Errorf("unfinished run for %s #%s\nContinue the run with %s or restart a phase with %s <phase>", record.Kind, record.Issue, command, command)
}

func (rr issueRunRecords) checkAgents(ctx context.Context, hc hcClient, root string, inv invocation) error {
	filter := map[string]string{labelIssue: inv.Issue}
	terms, err := hc.listAll(ctx, filter)
	if err != nil {
		return fmt.Errorf("check for local agents for issue #%s: %w", inv.Issue, err)
	}
	worktrees := issueWorktrees(root, inv.Issue)
	for _, term := range terms {
		if !term.liveOrLost() {
			continue
		}
		agent, err := hc.get(ctx, term.Address)
		if err != nil {
			current, listErr := hc.listAll(ctx, filter)
			if listErr != nil || slices.ContainsFunc(current, func(item listing) bool {
				return item.Address == term.Address && item.liveOrLost()
			}) {
				return err
			}
			continue
		}
		checkout, kind := agent.Labels["sxf-checkout"], agent.Labels["sxf-kind"]
		rel, relErr := filepath.Rel(worktrees, term.Cwd)
		local := checkout == root || checkout == "" && relErr == nil && filepath.IsLocal(rel)
		if !local || rr.accountsFor(agent) {
			continue
		}
		subject := "issue #" + inv.Issue
		if kind == "ticket" || kind == "spec" {
			subject = kind + " #" + inv.Issue
		}
		return fmt.Errorf("matching local run record is missing for an agent for %s in %s. Inspect it with hc get %s --json and preserve existing records before restoring the matching record", subject, term.Cwd, term.Address)
	}
	if rr.requested == nil && inv.Resume && inv.Phase == "" {
		return missingRunRecord(inv)
	}
	return nil
}

func missingRunRecord(inv invocation) error {
	return fmt.Errorf("no local run record for %s #%s; choose a phase with --resume <phase> on another machine", inv.Kind, inv.Issue)
}

func (rr issueRunRecords) accountsFor(agent terminal) bool {
	kind, id := agent.Labels["sxf-kind"], agent.Labels[labelRunID]
	for _, record := range []*runRecord{rr.requested, rr.other} {
		if record == nil || kind != "" && kind != record.Kind {
			continue
		}
		if record.RunID == id {
			return true
		}
		if kind == record.Kind && (agent.Labels[labelVerdict] == doneVerdict || agent.taskState() == taskReported) {
			return true
		}
	}
	return false
}
