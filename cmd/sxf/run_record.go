package main

import (
	"bytes"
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
	Schema          int           `json:"schema"`
	Checkout        string        `json:"checkout"`
	Kind            string        `json:"kind"`
	Issue           string        `json:"issue"`
	Branch          string        `json:"branch"`
	RunID           string        `json:"run_id"`
	Version         string        `json:"version"`
	EnvNames        []string      `json:"env_names"`
	WritableFolders []string      `json:"writable_folders"`
	Phase           phase         `json:"phase"`
	Attempt         string        `json:"attempt"`
	Completed       bool          `json:"completed"`
	HerdrCore       *checkoutCore `json:"herdr_core,omitempty"`
	SharedCore      *checkoutCore `json:"shared_herdr_core,omitempty"`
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
	record.Phase.Lead.restoreLegacyHarness()
	for i := range record.Phase.Roles {
		record.Phase.Roles[i].Model.restoreLegacyHarness()
	}
	if record.Schema != 1 || record.Checkout != root || record.Kind != inv.Kind || record.Issue != inv.Issue || !filepath.IsLocal(record.Branch) || !validIdentity(record.RunID) || (record.Version != "dev" && !validRelease(record.Version)) || !validIdentity(record.Attempt) || !validRecordedPhase(record.Phase) {
		return nil, fmt.Errorf("unsupported or inconsistent run record %s", path)
	}
	if core := record.HerdrCore; string(fields["herdr_core"]) == "null" || core != nil && (!core.validFor(root) || !validIdentity(core.ID)) {
		return nil, fmt.Errorf("invalid dedicated Herdr core in run record %s", path)
	}
	if core := record.SharedCore; string(fields["shared_herdr_core"]) == "null" || core != nil && (record.HerdrCore != nil || !core.validRoute() || !validIdentity(core.ID)) {
		return nil, fmt.Errorf("invalid shared Herdr core in run record %s", path)
	}
	for _, name := range record.EnvNames {
		if !envName.MatchString(name) {
			return nil, fmt.Errorf("inconsistent environment scope in run record %s", path)
		}
	}
	if len(record.WritableFolders) < 1 || record.WritableFolders[0] != issueWorktrees(root, inv.Issue) {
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
	if !validKey.MatchString(p.Name) || len(p.Name) > 16 || p.Skill == "" || p.Skill == "." || p.Skill == ".." || strings.ContainsAny(p.Skill, "/\\") || strings.ContainsFunc(p.Skill, unicode.IsSpace) || !p.Lead.validRecorded() {
		return false
	}
	seen := map[string]bool{"lead": true, "skill": true}
	for _, r := range p.Roles {
		if !validKey.MatchString(r.Name) || seen[r.Name] || !r.Model.validRecorded() {
			return false
		}
		seen[r.Name] = true
	}
	return true
}

func (m *model) restoreLegacyHarness() {
	if m.Harness == "" {
		m.Harness = legacyModel(m.Name, m.Effort).Harness
	}
}

func (m model) validRecorded() bool {
	if m.Harness == "pi" {
		parsed, valid := parseModel(m.String())
		return valid && m == parsed
	}
	return validModel.MatchString(m.String()) && m == legacyModel(m.Name, m.Effort)
}

func saveRunRecord(root string, inv invocation, record *runRecord) error {
	return saveLocalJSON(recordPath(root, inv), record)
}

func saveRunAttempt(root string, inv invocation, record *runRecord, previousRunID string) error {
	marker := recordPath(root, inv) + ".active"
	if record.RunID == previousRunID {
		_, previousMarkerErr := os.Lstat(marker)
		if err := saveLocalJSON(marker, record.RunID); err != nil {
			return err
		}
		err := saveRunRecord(root, inv, record)
		if err != nil && errors.Is(previousMarkerErr, os.ErrNotExist) {
			return errors.Join(err, os.Remove(marker))
		}
		return err
	}
	if err := saveRunRecord(root, inv, record); err != nil {
		return err
	}
	return saveLocalJSON(marker, record.RunID)
}

func verifyActiveRun(root string, inv invocation, record *runRecord) error {
	path := recordPath(root, inv)
	data, err := os.ReadFile(path + ".active")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var id string
	if err != nil || record == nil || json.Unmarshal(data, &id) != nil || id != record.RunID {
		return fmt.Errorf("matching local run record is missing or inconsistent for %s #%s. Inspect %s.active and restore %s before launching another agent", inv.Kind, inv.Issue, path, path)
	}
	return nil
}

func saveLocalJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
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
