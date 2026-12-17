package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestPhaseOrderAndModels(t *testing.T) {
	phases, err := parseConfig("Notes: here\n## first-1\nlead: opus:high\nskill: build\n    example: ignored\n\n## next\nskill: review\nlead: gpt-x:low\nreader: o3:medium\n")
	want := []phase{
		{Name: "first-1", Skill: "build", Lead: model{Name: "opus", Effort: "high", Harness: "claude"}},
		{
			Name: "next", Skill: "review",
			Lead:  model{Name: "gpt-x", Effort: "low", Harness: "codex"},
			Roles: []role{{Name: "reader", Model: model{Name: "o3", Effort: "medium", Harness: "codex"}}},
		},
	}
	if err != nil || !reflect.DeepEqual(phases, want) {
		t.Fatalf("got %+v, %v", phases, err)
	}
}

func TestConfigReportsAllErrors(t *testing.T) {
	input := "## Bad\nkey:value\nBAD: x\nskill: \nskill: again\nlead: bad\na: too:many:parts\n## Bad\n## abcdefghijklmnopq\n"
	_, err := parseConfig(input)
	if err == nil {
		t.Fatal("accepted invalid config")
	}
	for _, message := range []string{"line 1: invalid phase", "line 2: expected", "line 3: invalid key", "line 4: empty", "line 5: duplicate key", "line 6: expected model:effort", "line 7: expected model:effort", "line 8: duplicate phase", "line 8: missing skill", "line 8: missing lead", "line 9: invalid phase"} {
		if !strings.Contains(err.Error(), message) {
			t.Errorf("missing %q in %v", message, err)
		}
	}
	for _, skill := range []string{"../x", "a/b", "..", ".", "a\\b", "a b"} {
		_, err := parseConfig("## a\nskill: " + skill + "\nlead: m:e\n")
		if err == nil || !strings.Contains(err.Error(), "line 2: invalid skill "+skill) || strings.Contains(err.Error(), "missing") {
			t.Errorf("skill %q: %v", skill, err)
		}
	}
	for _, skill := range []string{"sxf-code-review", "build", "My_Skill.v2"} {
		if _, err := parseConfig("## a\nskill: " + skill + "\nlead: m:e\n"); err != nil {
			t.Errorf("skill %q: %v", skill, err)
		}
	}
	if _, err := parseConfig("# Notes\n"); err == nil || !strings.Contains(err.Error(), "line 1: no phase") {
		t.Fatal(err)
	}
}

func TestPiModelsInPhaseConfig(t *testing.T) {
	_, err := parseConfig("## build\nskill: implement\nlead: pi:ollama:qwen3:32b:max\nreviewer: pi:github-copilot:claude-opus-5.5:medium\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{
		"pi:high", "pi:ollama:high", "pi::qwen3:high", "pi:ollama::high", "pi:ollama:qwen3::32b:high",
		"pi:ollama:qwen3:", "pi:my provider:qwen3:high", "pi:ollama:qwen 3:high", "pi:ollama:qwen3:very high",
		"pi:ollama:qwen\u00a03:high",
	} {
		_, err := parseConfig("## build\nskill: implement\nlead: opus:high\nreviewer: " + value + "\n")
		if err == nil || !strings.Contains(err.Error(), "line 4: expected pi:<provider>:<model>:<effort>") {
			t.Errorf("config with %q returned %v", value, err)
		}
	}
}
