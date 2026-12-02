package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRunThroughCLI(t *testing.T) {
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
 'repo view') echo main ;;
  'pr list') echo '[{"headRefName":"issue-7","closingIssuesReferences":[{"id":"I_7"}]}]'  ;;
 'pr view') echo https://example.test/pull/7 ;;
 *) exit 1 ;;
esac
`, 0o755)
	put(t, filepath.Join(tmp, "hc"), `#!/bin/sh
case "$1" in
 ls) if [ "$#" -gt 2 ] && [ -n "$RESUME_AT" ]; then printf '{"hidden_finished":0,"terminals":[{"address":"t1","agent":"claude-code","state":"live","status":"done","turn":1,"cwd":"%s-worktrees/issue-7"}]}\n' "$PWD"; else echo '{"terminals":[]}'; fi ;;
 run) printf '%s\n' "$@" >> "$CALLS"; echo '{"address":"t1"}' ;;
 wait) echo '{"reason":"status","turn":1,"status":"done"}' ;;
 get) printf '{"created_ms":1,"labels":{"phase":"%s","verdict":"done"}}\n' "$RESUME_AT" ;;
 keep|label) ;;
 *) exit 1 ;;
esac
`, 0o755)
	put(t, filepath.Join(tmp, "herdr-app"), "#!/bin/sh\necho '{\"pane\":1}'\n", 0o755)
	t.Setenv("PATH", tmp+":"+os.Getenv("PATH"))
	calls := filepath.Join(tmp, "calls")
	t.Setenv("CALLS", calls)
	t.Chdir(root)
	if err := dispatch(t.Context(), []string{"ticket", "7"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(calls)
	got := string(b)
	if err != nil || !strings.Contains(got, "run7-implement") || !strings.Contains(got, "run7-review") || strings.Index(got, "run7-implement") > strings.Index(got, "run7-review") || strings.Count(got, "lead=true") != 2 {
		t.Fatalf("launches: %s, %v", got, err)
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
		t.Setenv("RESUME_AT", tc.previous)
		put(t, calls, "", 0o644)
		err := dispatch(t.Context(), append([]string{"ticket", "7"}, tc.args...))
		if tc.fail != "" {
			if err == nil || !strings.Contains(err.Error(), tc.fail) {
				t.Fatal(tc, err)
			}
		} else if err != nil {
			t.Fatal(tc, err)
		}
		b, err := os.ReadFile(calls)
		if err != nil || strings.Count(string(b), "lead=true") != tc.launches || strings.Contains(string(b), "run7-implement") {
			t.Fatalf("%v: %s %v", tc, b, err)
		}
	}
	put(t, root+"-worktrees/issue-7/uncommitted", "dirty", 0o644)
	if err := dispatch(t.Context(), []string{"ticket", "7", "--resume"}); err == nil || !strings.Contains(err.Error(), "uncommitted") {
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

type phaseCalls struct {
	mu    sync.Mutex
	calls []string
}

func (c *phaseCalls) add(call string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, call)
}

func (c *phaseCalls) has(call string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Contains(c.calls, call)
}

func (c *phaseCalls) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.calls, "|")
}

func phaseHerdr(handle func(call string) (string, error)) (herdr, *phaseCalls) {
	calls := &phaseCalls{}
	return herdr{exec: func(_ context.Context, _, tool string, args ...string) (string, error) {
		call := strings.Join(append([]string{tool}, args...), " ")
		calls.add(call)
		return handle(call)
	}, pause: func(context.Context, time.Duration) error { return nil }}, calls
}

func TestRunPhaseInterruptedWhileWaiting(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h, calls := phaseHerdr(func(call string) (string, error) {
		switch call {
		case "hc label t1 verdict=", "hc label a interrupted=true", "hc interrupt a", "hc interrupt t1":
			return "", nil
		case "hc ls --json":
			return `{"terminals":[{"address":"a","parent":"t1","state":"live"}]}`, nil
		case "hc get a --json", "hc get t1 --json":
			return `{"status":{"state":"working"}}`, nil
		case "hc wait t1 --timeout 120 --json":
			cancel()
			return "", context.Canceled
		}
		return "", errors.New("unexpected " + call)
	})
	err := h.runPhase(ctx, runInfo{Kind: "ticket", Issue: "7", Worktree: t.TempDir()}, phase{Name: "implement"}, "t1")
	want := "run #7: stopped in phase implement. The agents are interrupted and stay open in herdr.\n" +
		"Open the lead agent: hc attach t1\n" +
		"Continue the run: ./sxf ticket 7 --resume"
	if err == nil || err.Error() != want {
		t.Fatal(err)
	}
	for _, want := range []string{"hc label a interrupted=true", "hc interrupt a", "hc interrupt t1"} {
		if !calls.has(want) {
			t.Errorf("missing %q in %s", want, calls)
		}
	}
}

func TestRunPhaseInterruptFailureIsReported(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h, _ := phaseHerdr(func(call string) (string, error) {
		switch call {
		case "hc label t1 verdict=", "hc send t1 Continue your interrupted task.":
			return "", nil
		case "hc interrupt t1":
			return "", errors.New("interrupt failed")
		case "hc ls --json":
			return `{"terminals":[]}`, nil
		case "hc get t1 --json":
			return `{"status":{"state":"idle"}}`, nil
		case "hc wait t1 --timeout 120 --json":
			cancel()
			return "", context.Canceled
		}
		return "", errors.New("unexpected " + call)
	})
	err := h.runPhase(ctx, runInfo{Kind: "spec", Issue: "7", Worktree: t.TempDir()}, phase{Name: "review"}, "t1")
	for _, want := range []string{"stopped in phase review, but interrupting the agents failed", "interrupt failed", "hc attach t1", "./sxf spec 7 --resume"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q in %v", want, err)
		}
	}
}

func TestRunPhaseStoppedBeforeLeadStarted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h, calls := phaseHerdr(func(call string) (string, error) { return "", context.Canceled })
	err := h.runPhase(ctx, runInfo{Kind: "ticket", Issue: "7"}, phase{Name: "review"}, "")
	if err == nil || err.Error() != "run #7: stopped before the lead agent of phase review started" || strings.Contains(calls.String(), "hc run") {
		t.Fatal(err, calls)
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

func finishedLead(call string) (string, bool) {
	switch call {
	case "hc wait t1 --timeout 120 --json":
		return `{"reason":"status","status":"done","turn":1}`, true
	case "hc get t1 --json":
		return `{"labels":{"verdict":"done"},"status":{"state":"done"}}`, true
	}
	return "", false
}

func TestRunPhaseDoneWithUncommittedChanges(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	worktree := t.TempDir()
	gitTest(t, worktree, "init")
	put(t, filepath.Join(worktree, "untracked"), "x", 0o644)
	h, _ := phaseHerdr(func(call string) (string, error) {
		if out, ok := finishedLead(call); ok {
			return out, nil
		}
		switch call {
		case "hc label t1 verdict=", "hc send t1 Continue your interrupted task.":
			return "", nil
		case "hc ls --json":
			return `{"terminals":[]}`, nil
		}
		return "", errors.New("unexpected " + call)
	})
	err := h.runPhase(t.Context(), runInfo{Issue: "7", Worktree: worktree}, phase{Name: "implement"}, "t1")
	if err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatal(err)
	}
}

func TestRunPhaseIgnoresFailedTerminalLabel(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "parent")
	worktree := t.TempDir()
	gitTest(t, worktree, "init")
	h, calls := phaseHerdr(func(call string) (string, error) {
		if out, ok := finishedLead(call); ok {
			return out, nil
		}
		switch {
		case call == "hc ls --json":
			return `{"terminals":[]}`, nil
		case strings.HasPrefix(call, "hc run "):
			return `{"address":"t1"}`, nil
		case strings.HasPrefix(call, "herdr-app do terminal.keep"):
			return `{"pane":1}`, nil
		case call == "hc keep t1 --off":
			return "", nil
		case strings.HasPrefix(call, "hc label parent "):
			return "", errors.New("label failed")
		}
		return "", errors.New("unexpected " + call)
	})
	p := phase{Name: "implement", Skill: "sxf-implement", Lead: model{Name: "opus", Effort: "high"}}
	if err := h.runPhase(t.Context(), runInfo{Issue: "7", Worktree: worktree}, p, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(calls.String(), "hc label parent issue=7 phase=implement") {
		t.Fatal(calls)
	}
}
