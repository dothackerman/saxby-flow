package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func refreshMarkerPath(root string) string {
	return filepath.Join(root, ".sxf", "runs", "herdr-refresh.json")
}

func (c checkoutCore) checkPendingRefresh(ctx context.Context, hc hcClient, root string) error {
	path := refreshMarkerPath(root)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var handoffMarker string
	if err != nil || json.Unmarshal(data, &handoffMarker) != nil || !validIdentity(handoffMarker) || !confirmedCoreHandoff(ctx, hc, handoffMarker) {
		return c.refreshError(fmt.Sprintf("an interrupted environment refresh is unresolved. Check %s once the previous Herdr restart has settled", path))
	}
	return os.Remove(path)
}

func (c checkoutCore) refreshForRestart(ctx context.Context, hc hcClient, root string, names []string, runID string) error {
	refreshing, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	reason, err := c.refreshEnvironment(refreshing, hc, root, names, runID)
	if err != nil {
		return fmt.Errorf("--refresh-access: %w", err)
	}
	if reason != "" {
		return fmt.Errorf("--refresh-access cannot refresh dedicated Herdr core %s: %s\nInspect with %s", c.Session, reason, c.command("ls", "--all"))
	}
	return nil
}

func (c checkoutCore) refreshEnvironment(ctx context.Context, hc hcClient, root string, names []string, restartingRun string) (string, error) {
	if reason := c.refreshBlocker(ctx, hc, root, restartingRun); reason != "" {
		return reason, nil
	}
	status, err := readCoreStatus(ctx, hc, "server", "status", "--json")
	if err != nil || status.Core.ID != c.ID {
		return "", c.recoveryError("could not verify the answering core before refreshing its environment")
	}
	if status.Live == nil || *status.Live < 0 || status.Holders == nil {
		return "its terminal state could not be verified", nil
	}
	if *status.Live > 0 {
		return "it has live terminals", nil
	}
	for _, holder := range status.Holders {
		if holder.Terminals == nil || *holder.Terminals != 0 {
			return "a Herdr holder may still have live terminals", nil
		}
	}

	handoffMarker, err := newIdentity()
	if err != nil {
		return "", err
	}
	path := refreshMarkerPath(root)
	if err := saveLocalJSON(path, handoffMarker); err != nil {
		return "", err
	}
	if err := c.restartWithEnvironment(ctx, hc, names, handoffMarker); err != nil {
		return "", err
	}
	return "", os.Remove(path)
}

func (c checkoutCore) restartWithEnvironment(ctx context.Context, hc hcClient, names []string, handoffMarker string) error {
	restart := c.client(names, "SXF_HERDR_HANDOFF="+handoffMarker)
	status, err := readCoreStatus(ctx, restart, "server", "restart", "--fresh", "--json")
	if err != nil {
		return c.refreshError("hc server restart --fresh failed and the environment refresh could not be confirmed")
	}
	if stateID, err := c.stateID(); err != nil || stateID != c.ID || status.Core.ID != c.ID {
		return c.refreshError("could not verify the same core after restarting")
	}
	if !confirmedCoreHandoff(ctx, hc, handoffMarker) {
		return c.refreshError("the environment handoff could not be confirmed")
	}
	return nil
}

func confirmedCoreHandoff(ctx context.Context, hc hcClient, handoffMarker string) bool {
	actual, err := hc.call(ctx, "exec", "--", "/bin/sh", "-c", `printf '%s' "$SXF_HERDR_HANDOFF"`)
	return err == nil && actual == handoffMarker
}

func (c checkoutCore) refreshError(reason string) error {
	return fmt.Errorf("cannot refresh dedicated Herdr core %s: %s. Inspect %s and %s before retrying", c.Session, reason, c.Socket, c.stateDir())
}

func (c checkoutCore) refreshBlocker(ctx context.Context, hc hcClient, root, restartingRun string) string {
	records, err := checkoutRunRecords(root)
	if err != nil {
		return "the checkout's run records could not be verified"
	}
	replaceable := make(map[string]*runRecord)
	for _, record := range records {
		if record.SharedCore != nil && record.SharedCore.Socket != c.Socket {
			continue
		}
		if record.unfinished() && record.RunID != restartingRun {
			if restartingRun == "" || record.HerdrCore == nil || *record.HerdrCore != c {
				return record.Kind + " #" + record.Issue + " is unfinished"
			}
			if reason := record.restartBlocker(ctx, hc); reason != "" {
				return reason
			}
			continue
		}
		if record.HerdrCore != nil && *record.HerdrCore == c {
			replaceable[record.RunID] = record
		}
	}
	terms, err := hc.listAll(ctx, nil)
	if err != nil || terms == nil {
		return "its terminal state could not be checked"
	}
	for _, term := range terms {
		if term.State == "live" {
			return "it has live terminals. Wait for them to exit or close them when safe"
		}
		if term.State != "finished" || term.Address == "" || term.Reason == "" {
			return "its terminal state could not be verified"
		}
		if term.lost() {
			agent, err := hc.get(ctx, term.Address)
			if err == nil && agent.lost() && agent.Labels["sxf-checkout"] == root && agent.Labels["sxf-released"] == "true" {
				continue
			}
			record := replaceable[agent.Labels[labelRunID]]
			if err != nil || !agent.lost() || record == nil || agent.Labels["sxf-checkout"] != root ||
				agent.Labels["sxf-kind"] != record.Kind || agent.Labels[labelIssue] != record.Issue {
				return "a lost terminal may still need recovery"
			}
		}
	}
	return ""
}

func (r runRecord) restartBlocker(ctx context.Context, hc hcClient) string {
	subject := r.Kind + " #" + r.Issue
	lock, err := lockWorkItem(r.Checkout, invocation{Kind: r.Kind, Issue: r.Issue})
	if err != nil {
		return subject + " may still have a supervisor"
	}
	defer lock.close()
	leads, err := hc.listAll(ctx, map[string]string{labelRunID: r.RunID, labelAttempt: r.Attempt, labelLead: "true"})
	if err != nil || len(leads) == 0 {
		return "cannot verify that the lead for " + subject + " exited"
	}
	for _, lead := range leads {
		if lead.State == "live" {
			return subject + " has a live lead in " + lead.Address + ". Wait for it to exit or close it when safe"
		}
		if lead.lost() {
			return subject + " may need its lead revived"
		}
		if lead.State != "finished" || lead.Reason == "" {
			return "cannot verify that the lead for " + subject + " exited"
		}
	}
	return ""
}

func checkoutRunRecords(root string) ([]*runRecord, error) {
	entries, err := os.ReadDir(filepath.Join(root, ".sxf", "runs"))
	if err != nil {
		return nil, err
	}
	var records []*runRecord
	for _, entry := range entries {
		file, active := strings.CutSuffix(entry.Name(), ".active")
		name, jsonFile := strings.CutSuffix(file, ".json")
		if !jsonFile {
			continue
		}
		kind, issue, _ := strings.Cut(name, "-")
		inv, err := parseArgs([]string{kind, issue})
		if err != nil || inv.Issue != issue {
			continue
		}
		record, err := loadRunRecord(root, inv)
		if err != nil {
			return nil, err
		}
		if active {
			if err := verifyActiveRun(root, inv, record); err != nil {
				return nil, err
			}
			continue
		}
		if record != nil {
			records = append(records, record)
		}
	}
	return records, nil
}
