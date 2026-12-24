package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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
	path := filepath.Join(r.root, ".sxf/runs/ticket-7.json")
	original := readAccessRecord(t, path)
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
		record := readAccessRecord(t, path)
		if record.RunID == "" || record.RunID != original.RunID || record.Version != "v1.0.0" || record.Attempt == "" || record.Attempt == original.Attempt || record.Completed ||
			!slices.Equal(record.EnvNames, wantNames) || !slices.Equal(record.WritableFolders, wantFolders) {
			t.Errorf("record at launch = %+v, want run %s, version %s, incomplete attempt different from %s, names %v, folders %v", record, original.RunID, original.Version, original.Attempt, wantNames, wantFolders)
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
	refreshed := readAccessRecord(t, path)
	if refreshed.Phase.Name != "implement" || !slices.Equal(refreshed.EnvNames, wantNames) || !slices.Equal(refreshed.WritableFolders, wantFolders) {
		t.Errorf("record after restart = %+v, want implement with names %v and folders %v", refreshed, wantNames, wantFolders)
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
		want = append(want, "--github", "https://github.com/owner/repo", "--github-worktree", r.worktree, "--writable", gitDir)
		if index != 3 {
			want = append(want, "--writable", worktrees)
		}
		want = append(want, "--writable", shared, "--writable", local, "--")
		if command := commands[index]; len(command) < len(want) || !slices.Equal(command[:len(want)], want) {
			t.Errorf("launch = %q, want prefix %q", command, want)
		}
	}
}

type savedAccess struct {
	RunID           string `json:"run_id"`
	Version         string
	Attempt         string
	Completed       bool
	Phase           struct{ Name string }
	EnvNames        []string `json:"env_names"`
	WritableFolders []string `json:"writable_folders"`
}

func readAccessRecord(t *testing.T, path string) savedAccess {
	t.Helper()
	var record savedAccess
	data, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("read %s: %v", path, err)
		return record
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Errorf("decode %s: %v", path, err)
	}
	return record
}

func requireUnchangedAccess(t *testing.T, path string, before savedAccess) {
	t.Helper()
	if after := readAccessRecord(t, path); !reflect.DeepEqual(after, before) {
		t.Errorf("saved run after rejected refresh = %+v, want %+v", after, before)
	}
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
	path := filepath.Join(r.root, ".sxf/runs/spec-7.json")
	before := readAccessRecord(t, path)
	checkUnchanged := func(t *testing.T) {
		t.Helper()
		requireUnchangedAccess(t, path, before)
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
	put(t, local, "[folders]\n"+access+"\n", 0o644)
	if out, err := run(refresh...); err == nil || !strings.Contains(out, "not a folder") {
		t.Fatalf("refresh with regular file as folder: %v\n%s", err, out)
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
		if out, err := run(refresh...); err == nil || !strings.Contains(out, "sxf spec 7 --resume review --refresh-access") || !strings.Contains(out, "permission denied") {
			t.Fatalf("refresh without record directory write access: %v\n%s", err, out)
		}
		checkUnchanged(t)
	})

	r.hc.expect(turnEnds("t3", "done").label("verdict", "done"))
	if out, err := run(refresh...); err != nil || !strings.Contains(out, "no additional environment variable names") {
		t.Fatalf("retry spec refresh: %v\n%s", err, out)
	}
	record := readAccessRecord(t, path)
	if !record.Completed || record.Phase.Name != "review" || len(record.EnvNames) != 0 || !slices.Equal(record.WritableFolders, []string{filepath.Dir(r.worktree)}) {
		t.Errorf("record after retry = %+v, want completed review with no extra names and only folder %s", record, filepath.Dir(r.worktree))
	}
	commands := r.hc.runCommands()
	if len(commands) != 3 || slices.Contains(commands[2], "ORIGINAL_SCOPE") {
		t.Errorf("launches after retry = %q, want a fresh lead without ORIGINAL_SCOPE", commands)
	}

	put(t, filepath.Join(config, "spec.md"), strings.Replace(originalWorkflow, "## review", "## --refresh-access", 1), 0o644)
	put(t, local, "[variables]\nNEW_SCOPE\n", 0o644)
	for i, args := range [][]string{{"--resume", "--refresh-access"}, {"--resume", "--refresh-access", "--refresh-access"}} {
		r.hc.expect(turnEnds([]string{"t4", "t5"}[i], "done").label("verdict", "done"))
		if out, err := run(args...); err != nil || strings.Contains(out, "environment passes NEW_SCOPE") != (i == 1) {
			t.Fatalf("restart phase named --refresh-access with %v: %v\n%s", args, err, out)
		}
	}
}

func TestBuiltCLIFailedRefreshSavePreservesCompletedRun(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	for _, file := range []string{"ticket-7.json.active", "ticket-7.json"} {
		t.Run(file, func(t *testing.T) {
			r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
			r.hc.expect(turnEnds("t1", "done").label("verdict", "done"), turnEnds("t2", "done").label("verdict", "done"))
			if out, err := r.run(); err != nil {
				t.Fatalf("start run: %v\n%s", err, out)
			}
			path := filepath.Join(r.root, ".sxf/runs/ticket-7.json")
			before := readAccessRecord(t, path)
			put(t, filepath.Join(r.root, ".sxf/config/access"), "[variables]\nNEW_SCOPE\n", 0o644)

			marker := path + ".active"
			blocked := filepath.Join(filepath.Dir(path), file)
			r.hc.onCall(func(call string) {
				if call != "hc ls --json" {
					return
				}
				if blocked == path {
					if err := os.Rename(path, path+".bak"); err != nil {
						t.Error(err)
					}
				}
				if err := os.Mkdir(blocked, 0o700); err != nil {
					t.Error(err)
				}
			})
			out, err := r.run("--resume", "implement", "--refresh-access")
			r.hc.onCall(nil)
			if err == nil || !strings.Contains(out, blocked) {
				t.Fatalf("expected failure saving %s: %v\n%s", blocked, err, out)
			}
			if err := os.Remove(blocked); err != nil {
				t.Fatal(err)
			}
			if blocked == path {
				if err := os.Rename(path+".bak", path); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Errorf("failed restart left an active marker: %v", err)
			}
			requireUnchangedAccess(t, path, before)
			if out, err := r.run("--resume"); err != nil || !strings.Contains(out, "environment passes ORIGINAL_SCOPE") {
				t.Errorf("resume previous run: %v\n%s", err, out)
			}
			if got := len(r.hc.runCommands()); got != 2 {
				t.Errorf("launches after failed restart and resume = %d, want two", got)
			}
		})
	}
}
