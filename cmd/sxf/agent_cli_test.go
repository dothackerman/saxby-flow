package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAgentReportRejectsConflictingMessageSources(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "sxf")
	buildSxf(t, binary)
	cmd := exec.CommandContext(t.Context(), binary, "agent", "done", "--stdin", "inline")
	cmd.Stdin = strings.NewReader("stream")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "cannot combine") {
		t.Fatalf("report = %q, %v; want conflict error", out, err)
	}
}

func TestLeadCanReportDone(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	inv := invocation{Kind: "ticket", Issue: "7"}
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: model{"gpt-test", "high"}}, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, inv, record); err != nil {
		t.Fatal(err)
	}
	lock, err := lockWorkItem(root, inv)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", labels: map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": root, "sxf-kind": "ticket"}})
	t.Setenv("HC_TERMINAL_ID", "lead")
	var output bytes.Buffer
	handled, err := runAgentCommand([]string{"agent", "--help"}, hc.client(), newOutput(&output, &output, time.Now))
	if !handled || err != nil || !strings.Contains(output.String(), "done") {
		t.Fatalf("help = %q, %v", output.String(), err)
	}
	handled, err = runAgentCommand([]string{"agent", "done", "findings"}, hc.client(), discardOutput())
	if !handled || err != nil {
		t.Fatalf("report: handled %v, error %v", handled, err)
	}
	if got := hc.term("lead").labels[labelVerdict]; got != "done" {
		t.Fatalf("verdict = %q", got)
	}
}

func TestAgentLauncherPutsItsDirectoryFirstOnPath(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	harness := filepath.Join(t.TempDir(), "harness")
	put(t, harness, "#!/bin/sh\nprintf '%s' \"$PATH\"\n", 0o755)
	cmd := exec.CommandContext(t.Context(), binary, "agent-env", "--", harness)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != dir+":/usr/bin:/bin" {
		t.Fatalf("PATH = %q, %v", out, err)
	}
}

func TestInstalledReleaseProvidesSxfOnAgentPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	path, err := releasePath("v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	put(t, path, "#!/bin/sh\nexit 0\n", 0o755)
	if _, err := ensureRelease("v1.0.0"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(filepath.Dir(path), "sxf"))
	if err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("release sxf entry: %v %v", info, err)
	}
}

func TestAgentReportMessageInput(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "sxf")
	buildSxf(t, binary)
	for _, tc := range []struct {
		name        string
		args        []string
		input, want string
	}{
		{"empty blocked", []string{"blocked", "--stdin"}, "", "non-empty message"},
		{"multiline stream", []string{"done", "--stdin"}, "first\nsecond\n", "no agent terminal"},
		{"below limit", []string{"done", "--stdin"}, strings.Repeat("é", 16383) + "x", "no agent terminal"},
		{"at limit", []string{"done", "--stdin"}, strings.Repeat("é", 16384), "no agent terminal"},
		{"above limit", []string{"done", "--stdin"}, strings.Repeat("é", 16385), "32,768 bytes"},
		{"invalid utf8", []string{"done", "--stdin"}, "\xff", "UTF-8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), binary, append([]string{"agent"}, tc.args...)...)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
			cmd.Stdin = strings.NewReader(tc.input)
			output, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(output), tc.want) {
				t.Fatalf("report = %q, %v; want %q", output, err, tc.want)
			}
		})
	}
	t.Run("read error", func(t *testing.T) {
		dir, err := os.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = dir.Close() }()
		cmd := exec.CommandContext(t.Context(), binary, "agent", "done", "--stdin")
		cmd.Stdin = dir
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), "cannot read message") {
			t.Fatalf("report = %q, %v", output, err)
		}
	})
}

func TestLeadReportRejectsStaleAndUnrelatedCallers(t *testing.T) {
	hc := newFakeHC(t)
	for i, runID := range []string{"0123456789abcdef0123456789abcdef", "1123456789abcdef0123456789abcdef"} {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
			t.Fatal(err)
		}
		record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: runID, Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: model{"gpt-test", "high"}}, Attempt: "fedcba9876543210fedcba9876543210"}
		if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
			t.Fatal(err)
		}
		address := []string{"first", "second"}[i]
		hc.add(fakeTerm{address: address, labels: map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelRunID: runID, labelAttempt: record.Attempt, "sxf-checkout": root, "sxf-kind": "ticket"}})
	}
	t.Setenv("HC_TERMINAL_ID", "first")
	if _, err := runAgentCommand([]string{"agent", "blocked", "needs work"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if got := hc.term("second").labels[labelVerdict]; got != "" {
		t.Fatalf("other repository verdict = %q", got)
	}
	hc.add(fakeTerm{address: "duplicate", labels: hc.term("first").labels})
	if _, err := runAgentCommand([]string{"agent", "done"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("ambiguous lead was accepted")
	}
	hc.remove("duplicate")
	if err := hc.client().label(t.Context(), "first", map[string]string{labelAttempt: "00000000000000000000000000000000"}); err != nil {
		t.Fatal(err)
	}
	if _, err := runAgentCommand([]string{"agent", "done"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("stale lead was accepted")
	}
	if got := hc.term("first").labels[labelVerdict]; got != "blocked: needs work" {
		t.Fatalf("stale lead changed verdict to %q", got)
	}
}

func TestBuiltAgentReportsThroughRecordedHerdrReplies(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	root := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: model{"gpt-test", "high"}}, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	writeAgentHC(t, dir, record, root)
	for _, tc := range []struct {
		name    string
		args    []string
		message string
		stream  bool
	}{
		{"inline", []string{"done", "findings"}, "findings", false},
		{"multiline", []string{"blocked", "--stdin"}, "first line\nsecond 'quoted' line\n", true},
		{"limit", []string{"done", "--stdin"}, strings.Repeat("é", 16384), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, append([]string{"agent"}, tc.args...)...)
			cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "FIXTURES=" + dir, "HC_TERMINAL_ID=t1"}
			if tc.stream {
				cmd.Stdin = strings.NewReader(tc.message)
			} else {
				reader, writer, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = reader.Close() }()
				defer func() { _ = writer.Close() }()
				cmd.Stdin = reader
			}
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("report: %s, %v", output, err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "label"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), "sxf-report="+tc.message+"\x00") {
				t.Fatalf("report message was not preserved (%d bytes)", len(data))
			}
		})
	}
}

func TestDelegationRejectsUnknownRoleBeforeLaunch(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: model{"gpt-test", "high"}, Roles: []role{{"reviewer", model{"gpt-test", "high"}}}}, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", labels: map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": root, "sxf-kind": "ticket"}})
	t.Setenv("HC_TERMINAL_ID", "lead")
	_, err := runAgentCommand([]string{"agent", "start", "--role", "unknown", "review this"}, hc.client(), discardOutput())
	if err == nil || !strings.Contains(err.Error(), "unknown role") {
		t.Fatalf("start = %v, want unknown role", err)
	}
	if len(hc.runCommands()) != 0 {
		t.Fatal("launched an agent for an unknown role")
	}
}

func TestLeadStartsReviewerWithTask(t *testing.T) {
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: model{"gpt-test", "high"}, Roles: []role{{"reviewer", model{"gpt-review", "medium"}}}}, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", cwd: root, labels: map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": root, "sxf-kind": "ticket"}})
	hc.expect(startsIdle("t1"))
	t.Setenv("HC_TERMINAL_ID", "lead")
	var out bytes.Buffer
	_, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "--name", "review-one", "Inspect the changes"}, hc.client(), newOutput(&out, &out, time.Now))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "review-one") {
		t.Fatalf("missing name: %s", out.String())
	}
	child := hc.term("t1")
	if child.parent != "lead" || child.cwd != root {
		t.Fatalf("child parent/cwd = %q %q", child.parent, child.cwd)
	}
	sent := hc.sent("t1")
	if len(sent) != 1 || !strings.Contains(sent[0], "Inspect the changes") || !strings.Contains(sent[0], "sxf agent done") || !strings.Contains(sent[0], "coverage") {
		t.Fatalf("task = %q", sent)
	}
}

func TestNestedDelegationReportsToImmediateParent(t *testing.T) {
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: model{"gpt-test", "high"}, Roles: []role{{"reviewer", model{"gpt-test", "high"}}}}, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", cwd: root, labels: map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": root, "sxf-kind": "ticket"}})
	hc.expect(startsIdle("t1"), startsIdle("t2"))
	t.Setenv("HC_TERMINAL_ID", "lead")
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "first"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t1")
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "second"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t2")
	var help bytes.Buffer
	if _, err := runAgentCommand([]string{"agent", "--help"}, hc.client(), newOutput(&help, &help, time.Now)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(help.String(), "start") || strings.Contains(help.String(), "reviewer") || !strings.Contains(help.String(), "parent") {
		t.Fatalf("depth-2 help = %q", help.String())
	}
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "third"}, hc.client(), discardOutput()); err == nil || !strings.Contains(err.Error(), "parent") {
		t.Fatalf("depth 3: %v", err)
	}
	if len(hc.runCommands()) != 2 {
		t.Fatal("depth 3 launched")
	}
	parent := hc.term("t1")
	parent.address = "revived-parent"
	hc.mu.Lock()
	hc.terms["t1"].state, hc.terms["t1"].reason = "finished", "stopped_by_restart"
	hc.mu.Unlock()
	hc.add(parent)
	if _, err := runAgentCommand([]string{"agent", "done", "coverage: all files"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	sent := hc.sent("revived-parent")
	if len(sent) != 1 || !strings.Contains(sent[0], "coverage: all files") {
		t.Fatalf("parent messages = %q", sent)
	}
	if len(hc.sent("lead")) != 0 || hc.term("lead").labels[labelVerdict] != "" {
		t.Fatal("grandchild changed the lead or its verdict")
	}
	if err := hc.client().label(t.Context(), "revived-parent", map[string]string{labelAttempt: "00000000000000000000000000000000"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "revived-parent")
	for _, args := range [][]string{{"agent", "done", "old report"}, {"agent", "start", "--role", "reviewer", "old task"}} {
		if _, err := runAgentCommand(args, hc.client(), discardOutput()); err == nil {
			t.Fatalf("stale agent accepted %q", args)
		}
	}
	if len(hc.sent("lead")) != 0 || len(hc.runCommands()) != 2 {
		t.Fatal("stale agent acted for the replacement phase")
	}
}

func TestAmbiguousCurrentSubAgentCannotReport(t *testing.T) {
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: model{"gpt-test", "high"}, Roles: []role{{"reviewer", model{"gpt-test", "high"}}}}, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", cwd: root, labels: map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": root, "sxf-kind": "ticket"}})
	hc.expect(startsIdle("t1"))
	t.Setenv("HC_TERMINAL_ID", "lead")
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "first"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	duplicate := hc.term("t1")
	duplicate.address = "duplicate"
	hc.add(duplicate)
	t.Setenv("HC_TERMINAL_ID", "t1")
	if _, err := runAgentCommand([]string{"agent", "done", "findings"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("ambiguous agent reported to the lead")
	}
	if len(hc.sent("lead")) != 0 {
		t.Fatal("ambiguous report was delivered")
	}
}

func TestReviewerNamesRemainDistinctAfterExit(t *testing.T) {
	root := t.TempDir()
	gitTest(t, root, "init", "-q")
	if err := os.MkdirAll(filepath.Join(root, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := &runRecord{Schema: 1, Checkout: root, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", WritableFolders: []string{filepath.Join(root+"-worktrees", "7")}, Phase: phase{Name: "review", Skill: "review", Lead: model{"gpt-test", "high"}, Roles: []role{{"reviewer", model{"gpt-test", "high"}}}}, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(root, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", cwd: root, labels: map[string]string{labelLead: "true", labelIssue: "7", labelPhase: "review", labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": root, "sxf-kind": "ticket"}})
	hc.expect(startsIdle("t1"), startsIdle("t2"))
	t.Setenv("HC_TERMINAL_ID", "lead")
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "first"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	hc.finish("t1")
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "second"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if hc.term("t1").name == hc.term("t2").name {
		t.Fatal("reused a phase name")
	}
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "reviewer", "--name", hc.term("t1").name, "third"}, hc.client(), discardOutput()); err == nil {
		t.Fatal("reused explicit phase name")
	}
}
