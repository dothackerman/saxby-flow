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
	runTicketTo := func(out *terminalOutput, hc *fakeHC, args ...string) error {
		t.Helper()
		inv, err := parseArgs(append([]string{"ticket", "7"}, args...))
		if err != nil {
			t.Fatal(err)
		}
		return runCommand(t.Context(), inv, hc.herdr(), out)
	}
	runTicket := func(hc *fakeHC, args ...string) error {
		t.Helper()
		return runTicketTo(discardOutput(), hc, args...)
	}
	finishes := func(address string) step {
		return turnEnds(address, "done").label("verdict", "done")
	}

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
	tmp := t.TempDir()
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
			dir := t.TempDir()
			root := filepath.Join(dir, "repo")
			gitTest(t, dir, "clone", filepath.Join(tmp, "origin"), "repo")
			worktree := root + "-worktrees/issue-7"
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
	err = runCommand(t.Context(), inv, hc.herdr(), newOutput(file, io.Discard, time.Now))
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
	err := hc.herdr().runPhase(ctx, runInfo{Kind: "ticket", Issue: "7", Worktree: t.TempDir()}, phase{Name: "implement"}, "t1", discardOutput())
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
	err := hc.herdr().runPhase(ctx, runInfo{Kind: "spec", Issue: "7", Worktree: t.TempDir()}, phase{Name: "review"}, "t1", discardOutput())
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
	err := hc.herdr().runPhase(ctx, runInfo{Kind: "ticket", Issue: "7"}, phase{Name: "review"}, "", discardOutput())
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
	err := dispatch(ctx, []string{"ticket", "7"}, discardOutput())
	if err == nil || err.Error() != "run #7: stopped before an agent started" {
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
	if err := hc.herdr().runPhase(t.Context(), runInfo{Issue: "7", Worktree: worktree}, p, "", discardOutput()); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(hc.calls(), label) {
		t.Fatal(hc.calls())
	}
}

func (s *spinnerTest) drain() []streamEvent {
	var events []streamEvent
	for {
		select {
		case e := <-s.events:
			events = append(events, e)
		default:
			return events
		}
	}
}

func screenRows(events []streamEvent) []string {
	rows := []string{""}
	col := 0
	for _, e := range events {
		for _, r := range e.text {
			row := &rows[len(rows)-1]
			switch r {
			case '\r':
				col = 0
			case '\n':
				rows = append(rows, "")
				col = 0
			default:
				line := []rune(*row)
				for len(line) <= col {
					line = append(line, ' ')
				}
				line[col] = r
				*row = string(line)
				col++
			}
		}
	}
	for i := range rows {
		rows[i] = strings.TrimRight(rows[i], " ")
	}
	return rows
}

func TestRunPhaseSpinnerIsGoneWhenThePhaseIsDone(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	worktree := t.TempDir()
	gitTest(t, worktree, "init")
	hc := newFakeHC(t)
	hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	s := newSpinnerTest(t, true)
	p := phase{Name: "implement", Skill: "sxf-implement", Lead: model{Name: "opus", Effort: "high"}}
	if err := hc.herdr().runPhase(t.Context(), runInfo{Issue: "7", Worktree: worktree}, p, "", s.out); err != nil {
		t.Fatal(err)
	}
	events := s.drain()
	if len(events) == 0 || events[0] != draw("| phase implement 0s") {
		t.Fatalf("the spinner did not start first: %q", events)
	}
	want := []string{"09:08:07 phase implement: lead agent t1. Open it with hc attach t1", "09:08:07 phase implement: done in 0s", ""}
	if got := screenRows(events); !slices.Equal(got, want) {
		t.Fatalf("screen %q, want %q", got, want)
	}
}

func TestRunPhaseRemovesSpinnerBeforeCtrlCNotice(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1", status: "working"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hc.onCall(func(call string) {
		if call == "hc wait t1 --timeout 120 --json" {
			cancel()
		}
	})
	s := newSpinnerTest(t, true)
	err := hc.herdr().runPhase(ctx, runInfo{Kind: "ticket", Issue: "7", Worktree: t.TempDir()}, phase{Name: "implement"}, "t1", s.out)
	if err == nil {
		t.Fatal("no error after Ctrl-C")
	}
	events := s.drain()
	notice := slices.IndexFunc(events, func(e streamEvent) bool { return strings.Contains(e.text, "Ctrl-C received") })
	if notice < 1 || events[notice-1] != clearWidth(len("| phase implement 0s")) {
		t.Fatalf("the spinner line is not removed before the notice: %q", events)
	}
	for _, e := range events[notice:] {
		if strings.Contains(e.text, "\r") {
			t.Fatalf("spinner output after the notice: %q", events)
		}
	}
	rows := screenRows(events)
	if rows[len(rows)-1] != "" || slices.ContainsFunc(rows, func(row string) bool { return strings.Contains(row, "phase implement 0s") }) {
		t.Fatalf("spinner left on screen: %q", rows)
	}
}
