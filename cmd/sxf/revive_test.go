package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const (
	leadTranscript = "claude:11111111-1111-4111-8111-111111111111"
	subTranscript  = "claude:22222222-2222-4222-8222-222222222222"
	idleTranscript = "claude:33333333-3333-4333-8333-333333333333"
	oddTranscript  = "claude:44444444-4444-4444-8444-444444444444"
)

func claudeArgv(transcript string, prompt ...string) []string {
	argv := []string{"/repo/sxf", "agent-env", "GOFLAGS", "--", "claude"}
	if len(prompt) > 0 {
		argv = append(argv, "--session-id", strings.TrimPrefix(transcript, "claude:"))
	}
	argv = append(argv, "--permission-mode", "auto", "--model", "claude-opus-5-5", "--effort", "high")
	return append(argv, prompt...)
}

func revivedArgv(transcript string) []string {
	return []string{
		"/repo/sxf", "agent-env", "GOFLAGS", "--", "claude", "--resume", strings.TrimPrefix(transcript, "claude:"),
		"--permission-mode", "auto", "--model", "claude-opus-5-5", "--effort", "high",
	}
}

type lostRun struct {
	hc    *fakeHC
	run   runInfo
	phase phase
}

func newLostRun(t *testing.T) lostRun {
	t.Helper()
	t.Setenv("HC_TERMINAL_ID", "tab")
	worktree := realTempDir(t)
	gitTest(t, worktree, "init")
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "tab"})
	hc.add(fakeTerm{
		address: "t1", name: "run7-review", cwd: worktree, createdMS: 10,
		argv: claudeArgv(leadTranscript, "/sxf-code-review abc123"),
		labels: map[string]string{
			"issue": "7", "phase": "review", "where": "#7 review", "lead": "true", "transcript": leadTranscript,
		},
	})
	hc.add(fakeTerm{
		address: "t2", parent: "t1", name: "run7-fixer", cwd: worktree, argv: claudeArgv(subTranscript),
		labels: map[string]string{"interrupted": "ready", "transcript": subTranscript},
	})
	hc.add(fakeTerm{
		address: "t3", parent: "t1", cwd: worktree, argv: claudeArgv(idleTranscript),
		labels: map[string]string{"transcript": idleTranscript},
	})
	return lostRun{hc: hc, run: runInfo{Kind: "ticket", Issue: "7", Worktree: worktree}, phase: phase{Name: "review"}}
}

func (l lostRun) resume(t *testing.T) error {
	t.Helper()
	supervisor := l.hc.supervisor(discardOutput())
	start, lead, err := supervisor.resumePoint(t.Context(), l.run, []phase{l.phase})
	if err != nil || start != 0 {
		return err
	}
	return supervisor.runPhase(t.Context(), l.run, l.phase, lead)
}

func TestRevivedLeadUsesResumingSpaceAndSubAgentsStayNested(t *testing.T) {
	l := newLostRun(t)
	if err := l.hc.client().label(t.Context(), "t1", map[string]string{"herdr.space": "old"}); err != nil {
		t.Fatal(err)
	}
	l.hc.stopHerdr("stopped_by_restart")
	t.Setenv("HC_TERMINAL_ID", "new-tab")
	l.hc.add(fakeTerm{address: "new-tab", labels: map[string]string{"herdr.space": "current"}})
	l.hc.expect(startsIdle("t4"), startsIdle("t5"), turnEnds("t4", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if space := l.hc.term("t4").labels["herdr.space"]; space != "current" {
		t.Errorf("revived lead space = %q, want current", space)
	}
	if sub := l.hc.term("t5"); sub.parent != "t4" || sub.labels["herdr.space"] != "" {
		t.Errorf("revived sub-agent parent = %q, space = %q", sub.parent, sub.labels["herdr.space"])
	}
}

func TestRevivalRestoresGrandchildUnderItsImmediateParent(t *testing.T) {
	l := newLostRun(t)
	l.hc.add(fakeTerm{
		address: "investigator", parent: "t2", name: "investigator", cwd: l.run.Worktree,
		argv: claudeArgv(oddTranscript), labels: map[string]string{"interrupted": "ready", "transcript": oddTranscript},
	})
	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t4"), startsIdle("t5"), startsIdle("t6"), turnEnds("t4", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if child := l.hc.term("t6"); child.parent != "t5" {
		t.Fatalf("revived investigator must be under its parent: %#v", child)
	}
	if len(l.hc.sent("t6")) != 1 {
		t.Fatalf("investigator did not receive a continue message: %q", l.hc.sent("t6"))
	}
}

func TestRevivalRestoresIdleParentOfInterruptedGrandchild(t *testing.T) {
	l := newLostRun(t)
	if err := l.hc.client().label(t.Context(), "t2", map[string]string{"interrupted": ""}); err != nil {
		t.Fatal(err)
	}
	l.hc.add(fakeTerm{
		address: "investigator", parent: "t2", name: "investigator", cwd: l.run.Worktree,
		argv: claudeArgv(oddTranscript), labels: map[string]string{"interrupted": "ready", "transcript": oddTranscript},
	})
	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t4"), startsIdle("t5"), startsIdle("t6"), turnEnds("t4", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if child := l.hc.term("t6"); child.parent != "t5" || len(l.hc.sent("t6")) != 1 {
		t.Fatalf("investigator recovery: %#v", child)
	}
}

func TestSecondRestartDuringGrandchildRecoveryPreservesParent(t *testing.T) {
	l := newLostRun(t)
	l.hc.add(fakeTerm{
		address: "investigator", parent: "t2", name: "investigator", cwd: l.run.Worktree,
		argv: claudeArgv(oddTranscript), labels: map[string]string{"interrupted": "ready", "transcript": oddTranscript},
	})
	l.hc.stopHerdr("stopped_by_restart")
	send := "hc send t6 " + resumeMessage
	l.hc.breaks(send, l.hc.exitErr(9))
	l.hc.expect(startsIdle("t4"), startsIdle("t5"), startsIdle("t6"))
	checkResumeReport(t, l.resume(t), "Sub-agent t6: Herdr rejected the continue message")
	if len(l.hc.sent("t5")) != 0 {
		t.Fatal("continued parent while descendant recovery was incomplete")
	}
	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t7"), startsIdle("t8"), startsIdle("t9"), turnEnds("t7", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if child := l.hc.term("t9"); child.parent != "t8" || len(l.hc.sent("t9")) != 1 {
		t.Fatalf("grandchild after second restart: %#v", child)
	}
}

func TestSurvivingLeadKeepsLogicalNameOfRevivedChild(t *testing.T) {
	l := newLostRun(t)
	labels := map[string]string{"sxf-name": "fixer", "sxf-agent-id": "child-id", "sxf-parent-id": "lead", labelRunID: "run-id", labelAttempt: "attempt-id"}
	if err := l.hc.client().label(t.Context(), "t2", labels); err != nil {
		t.Fatal(err)
	}
	l.hc.mu.Lock()
	l.hc.terms["t2"].state, l.hc.terms["t2"].reason = "finished", "stopped_by_restart"
	l.hc.mu.Unlock()
	l.hc.expect(startsIdle("t4"), turnEnds("t1", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	child := l.hc.term("t4")
	for key, want := range labels {
		if child.labels[key] != want {
			t.Errorf("revived child %s = %q, want %q", key, child.labels[key], want)
		}
	}
	if child.parent != "t1" {
		t.Fatalf("revived child has parent %q", child.parent)
	}
}

func TestResumeStopsForAnAgentWithMissingParent(t *testing.T) {
	l := newLostRun(t)
	l.run.RunID, l.run.Attempt, l.run.RecordedPhase = "run-id", "attempt-id", "review"
	identity := map[string]string{labelRunID: l.run.RunID, labelAttempt: l.run.Attempt, labelPhase: "review"}
	if err := l.hc.client().label(t.Context(), "t1", identity); err != nil {
		t.Fatal(err)
	}
	l.hc.add(fakeTerm{address: "peer", parent: "t1", cwd: l.run.Worktree, labels: map[string]string{
		labelRunID: l.run.RunID, labelAttempt: l.run.Attempt, labelPhase: "review", labelInterrupted: "ready", "sxf-agent-id": "peer-id", "sxf-parent-id": "lead", "sxf-name": "peer",
	}})
	l.hc.add(fakeTerm{address: "orphan", parent: "missing", cwd: l.run.Worktree, labels: map[string]string{
		labelRunID: l.run.RunID, labelAttempt: l.run.Attempt, labelPhase: "review", labelInterrupted: "ready",
		"sxf-agent-id": "investigator", "sxf-parent-id": "missing-id", "sxf-name": "investigator",
	}})
	err := l.resume(t)
	if err == nil || !strings.Contains(err.Error(), "parent") {
		t.Fatalf("missing parent should require recovery: %v", err)
	}
	if got := l.hc.sent("t1"); len(got) != 0 {
		t.Fatalf("continued lead while parent was missing: %q", got)
	}
	if got := l.hc.sent("peer"); !slices.Equal(got, []string{resumeMessage}) {
		t.Fatalf("independent peer got %q, want one continuation", got)
	}
}

func TestResumeRevivesLostAgentsAndContinuesThem(t *testing.T) {
	l := newLostRun(t)
	if err := l.hc.client().label(t.Context(), "t1", map[string]string{labelInterrupted: continuationSubmitted}); err != nil {
		t.Fatal(err)
	}
	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t4"), startsIdle("t5"), turnEnds("t4", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"t5", "t4"} {
		want := resumeMessage
		if address == "t4" {
			want = leadResumeMessage
		}
		if got := l.hc.sent(address); !slices.Equal(got, []string{want}) {
			t.Errorf("messages to revived %s = %q, want a single continuation", address, got)
		}
	}
	if got := l.hc.term("t1").labels; len(got) != 1 || got["transcript"] != leadTranscript {
		t.Errorf("labels of the old lead terminal = %v", got)
	}
}

func TestLaterResumeRebuildsTheAddressesOfRevivedSubAgents(t *testing.T) {
	l := newLostRun(t)
	l.hc.stopHerdr("server_stop")
	message := leadResumeMessage
	l.hc.breaks("hc send t4 "+message, l.hc.exitErr(9))
	l.hc.expect(startsIdle("t4"), startsIdle("t5"))
	checkResumeReport(t, l.resume(t), "Lead agent t4: Herdr rejected the continue message")

	l.hc.breaks("hc send t4 "+message, nil)
	l.hc.expect(turnEnds("t4", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if got := l.hc.sent("t4"); !slices.Equal(got, []string{message}) {
		t.Errorf("messages to the revived lead = %q", got)
	}
	if got := len(l.hc.runCommands()); got != 2 {
		t.Errorf("started %d terminals, want 2", got)
	}
}

func TestResumeAfterASecondRestartGivesEveryOldAddress(t *testing.T) {
	l := newLostRun(t)
	l.hc.stopHerdr("stopped_by_restart")
	send := "hc send t5 " + resumeMessage
	l.hc.breaks(send, l.hc.exitErr(9))
	l.hc.expect(startsIdle("t4"), startsIdle("t5"))
	checkResumeReport(t, l.resume(t), "Sub-agent t5: Herdr rejected the continue message")

	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t6"), startsIdle("t7"), turnEnds("t6", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	want := []string{leadResumeMessage}
	if got := l.hc.sent("t6"); !slices.Equal(got, want) {
		t.Errorf("messages to the revived lead = %q, want %q", got, want)
	}
}

func TestResumeLeavesUnclearLostSubAgentsToTheUser(t *testing.T) {
	for _, mark := range []string{"interrupting", "resuming", "submitted", "true"} {
		t.Run(mark, func(t *testing.T) {
			l := newLostRun(t)
			if err := l.hc.client().label(t.Context(), "t2", map[string]string{"interrupted": mark}); err != nil {
				t.Fatal(err)
			}
			l.hc.stopHerdr("stopped_by_restart")
			l.hc.expect(startsIdle("t4"))
			err := l.resume(t)
			command := "hc run --bg --outlive-parent --parent t4 --name run7-fixer --cwd " + l.run.Worktree +
				" --label interrupted=" + mark + " --label transcript=" + subTranscript + " -- " + strings.Join(revivedArgv(subTranscript), " ")
			checkResumeReport(t, err,
				"Sub-agent t2: Lost with an unclear interruption label ("+mark+"). Did not revive it",
				command,
				"hc label '<new address>' interrupted=ready",
				"Lead agent t4: Continue message skipped while sub-agent recovery is incomplete")
			if got := l.hc.sent("t4"); len(got) != 0 || len(l.hc.runCommands()) != 1 {
				t.Errorf("sent %q to the lead, started %q", got, l.hc.runCommands())
			}

			l.hc.expect(startsIdle("t4"))
			checkResumeReport(t, l.resume(t), "Sub-agent t2: Lost with an unclear interruption label")

			l.hc.add(fakeTerm{
				address: "hand", parent: "t4", cwd: l.run.Worktree, status: "idle",
				labels: map[string]string{"interrupted": "ready", "transcript": subTranscript},
			})
			l.hc.expect(turnEnds("t4", "done").label("verdict", "done"))
			if err := l.resume(t); err != nil {
				t.Fatal(err)
			}
			if got := l.hc.sent("hand"); !slices.Equal(got, []string{resumeMessage}) {
				t.Errorf("messages to the sub-agent revived by hand = %q", got)
			}
			want := []string{leadResumeMessage}
			if got := l.hc.sent("t4"); !slices.Equal(got, want) {
				t.Errorf("messages to the lead = %q, want %q", got, want)
			}
			if got := l.hc.term("t2").labels; got["interrupted"] != "" {
				t.Errorf("labels of the replaced terminal = %v", got)
			}
		})
	}
}

func TestResumeReportsAgentsItCannotRevive(t *testing.T) {
	for _, tc := range []struct {
		name, transcript, cause string
		argv                    []string
	}{
		{"no transcript label", "", "it has no transcript label", claudeArgv(subTranscript)},
		{"started without the launcher", oddTranscript, "sxf cannot resume its recorded start command", []string{"claude"}},
		{"unknown option", oddTranscript, "sxf cannot resume its recorded start command", []string{"/repo/sxf", "agent-env", "--", "claude", "--add-dir", "/x"}},
		{"label of another harness", "codex:abc", "sxf cannot resume its recorded start command", claudeArgv(subTranscript)},
	} {
		t.Run("sub-agent "+tc.name, func(t *testing.T) {
			l := newLostRun(t)
			l.hc.add(fakeTerm{
				address: "odd", parent: "t1", cwd: l.run.Worktree, argv: tc.argv,
				labels: map[string]string{"interrupted": "ready", "transcript": tc.transcript},
			})
			l.hc.stopHerdr("stopped_by_restart")
			l.hc.expect(startsIdle("t4"), startsIdle("t5"))
			checkResumeReport(t, l.resume(t), "Sub-agent odd: Lost and not revivable: "+tc.cause,
				"hc label odd interrupted=", "Lead agent t4: Continue message skipped")
			if got := l.hc.sent("t4"); len(got) != 0 || len(l.hc.sent("t5")) != 1 {
				t.Errorf("sent %q to the lead, %q to the revivable sub-agent", got, l.hc.sent("t5"))
			}
		})
		t.Run("lead agent "+tc.name, func(t *testing.T) {
			l := newLostRun(t)
			l.hc.add(fakeTerm{
				address: "odd", cwd: l.run.Worktree, argv: tc.argv, createdMS: 20,
				labels: map[string]string{"issue": "7", "phase": "review", "lead": "true", "transcript": tc.transcript},
			})
			l.hc.stopHerdr("stopped_by_restart")
			checkResumeReport(t, l.resume(t), "Lead agent odd: Could not revive it: "+tc.cause,
				"Start phase review again with a fresh lead agent: sxf ticket 7 --resume review")
			if got := l.hc.runCommands(); len(got) != 0 {
				t.Errorf("started %q", got)
			}
		})
	}
}

func TestResumeStopsWhenTheRevivedLeadAgentExits(t *testing.T) {
	l := newLostRun(t)
	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(exits("t4"))
	checkResumeReport(t, l.resume(t), "Lead agent t1: Could not revive it in terminal t4: the revived agent exited",
		"hc read t4", "sxf ticket 7 --resume review")
	if got := l.hc.term("t1").labels; got["lead"] != "true" || len(l.hc.runCommands()) != 1 {
		t.Errorf("old lead labels = %v, started %q", got, l.hc.runCommands())
	}
}

func TestResumeKeepsALostSubAgentWhoseRevivalExits(t *testing.T) {
	l := newLostRun(t)
	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t4"), exits("t5"))
	checkResumeReport(t, l.resume(t), "Sub-agent t2: Could not revive it in terminal t5", "hc read t5",
		"Lead agent t4: Continue message skipped")
	if got := l.hc.term("t2").labels["interrupted"]; got != "ready" {
		t.Errorf("interruption label of the lost sub-agent = %q", got)
	}
}

func TestResumeDoesNotReviveTheLeadAgentOfADonePhase(t *testing.T) {
	l := newLostRun(t)
	if err := l.hc.client().label(t.Context(), "t1", map[string]string{"verdict": "done"}); err != nil {
		t.Fatal(err)
	}
	l.hc.stopHerdr("stopped_by_restart")
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if got := l.hc.runCommands(); len(got) != 0 {
		t.Errorf("started %q", got)
	}
}

func TestResumeDoesNotReviveAgentsThatExited(t *testing.T) {
	l := newLostRun(t)
	l.hc.stopHerdr("exited")
	err := l.resume(t)
	const want = "no live lead agent for this run. Start a fresh lead with --resume <phase>"
	if err == nil || err.Error() != want || len(l.hc.runCommands()) != 0 {
		t.Errorf("resume error = %v, started %q", err, l.hc.runCommands())
	}
}

func TestResumeHoldsBackRevivalWhenALiveChildCannotBeChecked(t *testing.T) {
	l := newLostRun(t)
	l.hc.stopHerdr("server_stop")
	l.hc.add(fakeTerm{
		address: "hand", parent: "t1", cwd: l.run.Worktree, status: "idle",
		labels: map[string]string{"interrupted": "ready", "transcript": subTranscript},
	})
	l.hc.breaks("hc get hand --json", errors.New("read failed"))
	l.hc.expect(startsIdle("t4"))
	checkResumeReport(t, l.resume(t), "could not check interruption state: read failed",
		"Lead agent t4: Continue message skipped")
	if got := len(l.hc.runCommands()); got != 1 || l.hc.term("t2").labels["interrupted"] != "ready" {
		t.Fatalf("started %d agents while a possible replacement was unreadable", got)
	}
}

const (
	codexLeadTranscript = "codex:01a2560f-0d80-7201-aac4-56188530b6b6"
	codexSubTranscript  = "codex:01a2560f-3c43-7a13-84ce-ffd5ac960932"
)

func codexArgv(words ...string) []string {
	return append([]string{"/repo/sxf", "agent-env", "GOFLAGS", "--", "codex"}, words...)
}

func codexFlags() []string {
	return []string{
		"--no-daemon", "--approve-for-me", "-m", "gpt-6.2-sol", "-c", "model_reasoning_effort=high",
		"-c", "check_for_update_on_startup=false", "-c", "sandbox_workspace_write.network_access=true",
		"-c", `sandbox_workspace_write.writable_roots=["/repo/.git"]`,
	}
}

func revivedCodexArgv(transcript string) []string {
	return codexArgv(append([]string{"resume", strings.TrimPrefix(transcript, "codex:")}, codexFlags()...)...)
}

func TestResumeRevivesALostCodexLeadAgentAndItsSubAgent(t *testing.T) {
	l := newLostRun(t)
	l.hc.add(fakeTerm{
		address: "lead", name: "run7-review", cwd: l.run.Worktree, createdMS: 20,
		argv:   codexArgv(append(codexFlags(), "$sxf-code-review abc123")...),
		labels: map[string]string{"issue": "7", "phase": "review", "lead": "true", "transcript": codexLeadTranscript},
	})
	l.hc.add(fakeTerm{
		address: "sub", parent: "lead", name: "run7-reviewer", cwd: l.run.Worktree, argv: codexArgv(codexFlags()...),
		labels: map[string]string{"interrupted": "ready", "transcript": codexSubTranscript},
	})
	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t4"), startsIdle("t5"), turnEnds("t4", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	want := [][]string{revivedCodexArgv(codexLeadTranscript), revivedCodexArgv(codexSubTranscript)}
	if got := l.hc.runCommands(); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("started %q, want %q", got, want)
	}
	if got := l.hc.sent("t4"); !slices.Equal(got, []string{leadResumeMessage}) {
		t.Errorf("messages to the revived lead = %q", got)
	}
	if got := l.hc.sent("t5"); !slices.Equal(got, []string{resumeMessage}) {
		t.Errorf("messages to the revived sub-agent = %q", got)
	}
}

func TestResumeRevivesALostPiLeadAgentAndItsSubAgent(t *testing.T) {
	l := newLostRun(t)
	const leadID = "55555555-5555-4555-8555-555555555555"
	const subID = "66666666-6666-4666-8666-666666666666"
	launcher := []string{"/repo/sxf", "agent-env", "GOFLAGS", "--", "pi"}
	leadFlags := []string{"--provider", "ollama", "--model", "qwen3:32b", "--thinking", "max", "--approve"}
	subFlags := []string{"--provider=github-copilot", "--model", "gemini-4-neon", "--thinking", "medium", "--approve"}
	l.hc.add(fakeTerm{
		address: "lead", name: "run7-review", cwd: l.run.Worktree, createdMS: 20,
		argv:   slices.Concat(launcher, leadFlags, []string{"--session-id", leadID, "/skill:sxf-code-review Review the changes"}),
		labels: map[string]string{"issue": "7", "phase": "review", "lead": "true", "transcript": "pi:" + leadID},
	})
	l.hc.add(fakeTerm{
		address: "sub", parent: "lead", name: "run7-reviewer", cwd: l.run.Worktree,
		argv:   slices.Concat(launcher, []string{"--session-id=" + subID, "-n", "run7-reviewer"}, subFlags),
		labels: map[string]string{"interrupted": "ready", "transcript": "pi:" + subID},
	})
	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t4"), startsIdle("t5"), turnEnds("t4", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		slices.Concat(launcher, []string{"--session-id", leadID}, leadFlags),
		slices.Concat(launcher, []string{"--session-id", subID}, subFlags),
	}
	if got := l.hc.runCommands(); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("started %q, want %q", got, want)
	}
	for _, address := range []string{"t4", "t5"} {
		want := resumeMessage
		if address == "t4" {
			want = leadResumeMessage
		}
		if got := l.hc.sent(address); !slices.Equal(got, []string{want}) {
			t.Errorf("messages to revived agent %s = %q", address, got)
		}
	}
}

func TestResumeRevivesCodexGrandchildUnderItsParent(t *testing.T) {
	l := newLostRun(t)
	const thirdTranscript = "codex:01a2560f-3c43-7a13-84ce-ffd5ac960933"
	l.hc.add(fakeTerm{
		address: "lead", name: "run7-review", cwd: l.run.Worktree, createdMS: 20,
		argv:   codexArgv(append(codexFlags(), "$sxf-code-review abc123")...),
		labels: map[string]string{"issue": "7", "phase": "review", "lead": "true", "transcript": codexLeadTranscript},
	})
	l.hc.add(fakeTerm{
		address: "sub", parent: "lead", name: "implementer", cwd: l.run.Worktree, argv: codexArgv(codexFlags()...),
		labels: map[string]string{"interrupted": "ready", "transcript": codexSubTranscript},
	})
	l.hc.add(fakeTerm{
		address: "grandchild", parent: "sub", name: "investigator", cwd: l.run.Worktree, argv: codexArgv(codexFlags()...),
		labels: map[string]string{"interrupted": "ready", "transcript": thirdTranscript},
	})
	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t4"), startsIdle("t5"), startsIdle("t6"), turnEnds("t4", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if child := l.hc.term("t6"); child.parent != "t5" || len(l.hc.sent("t6")) != 1 {
		t.Fatalf("grandchild recovery: %#v", child)
	}
	want := [][]string{revivedCodexArgv(codexLeadTranscript), revivedCodexArgv(codexSubTranscript), revivedCodexArgv(thirdTranscript)}
	if got := l.hc.runCommands(); !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("revived commands = %q, want %q", got, want)
	}
}

func TestResumeRetainsTheLostLeadUntilTheReplacementIsReady(t *testing.T) {
	l := newLostRun(t)
	l.hc.stopHerdr("server_stop")
	l.hc.expect(silent("t4"))
	checkResumeReport(t, l.resume(t), "the revived lead agent is not ready", "sxf ticket 7 --resume review")
	if l.hc.term("t1").labels["lead"] != "true" {
		t.Fatal("cleared the lost lead before the replacement was ready")
	}
	l.hc.expect(startsIdle("t4"), startsIdle("t5"), turnEnds("t4", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if got := len(l.hc.runCommands()); got != 2 || l.hc.term("t1").labels["lead"] != "" {
		t.Fatalf("started %d agents, old lead labels = %v", got, l.hc.term("t1").labels)
	}
}

func TestWorkingLeadContinuesWithoutAddressUpdates(t *testing.T) {
	l := newLostRun(t)
	l.hc.stopHerdr("server_stop")
	l.hc.onCall(func(call string) {
		if call == "hc label t5 interrupted=" {
			l.hc.behave("t4", "working")
		}
	})
	l.hc.expect(startsIdle("t4"), startsIdle("t5"), turnEnds("t4", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if got := l.hc.sent("t4"); len(got) != 0 {
		t.Fatalf("lead messages = %q", got)
	}
}

func TestRevivalPreservesAChildsLifetime(t *testing.T) {
	l := newLostRun(t)
	old, err := l.hc.client().get(t.Context(), "t2")
	if err != nil {
		t.Fatal(err)
	}
	old.DieWithParent = true
	revival, err := l.hc.supervisor(discardOutput()).revival(t.Context(), old)
	if err != nil {
		t.Fatal(err)
	}
	revival.parent = "t4"
	if args := revival.args(); slices.Contains(args, "--outlive-parent") || !slices.Contains(args, "--parent") {
		t.Fatalf("expected the revived child to end with its parent: %q", args)
	}
}

func TestResumeRevivesOnceWhenAReplacementWasLostBeforeItWasReady(t *testing.T) {
	l := newLostRun(t)
	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t4"), silent("t5"))
	checkResumeReport(t, l.resume(t), "Sub-agent t5: Skipped the send")

	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t6"), startsIdle("t7"), turnEnds("t6", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if got := l.hc.runCommands(); len(got) != 4 {
		t.Errorf("started %d terminals, want 4: %q", len(got), got)
	}
	want := []string{leadResumeMessage}
	if got := l.hc.sent("t6"); !slices.Equal(got, want) {
		t.Errorf("messages to the revived lead = %q, want %q", got, want)
	}
	for _, old := range []string{"t2", "t5"} {
		if got := l.hc.term(old).labels["interrupted"]; got != "" {
			t.Errorf("interruption label of %s = %q", old, got)
		}
	}
}

func TestAgentsGroupsTerminalsByTranscript(t *testing.T) {
	term := func(address, state, transcript, mark string, created int64) terminal {
		reason := ""
		if state == "finished" {
			reason = "stopped_by_restart"
		}
		return terminal{
			Address: address, State: state, Reason: reason, CreatedMS: created,
			Labels: map[string]string{"transcript": transcript, "interrupted": mark},
		}
	}
	got := agents([]terminal{
		term("b", "finished", "x", "ready", 20),
		term("a", "finished", "x", "ready", 10),
		term("c", "finished", "x", "", 5),
		term("old", "finished", "y", "ready", 30),
		term("live", "live", "y", "", 1),
		term("twin", "live", "y", "", 2),
		term("bare1", "finished", "", "ready", 1),
		term("bare2", "finished", "", "ready", 2),
	})
	var summary []string
	for _, a := range got {
		line := a.now.Address + " before"
		for _, old := range a.before {
			line += " " + old.Address
		}
		line += " unreleased " + strings.Join(a.unreleased(), " ")
		summary = append(summary, line)
	}
	want := []string{
		"b before c a unreleased a",
		"live before old unreleased old",
		"twin before unreleased ",
		"bare1 before unreleased ",
		"bare2 before unreleased ",
	}
	if !slices.Equal(summary, want) {
		t.Errorf("agents:\n%s\nwant:\n%s", strings.Join(summary, "\n"), strings.Join(want, "\n"))
	}
}

func TestResumeContinuesBothLiveTerminalsOfOneTranscript(t *testing.T) {
	l := newLostRun(t)
	l.hc.add(fakeTerm{
		address: "twin", parent: "t1", cwd: l.run.Worktree, status: "idle",
		labels: map[string]string{"interrupted": "ready", "transcript": subTranscript},
	})
	l.hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if len(l.hc.sent("t2")) != 1 || len(l.hc.sent("twin")) != 1 {
		t.Errorf("sent %q to t2, %q to twin", l.hc.sent("t2"), l.hc.sent("twin"))
	}
}

func TestResumeRejectsMismatchedParentBeforeContinuingChild(t *testing.T) {
	l := newLostRun(t)
	l.run.RunID, l.run.Attempt, l.run.RecordedPhase = "run-id", "attempt-id", "review"
	for address, id := range map[string]string{"t1": "lead", "t2": "fixer"} {
		labels := map[string]string{labelRunID: l.run.RunID, labelAttempt: l.run.Attempt, labelPhase: "review", "sxf-agent-id": id}
		if address == "t2" {
			labels["sxf-parent-id"] = "unrelated"
		}
		if err := l.hc.client().label(t.Context(), address, labels); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.resume(t); err == nil || !strings.Contains(err.Error(), "parent") {
		t.Fatalf("expected parent recovery error, got %v", err)
	}
	if got := l.hc.sent("t2"); len(got) != 0 {
		t.Fatalf("continued a child with an unrelated parent: %q", got)
	}
}

func TestResumingRecordedVerdictLeavesOutstandingWorkAlone(t *testing.T) {
	l := newLostRun(t)
	l.run.RunID, l.run.Attempt, l.run.RecordedPhase = "run-id", "attempt-id", "review"
	for address, id := range map[string]string{"t1": "lead", "t2": "fixer"} {
		labels := map[string]string{labelRunID: l.run.RunID, labelAttempt: l.run.Attempt, labelPhase: "review", "sxf-agent-id": id}
		if address == "t2" {
			labels["sxf-parent-id"], labels[labelInterrupted], labels["sxf-task"] = "lead", "", "submitted"
		} else {
			labels[labelVerdict] = "done"
		}
		if err := l.hc.client().label(t.Context(), address, labels); err != nil {
			t.Fatal(err)
		}
	}
	l.hc.add(fakeTerm{address: "child", parent: "t2", status: "working", labels: map[string]string{labelRunID: l.run.RunID, labelAttempt: l.run.Attempt, labelPhase: "review", "sxf-parent-id": "fixer", "sxf-agent-id": "child", "sxf-task": "submitted"}})
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	if len(l.hc.sent("t1"))+len(l.hc.sent("t2"))+len(l.hc.sent("child")) != 0 || l.hc.term("child").status != "working" {
		t.Fatalf("acted on outstanding work: %v", l.hc.calls())
	}
}

func TestAgentReportsAndDepthLimitAfterTreeRevival(t *testing.T) {
	l := newLostRun(t)
	_, checkout := delegationFixture(t)
	record, err := loadRunRecord(checkout, invocation{Kind: "ticket", Issue: "7"})
	if err != nil {
		t.Fatal(err)
	}
	l.run.RunID, l.run.Attempt, l.run.RecordedPhase = record.RunID, record.Attempt, "review"
	l.hc.add(fakeTerm{address: "investigator", parent: "t2", cwd: l.run.Worktree, argv: claudeArgv(oddTranscript), labels: map[string]string{labelInterrupted: "ready", labelTranscript: oddTranscript}})
	parentID := ""
	for _, address := range []string{"t1", "t2", "investigator"} {
		id := "lead"
		if parentID != "" {
			id, err = newIdentity()
			if err != nil {
				t.Fatal(err)
			}
		}
		labels := map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, labelIssue: "7", labelPhase: "review", "sxf-agent-id": id, "sxf-name": address, "sxf-parent-id": parentID, "sxf-checkout": checkout, "sxf-kind": "ticket"}
		if err := l.hc.client().label(t.Context(), address, labels); err != nil {
			t.Fatal(err)
		}
		parentID = id
	}
	l.hc.stopHerdr("stopped_by_restart")
	l.hc.expect(startsIdle("t4"), startsIdle("t5"), startsIdle("t6"), turnEnds("t4", "done").label("verdict", "done"))
	if err := l.resume(t); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t6")
	if _, err := runAgentCommand([]string{"agent", "start", "--model", "gpt-test", "--effort", "high", "third"}, l.hc.client(), discardOutput()); err == nil || !strings.Contains(err.Error(), "delegation is disabled for this agent") {
		t.Fatalf("depth 3: %v", err)
	}
	if _, err := runAgentCommand([]string{"agent", "blocked", "investigation needs input"}, l.hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	if got := l.hc.sent("t5"); len(got) != 1 {
		t.Fatalf("late report reached the revived parent: %q", got)
	}
	if len(l.hc.sent("t4")) != 1 || l.hc.term("t4").labels[labelVerdict] != "done" {
		t.Fatal("grandchild reached lead or changed verdict")
	}
	reporter, err := l.hc.client().get(t.Context(), "t6")
	if err != nil || reporter.Labels["sxf-outcome"] != "blocked" || reporter.Labels["sxf-report"] != "investigation needs input" {
		t.Fatalf("late blocker was not recorded: %v, %v", reporter.Labels, err)
	}
}

func TestRestartRestoresReportingChainBeforeVerdict(t *testing.T) {
	for _, mark := range []string{"", "ready"} {
		t.Run("interrupted="+mark, func(t *testing.T) {
			l := newLostRun(t)
			l.run.RunID, l.run.Attempt, l.run.RecordedPhase = "run", "attempt", "review"
			for address, id := range map[string]string{"t1": "lead", "t2": "child"} {
				labels := map[string]string{labelRunID: "run", labelAttempt: "attempt", labelPhase: "review", "sxf-agent-id": id}
				if address != "t1" {
					labels["sxf-parent-id"], labels[labelInterrupted], labels["sxf-task"] = "lead", mark, "submitted"
				}
				if err := l.hc.client().label(t.Context(), address, labels); err != nil {
					t.Fatal(err)
				}
			}
			l.hc.stopHerdr("stopped_by_restart")
			l.hc.expect(startsIdle("t4"), startsIdle("t5"), turnEnds("t4", "done").label(labelVerdict, "done"))
			if err := l.resume(t); err != nil {
				t.Fatal(err)
			}
			if l.hc.term("t5").parent != "t4" || len(l.hc.sent("t5")) != 1 || len(l.hc.sent("t4")) != 1 || l.hc.term("t4").labels[labelVerdict] != "done" {
				t.Fatalf("recovery did not preserve the verdict and parent: %v", l.hc.calls())
			}
		})
	}
}
