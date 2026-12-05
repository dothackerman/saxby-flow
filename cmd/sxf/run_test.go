package main

import (
	"context"
	"errors"
	"os"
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
	tmp := t.TempDir()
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
	worktree := root + "-worktrees/issue-7"
	runTicket := func(hc *fakeHC, args ...string) error {
		t.Helper()
		inv, err := parseArgs(append([]string{"ticket", "7"}, args...))
		if err != nil {
			t.Fatal(err)
		}
		return runCommand(t.Context(), inv, hc.herdr())
	}
	finishes := func(address string) step {
		return turnEnds(address, "done").label("verdict", "done")
	}

	hc := newFakeHC(t)
	hc.expect(finishes("t1"), finishes("t2"))
	if err := runTicket(hc); err != nil {
		t.Fatal(err)
	}
	launches := leadLaunches(hc.calls())
	if len(launches) != 2 || !strings.Contains(launches[0], "run7-implement") || !strings.Contains(launches[1], "run7-review") || strings.Count(strings.Join(launches, " "), "lead=true") != 2 {
		t.Fatalf("launches: %q", launches)
	}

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
	put(t, worktree+"/uncommitted", "dirty", 0o644)
	hc = newFakeHC(t)
	hc.add(fakeTerm{address: "t1", cwd: worktree, status: "done", labels: map[string]string{"issue": "7", "lead": "true", "phase": "review", "verdict": "done"}})
	if err := runTicket(hc, "--resume"); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatal(err)
	}
}

func TestBadRunInput(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"spec", "bad"}, {"ticket", "0"}, {"ticket", "7", "--from", "pr"}, {"spec", "7", "--resume", "pr", "extra"}} {
		if err := dispatch(t.Context(), args); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	put(t, ".sxf/config/spec.md", "## review\nlead: bad\n", 0o644)
	if err := dispatch(t.Context(), []string{"spec", "7"}); err == nil || !strings.Contains(err.Error(), "line 2:") {
		t.Fatal(err)
	}
}

func TestRunPhaseInterruptedWhileWaiting(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1", status: "working"})
	hc.add(fakeTerm{address: "a", parent: "t1", status: "working"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hc.onCall(func(call string) {
		if call == "hc wait t1 --timeout 120 --json" {
			cancel()
		}
	})
	err := hc.herdr().runPhase(ctx, runInfo{Kind: "ticket", Issue: "7", Worktree: t.TempDir()}, phase{Name: "implement"}, "t1")
	want := "run #7: stopped in phase implement. The agents are interrupted and stay open in herdr.\n" +
		"Open the lead agent: hc attach t1\n" +
		"Continue the run: ./sxf ticket 7 --resume"
	if err == nil || err.Error() != want {
		t.Fatal(err)
	}
	if hc.term("a").labels["interrupted"] != "true" {
		t.Error("the working sub-agent is not marked as interrupted")
	}
	calls := hc.calls()
	for _, want := range []string{"hc interrupt a", "hc interrupt t1"} {
		if !slices.Contains(calls, want) {
			t.Errorf("missing %q in %q", want, calls)
		}
	}
}

func TestRunPhaseInterruptFailureIsReported(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1", status: "idle"})
	hc.breaks("hc interrupt t1", errors.New("interrupt failed"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hc.onCall(func(call string) {
		if call == "hc wait t1 --timeout 120 --json" {
			cancel()
		}
	})
	err := hc.herdr().runPhase(ctx, runInfo{Kind: "spec", Issue: "7", Worktree: t.TempDir()}, phase{Name: "review"}, "t1")
	for _, want := range []string{"stopped in phase review, but interrupting the agents failed", "interrupt failed", "hc attach t1", "./sxf spec 7 --resume"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q in %v", want, err)
		}
	}
}

func TestRunPhaseStoppedBeforeLeadStarted(t *testing.T) {
	hc := newFakeHC(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := hc.herdr().runPhase(ctx, runInfo{Kind: "ticket", Issue: "7"}, phase{Name: "review"}, "")
	if err == nil || err.Error() != "run #7: stopped before the lead agent of phase review started" || len(leadLaunches(hc.calls())) != 0 {
		t.Fatal(err, hc.calls())
	}
}

func TestInterruptNotice(t *testing.T) {
	got := interruptNotice("implement")
	for _, want := range []string{"phase implement: Ctrl-C received", "lead agent and its sub-agents", "15 to 60 seconds", "stay open in herdr", "Press Ctrl-C again to stop sxf at once", "not yet interrupted then keep working and nothing watches them"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if lines := strings.Split(got, "\n"); len(lines) != 2 || !strings.HasPrefix(lines[1], "phase implement: ") {
		t.Errorf("lines: %q", lines)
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
	err := dispatch(ctx, []string{"ticket", "7"})
	if err == nil || err.Error() != "run #7: stopped before an agent started" {
		t.Fatal(err)
	}
}

func TestRunPhaseDoneWithUncommittedChanges(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	worktree := t.TempDir()
	gitTest(t, worktree, "init")
	put(t, filepath.Join(worktree, "untracked"), "x", 0o644)
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1", status: "done"})
	hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	err := hc.herdr().runPhase(t.Context(), runInfo{Issue: "7", Worktree: worktree}, phase{Name: "implement"}, "t1")
	if err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatal(err)
	}
}

func TestRunPhaseIgnoresFailedTerminalLabel(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "parent")
	worktree := t.TempDir()
	gitTest(t, worktree, "init")
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "parent"})
	const label = "hc label parent issue=7 phase=implement where=#7 implement"
	hc.breaks(label, errors.New("label failed"))
	hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	p := phase{Name: "implement", Skill: "sxf-implement", Lead: model{Name: "opus", Effort: "high"}}
	if err := hc.herdr().runPhase(t.Context(), runInfo{Issue: "7", Worktree: worktree}, p, ""); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(hc.calls(), label) {
		t.Fatal(hc.calls())
	}
}
