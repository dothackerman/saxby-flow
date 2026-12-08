package main

import (
	"slices"
	"strings"
	"testing"
)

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
	if got := l.hc.sent("t4"); !slices.Equal(got, []string{"Continue your interrupted task. Sub-agents moved to new terminals: sub is now t5."}) {
		t.Errorf("messages to the revived lead = %q", got)
	}
	if got := l.hc.sent("t5"); len(got) != 1 || !strings.Contains(got[0], "lead agent is now terminal t4") {
		t.Errorf("messages to the revived sub-agent = %q", got)
	}
}

func TestCodexResumeCommand(t *testing.T) {
	const id = "01a2560f-0d80-7201-aac4-56188530b6b6"
	for _, tc := range []struct {
		name           string
		recorded, want []string
	}{
		{"already resumed", revivedCodexArgv(codexLeadTranscript), revivedCodexArgv(codexLeadTranscript)},
		{
			"long and joined options",
			codexArgv("--model=gpt-test", "--config", "a=b", "--config=c=d", "prompt"),
			codexArgv("resume", id, "--model=gpt-test", "--config", "a=b", "--config=c=d"),
		},
		{name: "unknown option", recorded: codexArgv("--search")},
		{name: "unknown subcommand", recorded: codexArgv("exec", "task")},
		{name: "value missing", recorded: codexArgv("-m")},
		{name: "resume without an ID", recorded: codexArgv("resume")},
		{name: "claude program", recorded: claudeArgv(leadTranscript)},
	} {
		got, err := resumeCommand(tc.recorded, codexLeadTranscript)
		if !slices.Equal(got, tc.want) || (err == nil) != (tc.want != nil) {
			t.Errorf("%s: resumeCommand = %q, %v, want %q", tc.name, got, err, tc.want)
		}
	}
}
