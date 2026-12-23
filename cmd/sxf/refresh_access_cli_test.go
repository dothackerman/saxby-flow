package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBuiltCLINamedRestartRefreshesAccess(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	buildCLIRelease(t, releases, "v2.0.0")
	r := newResumeCLI(t, releases)
	config := filepath.Join(r.root, ".sxf/config")
	removed, shared, local := realTempDir(t), realTempDir(t), realTempDir(t)
	put(t, filepath.Join(config, "access"), "[variables]\nREMOVED\nKEPT\n[folders]\n"+removed+"\n", 0o644)
	r.hc.expect(turnEnds("t1", "done").label("verdict", "done"), turnEnds("t2", "done").label("verdict", "done"))
	if out, err := r.run(); err != nil {
		t.Fatalf("start run: %v\n%s", err, out)
	}
	inv := invocation{Kind: "ticket", Issue: "7"}
	original := requireAccessRunRecord(t, r.root, inv)
	r.upgrade()
	put(t, filepath.Join(config, "access"), "[variables]\nKEPT\nSHARED\n[folders]\n"+shared+"\n", 0o644)
	put(t, filepath.Join(config, "access.local"), "[variables]\nSHARED\nLOCAL\n[folders]\n"+shared+"\n"+local+"\n", 0o644)
	r.extra = []string{"SHARED=secret-shared-value", "LOCAL=secret-local-value"}
	worktrees := filepath.Dir(r.worktree)
	wantFolders := []string{worktrees, shared, local}
	wantNames := []string{"KEPT", "SHARED", "LOCAL"}
	r.hc.onCall(func(call string) {
		if !strings.HasPrefix(call, "hc run ") {
			return
		}
		record, err := loadRunRecord(r.root, inv)
		if err != nil || record == nil {
			t.Errorf("read record at launch: %v", err)
			return
		}
		if record.RunID != original.RunID || record.Version != original.Version || record.Attempt == original.Attempt || record.Completed ||
			!slices.Equal(record.EnvNames, wantNames) || !slices.Equal(record.WritableFolders, wantFolders) {
			t.Errorf("record at launch = %+v, want new attempt with %v and %v", record, wantNames, wantFolders)
		}
	})
	r.hc.expect(turnEnds("t3", "blocked"))
	out, err := r.run("--resume", "implement", "--refresh-access")
	r.hc.onCall(nil)
	if err == nil || !strings.Contains(out, "waiting for a human") {
		t.Fatalf("restart should launch a fresh lead and reach its blocked turn: %v\n%s", err, out)
	}
	if !strings.Contains(out, "environment passes KEPT, SHARED, LOCAL") ||
		!strings.Contains(out, "writable folders "+strings.Join(append([]string{filepath.Join(r.root, ".git")}, wantFolders...), ", ")) ||
		strings.Contains(out, "secret-") || strings.Contains(out, removed) || strings.Contains(out, "REMOVED") {
		t.Errorf("unexpected refreshed access summary:\n%s", out)
	}
	refreshed := requireAccessRunRecord(t, r.root, inv)
	if refreshed.Phase.Name != "implement" || !slices.Equal(refreshed.EnvNames, wantNames) || !slices.Equal(refreshed.WritableFolders, wantFolders) {
		t.Errorf("record after restart = %+v", refreshed)
	}
	put(t, filepath.Join(config, "access"), "[variables]\nIGNORED_AFTER_REFRESH\n", 0o644)
	r.hc.expect(startsIdle("t4"))
	out, err = r.agent("t3", "start", "--role", "reviewer", "review changes")
	requireCoordinationOutput(t, out, err, "Assignment submitted")
	out, err = r.agent("t4", "done", "reviewed")
	requireCoordinationOutput(t, out, err)
	out, err = r.agent("t3", "done")
	requireCoordinationOutput(t, out, err)
	r.hc.expect(turnEnds("t5", "done").label("verdict", "done"))
	if out, err := r.run("--resume"); err != nil {
		t.Fatalf("continue run: %v\n%s", err, out)
	}
	commands := r.hc.runCommands()
	if len(commands) != 5 {
		t.Fatalf("launches = %q, want five", commands)
	}
	gitDir := filepath.Join(r.root, ".git")
	for _, index := range []int{2, 3, 4} {
		want := append([]string{r.older, "agent-env"}, wantNames...)
		want = append(want, "--writable", gitDir)
		if index != 3 {
			want = append(want, "--writable", worktrees)
		}
		want = append(want, "--writable", shared, "--writable", local, "--")
		if command := commands[index]; len(command) < len(want) || !slices.Equal(command[:len(want)], want) {
			t.Errorf("launch = %q, want prefix %q", command, want)
		}
	}
}

func requireAccessRunRecord(t *testing.T, root string, inv invocation) *runRecord {
	t.Helper()
	record, err := loadRunRecord(root, inv)
	if err != nil || record == nil {
		t.Fatalf("read run record: %v", err)
	}
	return record
}

func TestBuiltCLISpecRefreshRejectsInvalidSettingsAndPreservesRecord(t *testing.T) {
	releases := t.TempDir()
	const release = "v1.0.0"
	buildCLIRelease(t, releases, release)
	r := newResumeCLIWithReleases(t, releases, release, release)
	r.extra = []string{`SXF_TEST_RELATIONSHIPS={"data":{"node":{"parent":null,"subIssues":{"totalCount":1}}}}`}
	config := filepath.Join(r.root, ".sxf/config")
	put(t, filepath.Join(config, "spec.md"), originalWorkflow, 0o644)
	run := func(args ...string) (string, error) {
		return r.invoke(r.root, r.newer, append([]string{"spec", "7"}, args...)...)
	}
	for _, args := range [][]string{{"--refresh-access"}, {"--resume", "--refresh-access"}} {
		if out, err := run(args...); err == nil || !strings.Contains(out, "--refresh-access requires --resume <phase>") {
			t.Errorf("spec %v should require a named restart: %v\n%s", args, err, out)
		}
	}
	refresh := []string{"--resume", "review", "--refresh-access"}
	if out, err := run(refresh...); err == nil || !strings.Contains(out, "requires a local run record") {
		t.Fatalf("refresh without a local run record: %v\n%s", err, out)
	}
	if got := len(r.hc.runCommands()); got != 0 {
		t.Fatalf("invalid invocations launched %d agents", got)
	}
	r.hc.expect(turnEnds("t1", "done").label("verdict", "done"), turnEnds("t2", "done").label("verdict", "done"))
	if out, err := run(); err != nil {
		t.Fatalf("start spec: %v\n%s", err, out)
	}
	inv := invocation{Kind: "spec", Issue: "7"}
	path := recordPath(r.root, inv)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	checkUnchanged := func(t *testing.T) {
		t.Helper()
		after, err := os.ReadFile(path)
		if err != nil || string(before) != string(after) {
			t.Errorf("failed refresh changed the record: %v\n%s", err, after)
		}
		if got := len(r.hc.runCommands()); got != 2 {
			t.Errorf("launches after failed refresh = %d, want two", got)
		}
	}
	access := filepath.Join(config, "access")
	local := filepath.Join(config, "access.local")
	put(t, access, "[variables]\n", 0o644)
	put(t, local, "[variables]\nBROKEN=value\n", 0o644)
	if out, err := run(refresh...); err == nil || !strings.Contains(out, local+":") || !strings.Contains(out, "line 2: expected a name") {
		t.Fatalf("refresh with invalid settings: %v\n%s", err, out)
	}
	checkUnchanged(t)
	put(t, local, "[variables]\n", 0o644)
	t.Run("cannot save the fresh attempt", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("requires a user subject to filesystem permissions")
		}
		dir := filepath.Dir(path)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Error(err)
			}
		})
		if out, err := run(refresh...); err == nil || !strings.Contains(out, filepath.Join(dir, ".record-")) || !strings.Contains(out, "permission denied") {
			t.Fatalf("refresh without record directory write access: %v\n%s", err, out)
		}
		checkUnchanged(t)
	})

	r.hc.expect(turnEnds("t3", "done").label("verdict", "done"))
	if out, err := run(refresh...); err != nil || !strings.Contains(out, "no additional environment variable names") {
		t.Fatalf("retry spec refresh: %v\n%s", err, out)
	}
	record := requireAccessRunRecord(t, r.root, inv)
	if !record.Completed || record.Phase.Name != "review" || len(record.EnvNames) != 0 || !slices.Equal(record.WritableFolders, []string{filepath.Dir(r.worktree)}) {
		t.Errorf("record after retry = %+v", record)
	}
	commands := r.hc.runCommands()
	if len(commands) != 3 || slices.Contains(commands[2], "ORIGINAL_SCOPE") {
		t.Errorf("launches after retry = %q, want a fresh lead without ORIGINAL_SCOPE", commands)
	}
}
