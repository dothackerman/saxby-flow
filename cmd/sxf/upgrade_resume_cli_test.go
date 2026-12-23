package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	historicalResumeRelease = "v0.4.0"
	upgradedResumeRelease   = "v0.5.0"
)

func buildUpgradeResumeReleases(t *testing.T) string {
	t.Helper()
	releases := realTempDir(t)
	tag := exec.CommandContext(t.Context(), "git", "rev-parse", "--verify", "--quiet", "refs/tags/"+historicalResumeRelease)
	var oldSource string
	if err := tag.Run(); err == nil {
		archive := exec.CommandContext(t.Context(), "git", "archive", "refs/tags/"+historicalResumeRelease, "go.mod", "assets", "cmd/sxf")
		archive.Dir = "../.."
		data, err := archive.Output()
		if err != nil {
			t.Fatal(err)
		}
		source := t.TempDir()
		extract := exec.CommandContext(t.Context(), "tar", "-xf", "-", "-C", source)
		extract.Stdin = bytes.NewReader(data)
		if out, err := extract.CombinedOutput(); err != nil {
			t.Fatalf("extract %s: %v\n%s", historicalResumeRelease, err, out)
		}
		oldSource = filepath.Join(source, "cmd/sxf")
	} else {
		t.Skipf("historical resume requires the %s tag: %v", historicalResumeRelease, err)
	}
	for _, release := range []struct{ tag, source string }{
		{historicalResumeRelease, oldSource},
		{upgradedResumeRelease, "."},
	} {
		cmd := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-ldflags=-X main.version="+release.tag, "-o", filepath.Join(releases, release.tag), ".")
		cmd.Dir = release.source
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", release.tag, err, out)
		}
	}
	return releases
}

func TestPublishedInstallerUpgradesV040AndResumesRecordedRun(t *testing.T) {
	r := newResumeCLIWithReleases(t, buildUpgradeResumeReleases(t), historicalResumeRelease, upgradedResumeRelease)
	shared := filepath.Join(r.home, ".local/bin/sxf")
	if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(r.older, shared); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"claude", "codex"} {
		put(t, filepath.Join(r.bin, tool), "#!/bin/sh\nexit 1\n", 0o755)
	}
	r.extra = []string{"SXF_TEST_LATEST_RELEASE=" + upgradedResumeRelease}
	r.git(filepath.Dir(r.root), "clone", "origin", "second")
	second := filepath.Join(filepath.Dir(r.root), "second")

	recordedFolder, currentFolder := realTempDir(t), realTempDir(t)
	runWorktrees := filepath.Dir(r.worktree)
	data, err := os.ReadFile("testdata/resume/v0.4.0-ticket-7.json")
	if err != nil {
		t.Fatalf("read historical v0.4.0 ticket record: %v", err)
	}
	record := strings.NewReplacer(
		`"@checkout@"`, strconv.Quote(r.root),
		`"@checkout@-worktrees/7"`, strconv.Quote(runWorktrees),
		`"@recorded-folder@"`, strconv.Quote(recordedFolder),
	).Replace(string(data))
	put(t, filepath.Join(r.root, ".sxf/runs/ticket-7.json"), record, 0o600)
	r.git(r.root, "worktree", "add", "-qb", "issue-7", r.worktree, "origin/issue-7")
	const transcript = "0bb8a04e-322e-4686-8543-a12a645a2ab5"
	r.hc.add(fakeTerm{
		address: "t1", name: "run7-implement", cwd: r.worktree, state: "finished", reason: "stopped_by_restart",
		argv: []string{
			r.older, "agent-env", "ORIGINAL_SCOPE", "--writable", filepath.Join(r.root, ".git"),
			"--writable", runWorktrees, "--writable", recordedFolder, "--", "claude", "--permission-mode", "auto",
			"--model", "claude-opus", "--effort", "high", "--disallowedTools", "Agent,Task,Workflow", "--session-id", transcript, "/sxf-implement",
		},
		labels: map[string]string{
			"issue": "7", "lead": "true", "phase": "implement", "where": "#7 implement", "transcript": "claude:" + transcript,
			"sxf-agent-id": "lead", "sxf-checkout": r.root, "sxf-kind": "ticket",
			"sxf-run": "b21e64f6d764b715d9b763e67165de47", "sxf-attempt": "ec6afbb7695ade525ebb9b4ba640964c",
		},
	})
	put(t, filepath.Join(r.root, ".sxf/config/ticket.md"), changedWorkflow, 0o644)
	put(t, filepath.Join(r.root, ".sxf/config/spec.md"), changedWorkflow, 0o644)
	put(t, filepath.Join(r.root, ".sxf/config/access"), "[variables]\nCHANGED_SCOPE\n[folders]\n"+currentFolder+"\n", 0o644)

	installer, err := filepath.Abs("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	pin := filepath.Join(r.root, ".sxf/version")
	shippedSkill := filepath.Join(r.root, ".agents/skills/sxf-implement/SKILL.md")
	put(t, shippedSkill, "previous instructions\n", 0o644)
	put(t, pin, "../invalid\n", 0o644)
	if out, err := r.invoke(r.root, "sh", installer, "--no-input"); err == nil ||
		!strings.Contains(out, ".sxf/version") || !strings.Contains(out, "published release tag") {
		t.Fatalf("installer should explain how to correct the pin: %v\n%s", err, out)
	}
	if data, err := os.ReadFile(shippedSkill); err != nil || string(data) != "previous instructions\n" {
		t.Fatalf("invalid pin changed shipped instructions: %q %v", data, err)
	}
	put(t, pin, historicalResumeRelease+"\n", 0o644)
	if out, err := r.invoke(r.root, "sh", installer); err != nil {
		t.Fatalf("upgrade with the published installer: %v\n%s", err, out)
	}
	for _, check := range []struct{ dir, version string }{
		{r.home, upgradedResumeRelease},
		{r.root, upgradedResumeRelease},
		{second, historicalResumeRelease},
	} {
		if out, err := r.invoke(check.dir, shared, "--version"); err != nil || strings.TrimSpace(out) != check.version {
			t.Fatalf("sxf --version in %s = %q, %v; want %s", check.dir, out, err, check.version)
		}
	}

	run := func(args []string, expectedOutput ...string) [][]string {
		t.Helper()
		start := len(r.hc.runCommands())
		var probed atomic.Bool
		if len(args) != 0 {
			r.hc.onCall(func(call string) {
				if !strings.HasPrefix(call, "hc wait ") || !probed.CompareAndSwap(false, true) {
					return
				}
				check := func(want string, competing ...string) {
					ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
					defer cancel()
					cmd := exec.CommandContext(ctx, shared, competing...)
					cmd.Dir, cmd.Env = r.root, r.command(r.root, shared).Env
					output, err := cmd.CombinedOutput()
					unexpectedLock := want != "locked" && strings.Contains(string(output), "locked")
					if ctx.Err() != nil || err == nil || unexpectedLock || !strings.Contains(string(output), want) {
						t.Errorf("historical resume %v during %s: %v = %q, %v (context: %v), want %q", args, call, competing, output, err, ctx.Err(), want)
					}
				}
				check("locked", "ticket", "7", "--resume")
				check("locked", "spec", "7")
				check("locked", "spec", "7", "--resume")
				check("locked", "spec", "7", "--resume", "implement")
				check("no phase is named", "ticket", "8", "--resume", "unknown")
			})
		}
		out, err := r.invoke(r.root, shared, append([]string{"ticket", "7"}, args...)...)
		r.hc.onCall(nil)
		if len(args) != 0 && !probed.Load() {
			t.Errorf("historical resume %v never reached the handoff contention probe", args)
		}
		if err != nil {
			t.Fatalf("sxf ticket 7 %v: %v\n%s", args, err, out)
		}
		for _, want := range expectedOutput {
			if !strings.Contains(out, want) {
				t.Errorf("sxf ticket 7 %v missing %q in:\n%s", args, want, out)
			}
		}
		commands := r.hc.runCommands()[start:]
		if len(commands) != 2 {
			t.Fatalf("sxf ticket 7 %v: expected two lead launches, got %q", args, commands)
		}
		return commands
	}
	checkScope := func(commands [][]string, release, variable, folder string) {
		t.Helper()
		want := []string{
			release, "agent-env", variable,
		}
		if release != r.older {
			want = append(want, "--github", "https://github.com/owner/repo", "--github-git-dir", filepath.Join(r.root, ".git"))
		}
		want = append(want, "--writable", filepath.Join(r.root, ".git"), "--writable", runWorktrees, "--writable", folder, "--")
		for _, command := range commands {
			if len(command) < len(want) || !slices.Equal(command[:len(want)], want) {
				t.Errorf("launch has incorrect release or access scope: %q; want prefix %q", command, want)
			}
		}
	}
	path := filepath.Join(r.root, ".sxf/runs/ticket-7.json")
	before := readAccessRecord(t, path)
	const versionNotice = "run uses recorded sxf version v0.4.0; checkout pins v0.5.0"
	out, err := r.invoke(r.root, shared, "ticket", "7", "--resume", "implement", "--refresh-access")
	if err == nil || !strings.Contains(out, versionNotice) || !strings.Contains(out, "sxf v0.4.0 does not support --refresh-access") || len(r.hc.runCommands()) != 0 {
		t.Fatalf("refresh of a run pinned to an older release: %v\n%s", err, out)
	}
	requireUnchangedAccess(t, path, before)
	r.hc.expect(startsIdle("t2"), turnEnds("t2", "done").label("verdict", "done"), turnEnds("t3", "done").label("verdict", "done"))
	continued := run([]string{"--resume"}, versionNotice, "lead=opus:high, reviewer=gpt-old:high")
	checkScope(continued, r.older, "ORIGINAL_SCOPE", recordedFolder)
	if i := slices.Index(continued[0], "--resume"); i < 0 || i+1 == len(continued[0]) || continued[0][i+1] != transcript {
		t.Errorf("plain resume did not revive the recorded lead transcript: %q", continued[0])
	}

	r.hc.expect(turnEnds("t4", "done").label("verdict", "done"), turnEnds("t5", "done").label("verdict", "done"))
	restarted := run([]string{"--resume", "implement"}, versionNotice, "lead=opus:low, reviewer=gpt-new:low")
	checkScope(restarted, r.older, "ORIGINAL_SCOPE", recordedFolder)

	r.hc.expect(turnEnds("t6", "done").label("verdict", "done"), turnEnds("t7", "done").label("verdict", "done"))
	fresh := run(nil, "lead=opus:low, reviewer=gpt-new:low")
	checkScope(fresh, r.newer, "CHANGED_SCOPE", currentFolder)
}
