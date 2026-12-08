package main

import (
	"regexp"
	"testing"
)

var claudeTranscript = regexp.MustCompile(`^claude:[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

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
