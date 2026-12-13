package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWaitVerdict(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t2", parent: "other", status: "working"})
	hc.add(fakeTerm{address: "t3", parent: "t1", status: "working"})
	hc.expect(startsIdle("t1"), silent("t1"), turnEnds("t1", "done"), childStops("t3", "done"), turnEnds("t1", "idle").label("verdict", "done"))
	if err := runVerdictPhase(t, hc); err != nil {
		t.Fatal(err)
	}
}

func runVerdictPhase(t *testing.T, hc *fakeHC) error {
	t.Helper()
	t.Setenv("HC_TERMINAL_ID", "")
	worktree := t.TempDir()
	gitTest(t, worktree, "init")
	p := phase{Name: "implement", Skill: "sxf-implement", Lead: model{Name: "opus", Effort: "high"}}
	return hc.supervisor(discardOutput()).runPhase(t.Context(), runInfo{Issue: "7", Worktree: worktree}, p, "")
}

func quietPasses(count int) []step {
	steps := []step{turnEnds("t1", "idle")}
	for range count - 1 {
		steps = append(steps, startsIdle("t1"))
	}
	return steps
}

func TestWaitVerdictCountsQuietPassesPerLeadAgentTurn(t *testing.T) {
	hc := newFakeHC(t)
	var steps []step
	for range 2 {
		steps = append(steps, quietPasses(3)...)
	}
	hc.expect(append(steps, turnEnds("t1", "idle").label("verdict", "done"))...)
	if err := runVerdictPhase(t, hc); err != nil {
		t.Fatal(err)
	}
	if got := hc.pauses(); len(got) != 6 || slices.Min(got) != 20*time.Second || slices.Max(got) != 20*time.Second {
		t.Errorf("pauses = %v", got)
	}
}

func TestWaitStopsAfterFourQuietPassesInOneLeadAgentTurn(t *testing.T) {
	hc := newFakeHC(t)
	hc.expect(quietPasses(4)...)
	if err := runVerdictPhase(t, hc); err == nil || !strings.Contains(err.Error(), "stopped without setting its verdict label") {
		t.Fatal(err)
	}
	if got := hc.pauses(); len(got) != 3 {
		t.Errorf("pauses = %v", got)
	}
}

func TestResumePointUsesNewestLeadInRunWorktree(t *testing.T) {
	hc := newFakeHC(t)
	worktree := t.TempDir()
	gitTest(t, worktree, "init")
	leadLabels := func(phase string) map[string]string {
		return map[string]string{"issue": "42", "lead": "true", "phase": phase}
	}
	hc.add(fakeTerm{address: "wrong", cwd: "/elsewhere", status: "done", labels: leadLabels("review")})
	hc.add(fakeTerm{address: "new", cwd: worktree, status: "done", createdMS: 20, labels: map[string]string{"issue": "42", "lead": "true", "phase": "review", "verdict": "done"}})
	hc.add(fakeTerm{address: "old", cwd: worktree, status: "working", createdMS: 10, labels: leadLabels("implement")})
	phases := []phase{{Name: "implement"}, {Name: "review"}}
	index, address, err := hc.supervisor(discardOutput()).resumePoint(t.Context(), runInfo{Issue: "42", Worktree: worktree}, phases)
	if err != nil || index != len(phases) || address != "" {
		t.Fatal(index, address, err)
	}
	want := []string{"hc ls --all --json --label issue=42 --label lead=true", "hc get new --json", "hc get old --json", "hc get new --json", "hc ls --all --json"}
	if got := hc.calls(); !slices.Equal(got, want) {
		t.Errorf("resume calls = %q, want %q", got, want)
	}
}

func TestInterruptAgents(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1", status: "working", interruptOutcome: "still_working"})
	hc.add(fakeTerm{address: "a", parent: "t1", status: "working"})
	hc.add(fakeTerm{address: "b", parent: "t1", status: "working"})
	hc.add(fakeTerm{address: "c", parent: "t1", status: "idle"})
	arrivals := make(chan string, 2)
	release := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hc.onCall(func(call string) {
		if call == "hc wait t1 --timeout 120 --json" {
			cancel()
		}
		if call == "hc interrupt a" || call == "hc interrupt b" {
			arrivals <- call
			<-release
		}
	})
	done := make(chan error, 1)
	supervisor := hc.supervisor(discardOutput())
	run := runInfo{Kind: "ticket", Issue: "7", Worktree: t.TempDir()}
	go func() { done <- supervisor.runPhase(ctx, run, phase{Name: "implement"}, "t1") }()
	for range 2 {
		select {
		case <-arrivals:
		case <-time.After(time.Second):
			close(release)
			t.Fatal("working children were not interrupted together")
		}
	}
	close(release)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "The agents are interrupted") {
		t.Fatal(err)
	}
	got := strings.Join(hc.calls(), "|")
	if !strings.HasSuffix(got, "hc interrupt t1|hc get t1 --json|hc interrupt t1") {
		t.Fatal(got)
	}
	if pauses := hc.pauses(); !slices.Equal(pauses, []time.Duration{15 * time.Second}) {
		t.Errorf("pauses = %v", pauses)
	}
	for _, address := range []string{"a", "b"} {
		if hc.term(address).labels["interrupted"] != "ready" {
			t.Errorf("%s is not marked as interrupted", address)
		}
	}
	if hc.term("c").labels["interrupted"] != "" {
		t.Error("an idle child is marked as interrupted")
	}
}

func TestResumePointSkipsLeadThatFinishedAfterListing(t *testing.T) {
	for _, tc := range []struct {
		name      string
		liveLeads []string
		wantLead  string
		wantError string
	}{
		{
			name:      "newest remaining lead",
			liveLeads: []string{"newer", "older"},
			wantLead:  "newer",
		},
		{
			name:      "no live leads remain",
			wantError: "no live lead agent for this run. Start a fresh lead with --resume <phase>",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc := newFakeHC(t)
			run := runInfo{Issue: "42", Worktree: t.TempDir()}
			hc.addReviewLead(run, "newest", 30)
			for i, address := range tc.liveLeads {
				hc.addReviewLead(run, address, 20-int64(i)*10)
			}
			hc.onCall(func(call string) {
				if call == "hc get newest --json" {
					hc.finish("newest")
				}
			})
			_, address, err := hc.supervisor(discardOutput()).resumePoint(t.Context(), run, []phase{{Name: "review"}})
			if tc.wantError != "" {
				if err == nil || err.Error() != tc.wantError {
					t.Errorf("resume error = %v, want %q", err, tc.wantError)
				}
				return
			}
			if err != nil || address != tc.wantLead {
				t.Errorf("resume lead = %q, error = %v, want lead %q", address, err, tc.wantLead)
			}
		})
	}
}

func TestResumePoint(t *testing.T) {
	phases := []phase{{Name: "implement"}, {Name: "review"}}
	run := func(worktree string) runInfo { return runInfo{Issue: "42", Worktree: worktree} }
	lead := func(hc *fakeHC, worktree string, labels map[string]string) {
		labels["issue"], labels["lead"] = "42", "true"
		hc.add(fakeTerm{address: "t1", cwd: worktree, status: "done", labels: labels})
	}
	for _, tc := range []struct {
		name    string
		labels  map[string]string
		start   int
		address string
	}{
		{"working", map[string]string{"phase": "implement"}, 0, "t1"},
		{"done", map[string]string{"phase": "implement", "verdict": "done"}, 1, ""},
		{"last done", map[string]string{"phase": "review", "verdict": "done"}, 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worktree := t.TempDir()
			gitTest(t, worktree, "init")
			hc := newFakeHC(t)
			lead(hc, worktree, tc.labels)
			start, address, err := hc.supervisor(discardOutput()).resumePoint(t.Context(), run(worktree), phases)
			if err != nil || start != tc.start || address != tc.address {
				t.Fatal(start, address, err)
			}
		})
	}
	t.Run("no lead", func(t *testing.T) {
		hc := newFakeHC(t)
		if _, _, err := hc.supervisor(discardOutput()).resumePoint(t.Context(), run("/work"), phases); err == nil || !strings.Contains(err.Error(), "--resume <phase>") {
			t.Fatal(err)
		}
	})
	t.Run("unknown phase", func(t *testing.T) {
		hc := newFakeHC(t)
		lead(hc, "/work", map[string]string{"phase": "gone"})
		_, _, err := hc.supervisor(discardOutput()).resumePoint(t.Context(), run("/work"), phases)
		if missing, ok := errors.AsType[*noPhaseError](err); !ok || missing.name != "gone" {
			t.Fatal(err)
		}
	})
	t.Run("dirty", func(t *testing.T) {
		worktree := t.TempDir()
		gitTest(t, worktree, "init")
		put(t, worktree+"/untracked", "x", 0o644)
		hc := newFakeHC(t)
		lead(hc, worktree, map[string]string{"phase": "implement", "verdict": "done"})
		_, _, err := hc.supervisor(discardOutput()).resumePoint(t.Context(), run(worktree), phases)
		if err == nil || !strings.Contains(err.Error(), "uncommitted") || !strings.Contains(err.Error(), "hc attach t1") {
			t.Fatal(err)
		}
	})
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
	err := hc.supervisor(discardOutput()).runPhase(ctx, runInfo{Kind: "ticket", Issue: "7", Worktree: t.TempDir()}, phase{Name: "implement"}, "t1")
	want := "run #7: stopped in phase implement. The agents are interrupted and stay open in herdr.\n" +
		"Open the lead agent: hc attach t1\n" +
		"Continue the run: sxf ticket 7 --resume"
	if err == nil || err.Error() != want {
		t.Fatal(err)
	}
	if hc.term("a").labels["interrupted"] != "ready" {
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
	err := hc.supervisor(discardOutput()).runPhase(ctx, runInfo{Kind: "spec", Issue: "7", Worktree: t.TempDir()}, phase{Name: "review"}, "t1")
	for _, want := range []string{"stopped in phase review, but interrupting the agents failed", "interrupt failed", "hc attach t1", "sxf spec 7 --resume"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q in %v", want, err)
		}
	}
}

func TestRunPhaseStoppedBeforeLeadStarted(t *testing.T) {
	hc := newFakeHC(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := hc.supervisor(discardOutput()).runPhase(ctx, runInfo{Kind: "ticket", Issue: "7"}, phase{Name: "review"}, "")
	if err == nil || err.Error() != "run #7: stopped before the lead agent of phase review started" || len(leadLaunches(hc.calls())) != 0 {
		t.Fatal(err, hc.calls())
	}
}

func TestInterruptNotice(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1", status: "working"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hc.onCall(func(call string) {
		if call == "hc wait t1 --timeout 120 --json" {
			cancel()
		}
	})
	var output bytes.Buffer
	out := newOutput(&output, io.Discard, time.Now)
	run := runInfo{Kind: "ticket", Issue: "7", Worktree: t.TempDir()}
	if err := hc.supervisor(out).runPhase(ctx, run, phase{Name: "implement"}, "t1"); err == nil {
		t.Fatal("no error after Ctrl-C")
	}
	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("output lines: %q", lines)
	}
	_, first, _ := strings.Cut(lines[1], " ")
	_, second, _ := strings.Cut(lines[2], " ")
	got := first + "\n" + second
	for _, want := range []string{"phase implement: Ctrl-C received", "lead agent and its sub-agents", "15 to 60 seconds", "stay open in herdr", "Press Ctrl-C again to stop sxf at once", "not yet interrupted then keep working and nothing watches them"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if lines := strings.Split(got, "\n"); len(lines) != 2 || !strings.HasPrefix(lines[1], "phase implement: ") {
		t.Errorf("lines: %q", lines)
	}
}

func TestRunPhaseKeepsLeadInOriginSpaceWhenParentLabelWriteFails(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "parent")
	worktree := t.TempDir()
	gitTest(t, worktree, "init")
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "parent", labels: map[string]string{"herdr.space": "origin"}})
	const label = "hc label parent issue=7 phase=implement where=#7 implement"
	hc.breaks(label, errors.New("label failed"))
	hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	p := phase{Name: "implement", Skill: "sxf-implement", Lead: model{Name: "opus", Effort: "high"}}
	if err := hc.supervisor(discardOutput()).runPhase(t.Context(), runInfo{Issue: "7", Worktree: worktree}, p, ""); err != nil {
		t.Fatal(err)
	}
	got := hc.calls()
	if space := hc.term("t1").labels["herdr.space"]; space != "origin" {
		t.Errorf("lead space = %q, want origin", space)
	}
	for _, call := range got {
		if strings.HasPrefix(call, "herdr-app do terminal.keep") {
			t.Errorf("unexpected foreground placement: %s", call)
		}
	}
	want := []string{
		"hc keep t1 --off",
		label,
		"hc wait t1 --timeout 120 --json",
		"hc get t1 --json",
	}
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Errorf("phase calls = %q, want to end with %q", got, want)
	}
}

func runLeadFromParent(t *testing.T, parent fakeTerm, adoptAtGet int) *fakeHC {
	t.Helper()
	t.Setenv("HC_TERMINAL_ID", parent.address)
	worktree := t.TempDir()
	gitTest(t, worktree, "init")
	hc := newFakeHC(t)
	hc.add(parent)
	gets := 0
	hc.onCall(func(call string) {
		if call != "hc get t1 --json" {
			return
		}
		gets++
		if gets == adoptAtGet {
			hc.adoptIntoSpace("t1")
		}
	})
	hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	p := phase{Name: "implement", Skill: "sxf-implement", Lead: model{Name: "opus", Effort: "high"}}
	if err := hc.supervisor(discardOutput()).runPhase(t.Context(), runInfo{Issue: "7", Worktree: worktree}, p, ""); err != nil {
		t.Fatal(err)
	}
	return hc
}

func TestLeadKeepIsReleasedOnceHerdrAdoptsTheLead(t *testing.T) {
	hc := runLeadFromParent(t, fakeTerm{address: "parent", labels: map[string]string{"herdr.space": "origin"}}, 2)
	if pauses := hc.pauses(); !slices.Equal(pauses, []time.Duration{500 * time.Millisecond}) {
		t.Errorf("pauses before release = %v, want one of 500ms", pauses)
	}
	if hc.term("t1").keep {
		t.Error("lead keeps core recovery after herdr adopted it")
	}
	got := hc.calls()
	adopted := slices.Index(got, "hc get t1 --json")
	if adopted < 0 || len(got) < adopted+3 || !slices.Equal(got[adopted:adopted+3], []string{"hc get t1 --json", "hc get t1 --json", "hc keep t1 --off"}) {
		t.Errorf("phase calls = %q, want two gets and then the release", got)
	}
}

func TestLeadOutsideAHerdrSpaceStartsWithoutWaiting(t *testing.T) {
	hc := runLeadFromParent(t, fakeTerm{address: "parent"}, 0)
	if space, labelled := hc.term("t1").labels["herdr.space"]; labelled {
		t.Errorf("lead space = %q, want no label", space)
	}
	if pauses := hc.pauses(); len(pauses) != 0 {
		t.Errorf("pauses before release = %v, want none", pauses)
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
	if err := hc.supervisor(s.out).runPhase(t.Context(), runInfo{Issue: "7", Worktree: worktree}, p, ""); err != nil {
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
	err := hc.supervisor(s.out).runPhase(ctx, runInfo{Kind: "ticket", Issue: "7", Worktree: t.TempDir()}, phase{Name: "implement"}, "t1")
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

func TestLeadCommandPreservesExecutableArgument(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	worktree := t.TempDir()
	gitTest(t, worktree, "init")
	run := runInfo{Issue: "7", Worktree: worktree, GitDir: "/repo/.git", Worktrees: "/repo-worktrees/7", Executable: "/repo with 'quote/.sxf/bin/sxf", EnvNames: []string{"JAVA_HOME"}}
	p := phase{Name: "implement", Skill: "sxf-implement", Lead: model{"opus-5.5", "medium"}}
	hc := newFakeHC(t)
	hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	if err := hc.supervisor(discardOutput()).runPhase(t.Context(), run, p, ""); err != nil {
		t.Fatal(err)
	}
	want := []string{run.Executable, "agent-env", "JAVA_HOME", "--writable", run.GitDir, "--writable", run.Worktrees, "--", "claude", "--permission-mode", "auto", "--model", "claude-opus-5-5", "--effort", "medium", "--disallowedTools", "Agent,Task,Workflow"}
	commands := hc.runCommands()
	if len(commands) != 1 || len(commands[0]) != len(want)+3 || commands[0][len(want)] != "--session-id" || "claude:"+commands[0][len(want)+1] != hc.term("t1").labels["transcript"] || !slices.Equal(commands[0][:len(want)], want) {
		t.Fatalf("lead arguments = %q, want %q and a prompt", commands, want)
	}
}

func TestLeadAgentStartsWithItsTranscriptLabel(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lead  model
		label *regexp.Regexp
	}{
		{"claude", model{"opus-5.5", "medium"}, claudeTranscript},
		{"codex", model{"gpt-6.2-sol", "high"}, regexp.MustCompile(`^$`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc := newFakeHC(t)
			hc.expect(turnEnds("t1", "done").label("verdict", "done"))
			run := runInfo{Issue: "7", Worktree: realTempDir(t), Executable: "/repo/sxf"}
			gitTest(t, run.Worktree, "init")
			p := phase{Name: "implement", Skill: "sxf-implement", Lead: tc.lead}
			if err := hc.supervisor(discardOutput()).runPhase(t.Context(), run, p, ""); err != nil {
				t.Fatal(err)
			}
			if got := hc.term("t1").labels["transcript"]; !tc.label.MatchString(got) {
				t.Errorf("transcript label = %q, want %s", got, tc.label)
			}
		})
	}
}

func TestPhaseWaitsForSubmittedTaskAfterLeadVerdict(t *testing.T) {
	hc := newFakeHC(t)
	labels := map[string]string{labelRunID: "0123456789abcdef0123456789abcdef", labelAttempt: "fedcba9876543210fedcba9876543210"}
	hc.add(fakeTerm{address: "lead", status: "working", labels: labels})
	childLabels := map[string]string{labelRunID: labels[labelRunID], labelAttempt: labels[labelAttempt], "sxf-task": "submitted"}
	hc.add(fakeTerm{address: "child", parent: "lead", status: "idle", labels: childLabels})
	hc.expect(turnEnds("lead", "done").label(labelVerdict, "done"))
	completed := false
	hc.afterPause = func() {
		hc.behave("child", "reports")
		if err := hc.client().label(t.Context(), "child", map[string]string{"sxf-task": taskReported}); err != nil {
			t.Fatal(err)
		}
		completed = true
	}
	if stop := hc.supervisor(discardOutput()).waitVerdict(t.Context(), "lead"); stop != nil || !completed {
		t.Fatalf("supervision ended with stop=%v, child completed=%v", stop, completed)
	}
}

func TestTrackedTaskSurvivesAgentRevival(t *testing.T) {
	hc := newFakeHC(t)
	labels := map[string]string{labelRunID: "0123456789abcdef0123456789abcdef", labelAttempt: "fedcba9876543210fedcba9876543210"}
	hc.add(fakeTerm{address: "lead", status: "working", labels: labels})
	childLabels := map[string]string{labelRunID: labels[labelRunID], labelAttempt: labels[labelAttempt], "sxf-agent-id": "11111111111111111111111111111111", "sxf-task": "submitted"}
	hc.add(fakeTerm{address: "old", parent: "lead", state: "finished", reason: "stopped_by_restart", labels: childLabels})
	newLabels := maps.Clone(childLabels)
	newLabels["sxf-task"] = taskReported
	hc.add(fakeTerm{address: "new", parent: "lead", status: "idle", labels: newLabels})
	hc.expect(turnEnds("lead", "done").label(labelVerdict, "done"))
	if stop := hc.supervisor(discardOutput()).waitVerdict(t.Context(), "lead"); stop != nil {
		t.Fatalf("wait = %+v", stop)
	}
}

func TestInterruptReachesWorkingGrandchildUnderIdleParent(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", status: "idle"})
	hc.add(fakeTerm{address: "parent", parent: "lead", status: "idle"})
	hc.add(fakeTerm{address: "child", parent: "parent", status: "working"})
	if err := hc.supervisor(discardOutput()).interruptAgents(t.Context(), "lead"); err != nil {
		t.Fatal(err)
	}
	if hc.term("child").labels[labelInterrupted] != "ready" {
		t.Fatalf("working grandchild was not interrupted: %v", hc.term("child").labels)
	}
}

func TestInterruptReachesWorkingGrandchildAfterParentExit(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", status: "idle"})
	hc.add(fakeTerm{address: "parent", parent: "lead", state: "finished", reason: "exited"})
	hc.add(fakeTerm{address: "child", parent: "parent", status: "working"})
	if err := hc.supervisor(discardOutput()).interruptAgents(t.Context(), "lead"); err != nil {
		t.Fatal(err)
	}
	if hc.term("child").labels[labelInterrupted] != "ready" {
		t.Fatalf("working grandchild was not interrupted: %v", hc.term("child").labels)
	}
}

func TestExitedParentDoesNotAbandonWorkingDescendant(t *testing.T) {
	hc := newFakeHC(t)
	labels := map[string]string{labelRunID: "0123456789abcdef0123456789abcdef", labelAttempt: "fedcba9876543210fedcba9876543210"}
	hc.add(fakeTerm{address: "lead", status: "working", labels: labels})
	parentLabels := maps.Clone(labels)
	parentLabels["sxf-task"] = "submitted"
	hc.add(fakeTerm{address: "parent", parent: "lead", state: "finished", reason: "exited", labels: parentLabels})
	childLabels := maps.Clone(parentLabels)
	hc.add(fakeTerm{address: "child", parent: "parent", status: "working", labels: childLabels})
	hc.expect(turnEnds("lead", "done").label(labelVerdict, "done"))
	completed := false
	hc.afterPause = func() {
		hc.behave("child", "reports")
		if err := hc.client().label(t.Context(), "child", map[string]string{"sxf-task": taskReported}); err != nil {
			t.Fatal(err)
		}
		completed = true
	}
	if stop := hc.supervisor(discardOutput()).waitVerdict(t.Context(), "lead"); stop == nil || !completed {
		t.Fatalf("supervision ended with stop=%v, child completed=%v", stop, completed)
	}
}

func TestBlockedLeadWaitsForWorkingSubAgent(t *testing.T) {
	hc := newFakeHC(t)
	labels := map[string]string{labelRunID: "0123456789abcdef0123456789abcdef", labelAttempt: "fedcba9876543210fedcba9876543210"}
	hc.add(fakeTerm{address: "lead", status: "working", labels: labels})
	childLabels := maps.Clone(labels)
	childLabels["sxf-task"] = "submitted"
	hc.add(fakeTerm{address: "child", parent: "lead", status: "working", labels: childLabels})
	hc.expect(turnEnds("lead", "done").label(labelVerdict, "blocked: issue"))
	completed := false
	hc.afterPause = func() {
		hc.behave("child", "reports")
		if err := hc.client().label(t.Context(), "child", map[string]string{"sxf-task": taskReported}); err != nil {
			t.Fatal(err)
		}
		completed = true
	}
	if stop := hc.supervisor(discardOutput()).waitVerdict(t.Context(), "lead"); stop == nil || !completed {
		t.Fatalf("supervision ended with stop=%v, child completed=%v", stop, completed)
	}
}

func TestPhaseWaitsWhenReportedSubAgentStillWorks(t *testing.T) {
	hc := newFakeHC(t)
	labels := map[string]string{labelRunID: "0123456789abcdef0123456789abcdef", labelAttempt: "fedcba9876543210fedcba9876543210"}
	hc.add(fakeTerm{address: "lead", status: "working", labels: labels})
	childLabels := maps.Clone(labels)
	childLabels["sxf-task"] = taskReported
	hc.add(fakeTerm{address: "child", parent: "lead", status: "working", labels: childLabels})
	hc.expect(turnEnds("lead", "done").label(labelVerdict, "done"))
	completed := false
	hc.afterPause = func() {
		hc.behave("child", "reports")
		if err := hc.client().label(t.Context(), "child", map[string]string{"sxf-task": taskReported}); err != nil {
			t.Fatal(err)
		}
		completed = true
	}
	if stop := hc.supervisor(discardOutput()).waitVerdict(t.Context(), "lead"); stop != nil || !completed {
		t.Fatalf("supervision ended with stop=%v, child completed=%v", stop, completed)
	}
}
