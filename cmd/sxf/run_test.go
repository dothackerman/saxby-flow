package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func leadLaunches(calls []string) []string {
	var launches []string
	for _, call := range calls {
		if strings.HasPrefix(call, "hc run ") {
			launches = append(launches, call)
		}
	}
	return launches
}

func TestRunThroughCLI(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	tmp := realTempDir(t)
	root := filepath.Join(tmp, "repo")
	gitTest(t, tmp, "init", "--bare", "-b", "main", "origin")
	gitTest(t, tmp, "clone", "origin", "repo")
	for _, p := range []string{".claude/skills/sxf-implement/SKILL.md", ".agents/skills/sxf-code-review/SKILL.md"} {
		put(t, filepath.Join(root, p), "skill", 0o644)
	}
	put(t, filepath.Join(root, ".sxf/config/ticket.md"), "## implement\nskill: sxf-implement\nlead: opus:high\n## review\nskill: sxf-code-review\nlead: gpt-test:low\n", 0o644)
	gitTest(t, root, "add", ".")
	gitTest(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-m", "install")
	gitTest(t, root, "push", "origin", "main", "HEAD:refs/heads/issue-7")
	put(t, filepath.Join(tmp, "gh"), `#!/bin/sh
case "$1 $2" in
 'issue view') echo '{"id":"I_7","state":"OPEN"}'  ;;
 'repo view') echo '{"defaultBranchRef":{"name":"main"},"url":"https://github.com/owner/repo"}' ;;
  'pr list') echo '[{"headRefName":"issue-7","closingIssuesReferences":[{"id":"I_7"}]}]'  ;;
 'pr view') echo https://example.test/pull/7 ;;
 *) exit 1 ;;
esac
`, 0o755)
	t.Setenv("PATH", tmp+":"+os.Getenv("PATH"))
	t.Chdir(root)
	worktree := root + "-worktrees/7/issue-7"
	runTicketTo := func(out *terminalOutput, hc *fakeHC, args ...string) error {
		t.Helper()
		inv, err := parseArgs(append([]string{"ticket", "7"}, args...))
		if err != nil {
			t.Fatal(err)
		}
		return runCommand(t.Context(), inv, hc.client(), out, hc.pause)
	}
	runTicket := func(hc *fakeHC, args ...string) error {
		t.Helper()
		return runTicketTo(discardOutput(), hc, args...)
	}
	finishes := func(address string) step {
		return turnEnds(address, "done").label("verdict", "done")
	}
	t.Run("a second supervisor cannot start the same work item", func(t *testing.T) {
		hc := newFakeHC(t)
		hc.expect(finishes("t1"), finishes("t2"))
		var secondErr error
		attempted := false
		hc.onCall(func(call string) {
			if !attempted && strings.HasPrefix(call, "hc wait t1 ") {
				attempted = true
				secondErr = runTicket(newFakeHC(t))
			}
		})
		if err := runTicket(hc); err != nil {
			t.Fatal(err)
		}
		if !attempted || secondErr == nil || !strings.Contains(secondErr.Error(), "supervisor") {
			t.Fatalf("second supervisor: attempted %v, error %v", attempted, secondErr)
		}
	})

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(root, ".sxf/config/env.md")
	for _, tc := range []struct {
		name, source string
		names        []string
	}{
		{name: "missing"},
		{name: "no names", source: "# Environment\n    Example: FOO"},
		{
			name: "names from starting checkout", source: "JAVA_HOME\nGOPRIVATE\nHOME\nJAVA_HOME\nLC_ALL\n",
			names: []string{"JAVA_HOME", "GOPRIVATE", "HOME", "LC_ALL"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.source != "" {
				put(t, envPath, tc.source, 0o644)
			}
			hc := newFakeHC(t)
			hc.expect(finishes("t1"), finishes("t2"))
			if len(tc.names) > 0 {
				put(t, filepath.Join(worktree, ".sxf/config/env.md"), "BRANCH_ONLY\n", 0o644)
				gitTest(t, worktree, "add", ".sxf/config/env.md")
				gitTest(t, worktree, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-m", "change run branch environment")
				hc.onCall(func(call string) {
					if strings.HasPrefix(call, "hc wait t1 ") {
						put(t, envPath, "CHANGED_DURING_PHASE\n", 0o644)
					}
				})
			}
			var output bytes.Buffer
			if err := runTicketTo(newOutput(&output, io.Discard, time.Now), hc); err != nil {
				t.Fatal(err)
			}
			if len(tc.names) > 0 {
				changed, err := os.ReadFile(envPath)
				if err != nil || string(changed) != "CHANGED_DURING_PHASE\n" {
					t.Fatalf("env.md after first phase: %q, %v", changed, err)
				}
			}
			launches := leadLaunches(hc.calls())
			if len(launches) != 2 || !strings.Contains(launches[0], "run7-implement") || !strings.Contains(launches[1], "run7-review") || strings.Count(strings.Join(launches, " "), "lead=true") != 2 {
				t.Fatalf("launches: %q", launches)
			}
			for i, program := range []string{"claude", "codex"} {
				want := slices.Concat([]string{executable, "agent-env"}, tc.names, []string{"--", program})
				got := hc.runCommands()[i]
				if len(got) < len(want) || !slices.Equal(got[:len(want)], want) || !filepath.IsAbs(got[0]) {
					t.Fatalf("lead argv: %q, want prefix %q", got, want)
				}
			}
			checkEnvSummary(t, output.String(), tc.names)
		})
	}

	t.Run("resume lead discovery", func(t *testing.T) {
		run := runInfo{Issue: "7", Worktree: worktree}
		t.Run("newest remaining lead", func(t *testing.T) {
			hc := newFakeHC(t)
			hc.addReviewLead(run, "older", 10)
			hc.addReviewLead(run, "removed", 30)
			hc.addReviewLead(run, "newer", 20)
			hc.onCall(func(call string) {
				if call == "hc get removed --json" {
					hc.remove("removed")
				}
			})
			hc.expect(finishes("newer"))
			if err := runTicket(hc, "--resume"); err != nil {
				t.Fatal(err)
			}
			if newer, older := hc.sent("newer"), hc.sent("older"); len(newer) != 1 || len(older) != 0 {
				t.Errorf("messages to newer lead = %q, to older lead = %q", newer, older)
			}
		})
		t.Run("all leads removed", func(t *testing.T) {
			hc := newFakeHC(t)
			hc.addReviewLead(run, "older", 10)
			hc.addReviewLead(run, "newer", 20)
			hc.onCall(func(call string) {
				if call == "hc get older --json" {
					hc.remove("older")
				}
				if call == "hc get newer --json" {
					hc.remove("newer")
				}
			})
			const want = "no live lead agent for this run. Start a fresh lead with --resume <phase>"
			if err := runTicket(hc, "--resume"); err == nil || err.Error() != want {
				t.Errorf("resume error = %v, want %q", err, want)
			}
		})
		for _, tc := range []struct {
			name, call string
			exit       int
		}{
			{"listing failure", "hc ls --all --json --label issue=7 --label lead=true", 3},
			{"read failure", "hc get lead --json", 11},
		} {
			t.Run(tc.name, func(t *testing.T) {
				hc := newFakeHC(t)
				hc.addReviewLead(run, "lead", 10)
				want := hc.exitErr(tc.exit)
				hc.breaks(tc.call, want)
				if err := runTicket(hc, "--resume"); !errors.Is(err, want) {
					t.Errorf("resume error = %v, want %v", err, want)
				}
			})
		}
	})

	for _, tc := range []struct {
		args     []string
		previous string
		launches int
		fail     string
	}{
		{[]string{"--resume", "review"}, "", 1, ""},
		{[]string{"--resume", "missing"}, "", 0, "no phase"},
		{[]string{"--resume"}, "", 0, "--resume <phase>"},
		{[]string{"--resume"}, "implement", 1, ""},
		{[]string{"--resume"}, "review", 0, ""},
	} {
		hc := newFakeHC(t)
		next := "t1"
		if tc.previous != "" {
			hc.add(fakeTerm{
				address: "t1", name: "run7-" + tc.previous, cwd: worktree, status: "done", createdMS: 1,
				labels: map[string]string{"issue": "7", "lead": "true", "phase": tc.previous, "verdict": "done"},
			})
			next = "t2"
		}
		if tc.launches > 0 {
			hc.expect(finishes(next))
		}
		err := runTicket(hc, tc.args...)
		if tc.fail != "" {
			if err == nil || !strings.Contains(err.Error(), tc.fail) {
				t.Fatal(tc, err)
			}
		} else if err != nil {
			t.Fatal(tc, err)
		}
		launches := leadLaunches(hc.calls())
		if len(launches) != tc.launches || strings.Contains(strings.Join(launches, " "), "run7-implement") {
			t.Fatalf("%v: %q", tc, launches)
		}
	}
	t.Run("resolve interrupted sub-agents before advancing a done phase", func(t *testing.T) {
		hc := newFakeHC(t)
		hc.add(fakeTerm{address: "t1", cwd: worktree, status: "done", labels: map[string]string{
			"issue": "7", "lead": "true", "phase": "implement", "verdict": "done",
		}})
		hc.add(fakeTerm{address: "a", parent: "t1", labels: map[string]string{"interrupted": "resuming"}})
		hc.add(fakeTerm{address: "b", parent: "t1", labels: map[string]string{"interrupted": "submitted"}})
		hc.add(fakeTerm{address: "c", parent: "t1", labels: map[string]string{"interrupted": "ready"}})
		err := runTicket(hc, "--resume")
		checkResumeReport(t, err,
			"Sub-agent a: Continue message delivery is uncertain",
			"Sub-agent b: Herdr submitted the continue message earlier. Cleared the interruption label.",
			"Sub-agent c: Recovery is pending in a completed phase. Skipped the send",
			"Lead agent t1: Phase verdict is done. Skipped the continue message",
		)
		if launches := leadLaunches(hc.calls()); len(launches) != 0 {
			t.Errorf("next phase started with unresolved sub-agent recovery: %q", launches)
		}
		if got := hc.term("b").labels["interrupted"]; got != "" {
			t.Errorf("sub-agent b still has an interruption label %q", got)
		}
		for _, address := range []string{"a", "c"} {
			if err := hc.client().label(t.Context(), address, map[string]string{"interrupted": ""}); err != nil {
				t.Fatal(err)
			}
		}
		hc.expect(finishes("t2"))
		if err := runTicket(hc, "--resume"); err != nil {
			t.Fatal(err)
		}
		if launches := leadLaunches(hc.calls()); len(launches) != 1 || !strings.Contains(launches[0], "run7-review") {
			t.Errorf("expected to start only the review phase, got %q", launches)
		}
		if verdict := hc.term("t1").labels["verdict"]; verdict != "done" {
			t.Errorf("completed lead's verdict = %q, want done", verdict)
		}
		for _, address := range []string{"t1", "a", "b", "c"} {
			if got := hc.sent(address); len(got) != 0 {
				t.Errorf("unexpected continue to %s: %q", address, got)
			}
		}
	})
	put(t, worktree+"/uncommitted", "dirty", 0o644)
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1", cwd: worktree, status: "done", labels: map[string]string{"issue": "7", "lead": "true", "phase": "review", "verdict": "done"}})
	if err := runTicket(hc, "--resume"); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatal(err)
	}
}

func checkEnvSummary(t *testing.T, output string, names []string) {
	t.Helper()
	var messages []string
	for line := range strings.SplitSeq(output, "\n") {
		_, message, _ := strings.Cut(line, " ")
		messages = append(messages, message)
	}
	summary := slices.IndexFunc(messages, func(message string) bool { return strings.HasPrefix(message, "run #7: branch ") })
	if summary < 0 || summary+2 >= len(messages) {
		t.Fatalf("missing run summary in %q", output)
	}
	next := summary + 1
	if len(names) > 0 {
		if want := "run #7: env.md passes " + strings.Join(names, ", "); messages[next] != want {
			t.Fatalf("after run summary got %q, want %q", messages[next], want)
		}
		next++
	} else if strings.Contains(output, "env.md passes") {
		t.Fatalf("unexpected env.md summary in %q", output)
	}
	if !strings.HasPrefix(messages[next], "phase implement: skill=") {
		t.Fatalf("first phase missing after run summary in %q", output)
	}
}

func TestRunPreparationProgress(t *testing.T) {
	tmp := realTempDir(t)
	seed := filepath.Join(tmp, "seed")
	gitTest(t, tmp, "init", "--bare", "-b", "trunk", "origin")
	gitTest(t, tmp, "clone", "origin", "seed")
	put(t, filepath.Join(seed, ".claude/skills/sxf-implement/SKILL.md"), "skill", 0o644)
	const config = "## implement\nskill: sxf-implement\nlead: opus:high\n"
	put(t, filepath.Join(seed, ".sxf/config/ticket.md"), config, 0o644)
	put(t, filepath.Join(seed, ".sxf/config/spec.md"), config, 0o644)
	gitTest(t, seed, "add", ".")
	gitTest(t, seed, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-m", "install")
	base := gitTest(t, seed, "rev-parse", "HEAD")
	head := gitTest(t, seed, "-c", "user.name=Test", "-c", "user.email=test@example.org",
		"commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "work on issue")
	gitTest(t, seed, "push", "origin", "trunk", head+":refs/heads/issue-7")

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(tmp, "git"), `#!/bin/sh
printf 'git %s\n' "$*" >> "$EVENTS"
[ "git $*" != "$FAIL_COMMAND" ] || exit 1
exec "$REAL_GIT" "$@"
`, 0o755)
	put(t, filepath.Join(tmp, "gh"), `#!/bin/sh
printf 'gh %s %s\n' "$1" "$2" >> "$EVENTS"
[ "gh $1 $2" != "$FAIL_COMMAND" ] || exit 1
case "$1 $2" in
 'issue view') echo '{"id":"I_7","state":"OPEN"}' ;;
 'repo view') echo '{"defaultBranchRef":{"name":"trunk"},"url":"https://github.com/owner/repo"}' ;;
 'pr list') echo '[{"headRefName":"issue-7","closingIssuesReferences":[{"id":"I_7"}]}]' ;;
 'pr view') echo https://example.test/pull/7 ;;
 *) exit 1 ;;
esac
`, 0o755)
	t.Setenv("REAL_GIT", realGit)
	t.Setenv("HC_TERMINAL_ID", "")

	for _, tc := range []struct {
		name, kind    string
		args          []string
		fail, wantErr string
		lines         int
		existing      bool
	}{
		{name: "issue lookup fails", kind: "ticket", fail: "gh issue view", wantErr: "gh issue:", lines: 1},
		{name: "repo lookup fails", kind: "ticket", fail: "gh repo view", wantErr: "gh repo:", lines: 1},
		{name: "unpushed default branch", kind: "ticket", wantErr: "unpushed commits", lines: 2},
		{name: "default branch fetch fails", kind: "spec", fail: "git fetch -q origin +refs/heads/trunk:refs/remotes/origin/trunk", wantErr: "git fetch:", lines: 2},
		{name: "branch lookup fails", kind: "ticket", fail: "gh pr list", wantErr: "gh pr:", lines: 3},
		{name: "worktree fetch fails", kind: "ticket", fail: "git fetch -q origin", wantErr: "git fetch:", lines: 4},
		{name: "adopt required", kind: "ticket", wantErr: "Then start the run with --adopt", lines: 4},
		{name: "new worktree", kind: "ticket", args: []string{"--adopt"}, lines: 4},
		{name: "existing worktree", kind: "spec", lines: 4, existing: true},
		{name: "resume", kind: "ticket", args: []string{"--resume"}, lines: 4, existing: true},
		{name: "resume named phase", kind: "ticket", args: []string{"--resume", "implement"}, lines: 4, existing: true},
		{name: "unknown phase", kind: "ticket", args: []string{"--resume", "unknown"}, wantErr: "no phase"},
		{name: "missing skill", kind: "spec", wantErr: "missing skills", lines: 4, existing: true},
		{name: "bad config", kind: "spec", wantErr: "line 2:"},
		{name: "bad env", kind: "ticket", wantErr: "env.md:\nline 2: expected a name\nline 3: expected a name"},
		{name: "bad env before unknown phase", kind: "ticket", args: []string{"--resume", "unknown"}, wantErr: "env.md:\nline 2: expected a name\nline 3: expected a name"},
		{name: "env directory", kind: "ticket", wantErr: "env.md: is a directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := realTempDir(t)
			root := filepath.Join(dir, "repo")
			gitTest(t, dir, "clone", filepath.Join(tmp, "origin"), "repo")
			worktree := root + "-worktrees/7/issue-7"
			if tc.existing {
				gitTest(t, root, "worktree", "add", "-b", "issue-7", worktree, "origin/issue-7")
			}
			switch tc.name {
			case "missing skill":
				if err := os.Remove(filepath.Join(worktree, ".claude/skills/sxf-implement/SKILL.md")); err != nil {
					t.Fatal(err)
				}
			case "unpushed default branch":
				gitTest(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org",
					"commit", "--allow-empty", "-m", "local only")
			case "bad config":
				put(t, filepath.Join(root, ".sxf/config/spec.md"), "## implement\nlead: bad\n", 0o644)
				put(t, filepath.Join(root, ".sxf/config/env.md"), "FOO=secret", 0o600)
			case "bad env", "bad env before unknown phase":
				put(t, filepath.Join(root, ".sxf/config/env.md"), "# Environment\nFOO=secret\nexport BAR\n", 0o600)
			case "env directory":
				if err := os.Mkdir(filepath.Join(root, ".sxf/config/env.md"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(root)
			t.Setenv("PATH", tmp+":"+os.Getenv("PATH"))
			t.Setenv("FAIL_COMMAND", tc.fail)
			inv, err := parseArgs(append([]string{tc.kind, "7"}, tc.args...))
			if err != nil {
				t.Fatal(err)
			}
			wantErr := tc.wantErr
			if strings.HasPrefix(wantErr, "env.md:") {
				wantErr = filepath.Join(root, ".sxf/config", wantErr)
			}
			events := recordRunEvents(t, inv, worktree, wantErr)
			want := []string{
				"run #7: reading " + tc.kind + " #7 and the repo on GitHub",
				"run #7: checking that trunk is pushed",
				"run #7: finding or creating the run branch on GitHub",
				"run #7: fetching and preparing the run worktree",
			}
			programs := []string{
				"git rev-parse --show-toplevel",
				"git fetch -q origin +refs/heads/trunk:refs/remotes/origin/trunk",
				"gh pr list",
				"git check-ref-format --branch issue-7",
			}
			checkPreparationEvents(t, events, want[:tc.lines], programs[:tc.lines],
				tc.wantErr, "run #7: branch issue-7, worktree "+worktree+", base ref "+base)
		})
	}
}

func recordRunEvents(t *testing.T, inv invocation, worktree, wantErr string) []string {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(t.TempDir(), "events"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	t.Setenv("EVENTS", file.Name())

	hc := newFakeHC(t)
	hc.onCall(func(call string) {
		if _, err := fmt.Fprintln(file, call); err != nil {
			t.Error(err)
		}
	})
	if inv.Resume && inv.Phase == "" {
		hc.add(fakeTerm{
			address: "t1", cwd: worktree, status: "done",
			labels: map[string]string{"issue": "7", "lead": "true", "phase": "implement", "verdict": "done"},
		})
	} else if wantErr == "" {
		hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	}
	err = runCommand(t.Context(), inv, hc.client(), newOutput(file, io.Discard, time.Now), hc.pause)
	if wantErr == "" {
		if err != nil {
			t.Fatal(err)
		}
	} else if err == nil || !strings.Contains(err.Error(), wantErr) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("run error = %v, want %q", err, wantErr)
	}
	data, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func checkPreparationEvents(t *testing.T, events, want, programs []string, wantErr, summary string) {
	t.Helper()
	if len(want) == 0 {
		if len(events) != 0 {
			t.Fatalf("events before validation error: %q", events)
		}
		return
	}
	n := 0
	for i, event := range events {
		stamp, message, _ := strings.Cut(event, " ")
		switch stamp {
		case "git", "gh":
			continue
		case "hc":
			t.Fatalf("hc called before summary: %q", events)
		}
		if _, err := time.Parse("15:04:05", stamp); err != nil {
			t.Fatal(event, err)
		}
		if wantErr == "" && message == summary && n == len(want) {
			return
		}
		if n >= len(want) || message != want[n] || n == 0 && i != 0 || i+1 >= len(events) || events[i+1] != programs[n] {
			t.Fatalf("unexpected progress or command order: %q", events)
		}
		n++
	}
	if wantErr == "" || n != len(want) {
		t.Fatalf("incomplete preparation output: %q", events)
	}
}

func TestBadRunInput(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"spec", "bad"}, {"ticket", "0"}, {"ticket", "7", "--from", "pr"}, {"spec", "7", "--resume", "pr", "extra"}} {
		if err := dispatch(t.Context(), args, discardOutput()); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	put(t, ".sxf/config/spec.md", "## review\nlead: bad\n", 0o644)
	if err := dispatch(t.Context(), []string{"spec", "7"}, discardOutput()); err == nil || !strings.Contains(err.Error(), "line 2:") {
		t.Fatal(err)
	}
}

func TestStoppedBeforeAgents(t *testing.T) {
	failure := errors.New("git fetch: signal: interrupt")
	ctx, cancel := context.WithCancel(t.Context())
	if got := stoppedBeforeAgents(ctx, "7", failure); got != failure {
		t.Fatal(got)
	}
	cancel()
	got := stoppedBeforeAgents(ctx, "7", failure)
	if got == nil || got.Error() != "run #7: stopped before an agent started" {
		t.Fatal(got)
	}
}

func TestRunStoppedBeforeAnyAgent(t *testing.T) {
	bin := t.TempDir()
	put(t, filepath.Join(bin, "git"), "#!/bin/sh\nkill -INT $$\n", 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	root := t.TempDir()
	put(t, filepath.Join(root, ".sxf/config/ticket.md"), "## implement\nskill: sxf-implement\nlead: opus:high\n", 0o644)
	t.Chdir(root)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	time.AfterFunc(100*time.Millisecond, cancel)
	err := dispatch(ctx, []string{"ticket", "7"}, discardOutput())
	if err == nil || err.Error() != "run #7: stopped before an agent started" {
		t.Fatal(err)
	}
}
