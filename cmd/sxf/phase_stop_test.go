package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPhaseStopGuidance(t *testing.T) {
	const (
		attach       = "Open the lead agent: hc attach t1"
		read         = "Read the screen of the lead agent: hc read t1"
		resume       = "Continue the run: sxf spec 42 --resume"
		restart      = "Start phase review again with a fresh lead agent: sxf spec 42 --resume review"
		liveNotice   = "sxf did not interrupt the lead agent or its sub-agents."
		unsureNotice = "sxf did not interrupt any agent."
	)
	done := []step{turnEnds("t1", "done").label("verdict", "done")}
	for _, tc := range []struct {
		name     string
		steps    []step
		setup    func(*testing.T, *fakeHC, string) string
		messages []string
		notice   string
		commands []string
	}{
		{
			name: "no status", steps: []step{silent("t1")},
			messages: []string{"reported no status for 2 minutes", "can still be working with nothing watching them", "If a dialog is waiting for an answer, answer it", "wait until its final message says the phase verdict is done", "can send a message to the working lead agent and stop again after 2 minutes"},
			notice:   liveNotice, commands: []string{attach, resume},
		},
		{
			name: "waiting for a human", steps: []step{turnEnds("t1", "blocked")},
			messages: []string{"waiting for a human", "Sub-agents can still be working", "Answer in the lead agent"},
			notice:   liveNotice, commands: []string{attach, resume},
		},
		{
			name: "lead error", steps: []step{turnEnds("t1", "error")},
			messages: []string{"lead agent reports an error", "Sub-agents can still be working", "Open the lead agent, then continue the run"},
			notice:   liveNotice, commands: []string{attach, resume},
		},
		{
			name: "verdict not done", steps: []step{turnEnds("t1", "done").label("verdict", "blocked: tests")},
			messages: []string{"phase verdict: blocked: tests", "Remove the cause"},
			notice:   liveNotice, commands: []string{attach, resume},
		},
		{
			name: "no verdict", steps: quietPasses(4),
			messages: []string{"stopped without setting its verdict label", "Sub-agents or programs that send no status can still be running", "Open the lead agent, then continue the run"},
			notice:   liveNotice, commands: []string{attach, resume},
		},
		{
			name: "dirty worktree", steps: done,
			setup: func(t *testing.T, _ *fakeHC, worktree string) string {
				gitTest(t, worktree, "init")
				put(t, filepath.Join(worktree, "untracked"), "x", 0o644)
				return ""
			},
			messages: []string{"uncommitted changes in <worktree>", "Commit or remove the changes"},
			notice:   liveNotice, commands: []string{attach, resume},
		},
		{
			name: "unreadable worktree", steps: done,
			messages: []string{"could not read the state of the run worktree: git status:", "not a git repository", "Repair the run worktree"},
			notice:   liveNotice, commands: []string{attach, resume},
		},
		{
			name: "continue failed",
			setup: func(_ *testing.T, hc *fakeHC, _ string) string {
				hc.add(fakeTerm{address: "t1", status: "done"})
				hc.breaks("hc label t1 verdict=", errors.New("label failed"))
				return "t1"
			},
			messages: []string{"Sub-agent continuation skipped. Could not clear the lead agent's phase verdict: label failed", "Phase supervision paused. Agents can still be working."},
			commands: []string{attach, resume},
		},
		{
			name: "continue failed after lead exited",
			setup: func(_ *testing.T, hc *fakeHC, _ string) string {
				hc.add(fakeTerm{address: "t1", state: "finished", status: "done"})
				hc.breaks("hc label t1 verdict=", errors.New("label failed"))
				return "t1"
			},
			messages: []string{"The lead agent exited or is unavailable", "Start phase review again with a fresh lead agent"},
			commands: []string{read, restart},
		},
		{
			name: "continue failed and lead state unknown",
			setup: func(_ *testing.T, hc *fakeHC, _ string) string {
				hc.add(fakeTerm{address: "t1", status: "done"})
				hc.breaks("hc label t1 verdict=", errors.New("label failed"))
				hc.onCall(func(call string) {
					if call == "hc label t1 verdict=" {
						hc.breaks("hc get t1 --json", errors.New("get failed"))
					}
				})
				return "t1"
			},
			messages: []string{"Could not clear the lead agent's phase verdict: label failed", "Could not check its state. Skipped the continue message: get failed", "Look in herdr"},
			commands: []string{resume},
		},
		{
			name: "continue failed while lead is waiting",
			setup: func(_ *testing.T, hc *fakeHC, _ string) string {
				hc.add(fakeTerm{address: "t1", status: "blocked"})
				return "t1"
			},
			messages: []string{"Lead agent t1: Waiting for a human", "Answer in the lead agent"},
			commands: []string{attach, resume},
		},
		{
			name: "lead exited", steps: []step{exits("t1")},
			messages: []string{"lead agent exited", "Its sub-agents may still be present"},
			commands: []string{read, restart},
		},
		{
			name: "preparation failed",
			setup: func(_ *testing.T, hc *fakeHC, _ string) string {
				hc.breaks("hc ls --json", errors.New("list failed"))
				return ""
			},
			messages: []string{"no lead agent started: list failed", "Remove the cause"},
			commands: []string{restart},
		},
		{
			name: "launch failed",
			setup: func(_ *testing.T, hc *fakeHC, _ string) string {
				hc.breaks("hc run", context.DeadlineExceeded)
				return ""
			},
			messages: []string{"cannot tell whether a lead agent started: context deadline exceeded", "Look in herdr for a lead agent for this phase", "if one is live"},
			notice:   unsureNotice, commands: []string{resume, restart},
		},
		{
			name:  "watch failed after a wait event",
			steps: []step{silent("t1")},
			setup: func(_ *testing.T, hc *fakeHC, _ string) string {
				hc.breaks("hc get t1 --json", errors.New("get failed"))
				return ""
			},
			messages: []string{"cannot tell the state of the lead agent: get failed", "Look in herdr", "if the lead agent is live"},
			notice:   unsureNotice, commands: []string{resume, restart},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HC_TERMINAL_ID", "")
			hc := newFakeHC(t)
			run := runInfo{Kind: "spec", Issue: "42", Worktree: t.TempDir()}
			p := phase{Name: "review", Skill: "sxf-code-review", Lead: model{Name: "opus", Effort: "high"}}
			var address string
			if tc.setup != nil {
				address = tc.setup(t, hc, run.Worktree)
			}
			hc.expect(tc.steps...)
			err := hc.supervisor(discardOutput()).runPhase(t.Context(), run, p, address)
			if err == nil {
				t.Fatal("phase did not stop")
			}
			report := err.Error()
			for _, message := range tc.messages {
				want := strings.ReplaceAll(message, "<worktree>", run.Worktree)
				if !strings.Contains(report, want) {
					t.Errorf("missing %q in %q", want, report)
				}
			}
			if !strings.HasPrefix(report, "phase review: ") || strings.Contains(report, "Open it with hc attach") {
				t.Errorf("phase error format in %q", report)
			}
			for _, notice := range []string{liveNotice, unsureNotice} {
				if strings.Contains(report, notice) != (notice == tc.notice) {
					t.Errorf("unexpected interruption notice in %q", report)
				}
			}
			var commands []string
			for line := range strings.SplitSeq(report, "\n") {
				if strings.Contains(line, ": hc ") || strings.Contains(line, ": sxf ticket ") || strings.Contains(line, ": sxf spec ") {
					commands = append(commands, line)
				}
			}
			if !slices.Equal(commands, tc.commands) || !strings.HasSuffix(report, "\n"+strings.Join(tc.commands, "\n")) {
				t.Errorf("want final commands %q, got %q", tc.commands, report)
			}
			for _, call := range hc.calls() {
				if strings.HasPrefix(call, "hc interrupt ") {
					t.Errorf("phase stop interrupted an agent: %s", call)
				}
			}
		})
	}
}
