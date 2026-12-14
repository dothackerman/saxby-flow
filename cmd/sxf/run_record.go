package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

type runRecord struct {
	Schema          int      `json:"schema"`
	Checkout        string   `json:"checkout"`
	Kind            string   `json:"kind"`
	Issue           string   `json:"issue"`
	Branch          string   `json:"branch"`
	RunID           string   `json:"run_id"`
	Version         string   `json:"version"`
	EnvNames        []string `json:"env_names"`
	WritableFolders []string `json:"writable_folders"`
	Phase           phase    `json:"phase"`
	Attempt         string   `json:"attempt"`
	Completed       bool     `json:"completed"`
}

func recordPath(root string, inv invocation) string {
	return filepath.Join(root, ".sxf", "runs", inv.Kind+"-"+inv.Issue+".json")
}

func loadRunRecord(root string, inv invocation) (*runRecord, error) {
	path := recordPath(root, inv)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := rejectDuplicateFields(json.NewDecoder(bytes.NewReader(data)), 0); err != nil {
		return nil, fmt.Errorf("invalid run record %s: %w", path, err)
	}
	var record runRecord
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil {
		return nil, fmt.Errorf("invalid run record %s: %w", path, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("invalid trailing data in run record %s", path)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf("invalid run record %s: %w", path, err)
	}
	for _, name := range []string{"schema", "checkout", "kind", "issue", "branch", "run_id", "version", "env_names", "writable_folders", "phase", "attempt", "completed"} {
		value, ok := fields[name]
		if !ok || (name != "env_names" && string(value) == "null") {
			return nil, fmt.Errorf("incomplete run record %s: missing %s", path, name)
		}
	}
	var phaseFields map[string]json.RawMessage
	if err := json.Unmarshal(fields["phase"], &phaseFields); err != nil {
		return nil, fmt.Errorf("invalid phase in run record %s: %w", path, err)
	}
	for _, name := range []string{"Name", "Skill", "Lead", "Roles"} {
		if _, ok := phaseFields[name]; !ok {
			return nil, fmt.Errorf("incomplete phase in run record %s: missing %s", path, name)
		}
	}
	if record.Schema != 1 || record.Checkout != root || record.Kind != inv.Kind || record.Issue != inv.Issue || !filepath.IsLocal(record.Branch) || !validIdentity(record.RunID) || (record.Version != "dev" && !validRelease(record.Version)) || !validIdentity(record.Attempt) || !validRecordedPhase(record.Phase) {
		return nil, fmt.Errorf("unsupported or inconsistent run record %s", path)
	}
	for _, name := range record.EnvNames {
		if !envName.MatchString(name) {
			return nil, fmt.Errorf("inconsistent environment scope in run record %s", path)
		}
	}
	if len(record.WritableFolders) < 1 || record.WritableFolders[0] != filepath.Join(root+"-worktrees", inv.Issue) {
		return nil, fmt.Errorf("inconsistent writable folders in run record %s", path)
	}
	for _, folder := range record.WritableFolders[1:] {
		if !filepath.IsAbs(folder) || filepath.Clean(folder) != folder || folder == "/" {
			return nil, fmt.Errorf("inconsistent writable folders in run record %s", path)
		}
	}
	return &record, nil
}

func rejectDuplicateFields(decoder *json.Decoder, depth int) error {
	if depth > 100 {
		return errors.New("record nesting is too deep")
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	if delim != '{' && delim != '[' {
		return errors.New("unexpected JSON delimiter")
	}
	seen := map[string]bool{}
	for decoder.More() {
		if delim == '{' {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok {
				return errors.New("invalid object key")
			}
			name = strings.ToLower(name)
			if seen[name] {
				return fmt.Errorf("duplicate field %s", name)
			}
			seen[name] = true
		}
		if err := rejectDuplicateFields(decoder, depth+1); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

func validIdentity(value string) bool {
	data, err := hex.DecodeString(value)
	return err == nil && len(data) == 16
}

func validRecordedPhase(p phase) bool {
	if !validKey.MatchString(p.Name) || len(p.Name) > 16 || p.Skill == "" || p.Skill == "." || p.Skill == ".." || strings.ContainsAny(p.Skill, "/\\") || strings.ContainsFunc(p.Skill, unicode.IsSpace) || !validModel.MatchString(p.Lead.Name+":"+p.Lead.Effort) {
		return false
	}
	seen := map[string]bool{"lead": true, "skill": true}
	for _, r := range p.Roles {
		if !validKey.MatchString(r.Name) || seen[r.Name] || !validModel.MatchString(r.Model.Name+":"+r.Model.Effort) {
			return false
		}
		seen[r.Name] = true
	}
	return true
}

func saveRunRecord(root string, inv invocation, record *runRecord) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	path := recordPath(root, inv)
	f, err := os.CreateTemp(filepath.Dir(path), ".record-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err = f.Write(append(data, '\n')); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func newIdentity() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes[:]), nil
}

func (r *runRecord) accessScope() accessScope {
	return accessScope{names: r.EnvNames, folders: r.WritableFolders[1:]}
}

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
	other := invocation{Kind: otherWorkflow(inv.Kind), Issue: inv.Issue}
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

func (records issueRunRecords) checkAgents(ctx context.Context, hc hcClient, root string, inv invocation) error {
	if records.requested != nil && records.other != nil {
		return nil
	}
	terms, err := hc.listAll(ctx, map[string]string{labelIssue: inv.Issue})
	if err != nil {
		return fmt.Errorf("check for local agents for issue #%s: %w", inv.Issue, err)
	}
	worktrees := filepath.Join(root+"-worktrees", inv.Issue)
	for _, term := range terms {
		if !term.liveOrLost() {
			continue
		}
		agent, err := hc.get(ctx, term.Address)
		if err != nil {
			return err
		}
		checkout, kind := agent.Labels["sxf-checkout"], agent.Labels["sxf-kind"]
		rel, relErr := filepath.Rel(worktrees, term.Cwd)
		local := checkout == root || checkout == "" && relErr == nil && filepath.IsLocal(rel)
		if !local || records.accountsFor(kind, agent.Labels[labelRunID]) {
			continue
		}
		subject := "issue #" + inv.Issue
		if kind == "ticket" || kind == "spec" {
			subject = kind + " #" + inv.Issue
		}
		return fmt.Errorf("local run record is missing, but an agent for %s remains in %s; inspect it with hc get %s --json and restore its run record before recovery", subject, term.Cwd, term.Address)
	}
	if records.requested == nil && inv.Resume && inv.Phase == "" {
		return fmt.Errorf("no local run record for %s #%s; choose a phase with --resume <phase> on another machine", inv.Kind, inv.Issue)
	}
	return nil
}

func (records issueRunRecords) accountsFor(kind, id string) bool {
	for _, record := range []*runRecord{records.requested, records.other} {
		if record != nil && (record.Kind == kind || kind == "" && record.RunID == id) {
			return true
		}
	}
	return false
}
