package main

import (
	"regexp"
	"slices"
	"testing"
)

var claudeTranscript = regexp.MustCompile(`^claude:[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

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
