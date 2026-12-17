package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

const (
	claudeTranscriptPrefix = "claude:"
	codexTranscriptPrefix  = "codex:"
	piTranscriptPrefix     = "pi:"
	codexRootsKey          = "sandbox_workspace_write.writable_roots="
)

func (m model) command() []string {
	switch m.Harness {
	case "pi":
		return []string{"pi", "--provider", m.Provider, "--model", m.Name, "--thinking", m.Effort, "--approve"}
	case "codex":
		return []string{"codex", "--no-daemon", "--approve-for-me", "-m", m.Name, "-c", "model_reasoning_effort=" + m.Effort, "-c", "check_for_update_on_startup=false", "-c", "sandbox_workspace_write.network_access=true", "-c", "features.multi_agent=false", "-c", "features.multi_agent_v2=false", "-c", "agents.enabled=false"}
	}
	return []string{"claude", "--permission-mode", "auto", "--model", "claude-" + strings.ReplaceAll(m.Name, ".", "-"), "--effort", m.Effort, "--disallowedTools", "Agent,Task,Workflow"}
}

type codexRoots []string

func (roots codexRoots) option() string {
	value, _ := json.Marshal(roots)
	return codexRootsKey + string(value)
}

func (roots codexRoots) resolvesTo(dir string) bool {
	return slices.ContainsFunc(roots, func(root string) bool {
		path, err := filepath.EvalSymlinks(root)
		return err == nil && path == dir
	})
}

func (m model) skillPrompt(skill, request string) string {
	switch m.Harness {
	case "pi":
		return "/skill:" + skill + " \n\n" + request
	case "codex":
		return "$" + skill + "\n\n" + request
	}
	return "/" + skill + "\n\n" + request
}

func (m model) withTranscript(command []string, labels map[string]string) []string {
	if m.Harness == "codex" {
		return command
	}
	id := newUUID()
	labels[labelTranscript] = m.Harness + ":" + id
	return append(command, "--session-id", id)
}

func isCodex(command []string) bool {
	return filepath.Base(command[0]) == "codex"
}

func hasOption(command []string, options ...string) bool {
	for _, arg := range command[1:] {
		if arg == "--" {
			break
		}
		name, _, _ := strings.Cut(arg, "=")
		if slices.Contains(options, name) {
			return true
		}
	}
	return false
}

type option struct {
	words int
	keep  bool
}

type harness struct {
	program, transcriptPrefix string
	options                   map[string]option
	resume                    func(command []string, id string) (head, rest []string, ok bool)
}

var harnesses = []harness{
	{
		program:          "claude",
		transcriptPrefix: claudeTranscriptPrefix,
		options: map[string]option{
			"--permission-mode": {words: 2, keep: true},
			"--model":           {words: 2, keep: true},
			"--effort":          {words: 2, keep: true},
			"--disallowedTools": {words: 2, keep: true},
			"--session-id":      {words: 2},
			"--name":            {words: 2},
			"-n":                {words: 2},
			"--resume":          {words: 2},
			"-r":                {words: 2},
		},
		resume: func(command []string, id string) ([]string, []string, bool) {
			return []string{command[0], "--resume", id}, command[1:], true
		},
	},
	{
		program:          "codex",
		transcriptPrefix: codexTranscriptPrefix,
		options: map[string]option{
			"--no-daemon":      {words: 1, keep: true},
			"--approve-for-me": {words: 1, keep: true},
			"-m":               {words: 2, keep: true},
			"--model":          {words: 2, keep: true},
			"-c":               {words: 2, keep: true},
			"--config":         {words: 2, keep: true},
		},
		resume: func(command []string, id string) ([]string, []string, bool) {
			rest := command[1:]
			if isResumedCodex(command) {
				if len(command) < 3 {
					return nil, nil, false
				}
				rest = command[3:]
			}
			return []string{command[0], "resume", id}, rest, true
		},
	},
	{
		program:          "pi",
		transcriptPrefix: piTranscriptPrefix,
		options: map[string]option{
			"--provider":   {words: 2, keep: true},
			"--model":      {words: 2, keep: true},
			"--thinking":   {words: 2, keep: true},
			"--approve":    {words: 1, keep: true},
			"--session-id": {words: 2},
			"--name":       {words: 2},
			"-n":           {words: 2},
		},
		resume: func(command []string, id string) ([]string, []string, bool) {
			return []string{command[0], "--session-id", id}, command[1:], true
		},
	},
}

func isResumedCodex(command []string) bool {
	return len(command) > 1 && command[1] == "resume"
}

func resumeCommand(recorded []string, transcript string) ([]string, error) {
	if transcript == "" {
		return nil, errors.New("it has no transcript label")
	}
	unknown := errors.New("sxf cannot resume its recorded start command")
	separator := slices.Index(recorded, "--")
	if separator < 2 || recorded[1] != "agent-env" || separator == len(recorded)-1 {
		return nil, unknown
	}
	command := recorded[separator+1:]
	for _, h := range harnesses {
		id, ours := strings.CutPrefix(transcript, h.transcriptPrefix)
		if !ours || filepath.Base(command[0]) != h.program {
			continue
		}
		head, rest, ok := h.resume(command, id)
		if !ok {
			return nil, unknown
		}
		kept, ok := keptOptions(rest, h.options)
		if !ok {
			return nil, unknown
		}
		return slices.Concat(recorded[:separator+1], head, kept), nil
	}
	return nil, unknown
}

func keptOptions(args []string, options map[string]option) ([]string, bool) {
	var kept []string
	for i := 0; i < len(args); i++ {
		name, _, joined := strings.Cut(args[i], "=")
		o, known := options[name]
		if !known {
			if strings.HasPrefix(args[i], "-") || i != len(args)-1 {
				return nil, false
			}
			continue
		}
		words := o.words
		if joined {
			words = 1
		}
		if i+words > len(args) {
			return nil, false
		}
		if o.keep {
			kept = append(kept, args[i:i+words]...)
		}
		i += words - 1
	}
	return kept, true
}

func namedSessionCommand(command []string, transcriptID, name string) []string {
	started := []string{command[0]}
	if transcriptID != "" {
		started = append(started, "--session-id", transcriptID)
	}
	if name != "" && !hasOption(command, "--name", "-n") {
		started = append(started, "-n", name)
	}
	return append(started, command[1:]...)
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func launchCommand(ctx context.Context, hc hcClient, out *terminalOutput, address string, command, env []string) []string {
	if isCodex(command) {
		if address != "" && !isResumedCodex(command) {
			if err := startCodexWatcher(out, address); err != nil {
				out.plainError(fmt.Errorf("warning: this terminal gets no transcript label: %w", err))
			}
		}
		return command
	}
	explicit := hasOption(command, "--session-id", "--resume", "-r", "--continue", "-c")
	var prefix string
	switch filepath.Base(command[0]) {
	case "claude":
		prefix = claudeTranscriptPrefix
	case "pi":
		if explicit || hasOption(command, "--session", "--fork", "--no-session") {
			return command
		}
		prefix = piTranscriptPrefix
	default:
		return command
	}
	var term terminal
	if address != "" {
		var err error
		if term, err = hc.get(ctx, address); err != nil {
			out.plainError(fmt.Errorf("warning: could not read terminal %s, so the agent gets no name: %w", address, err))
		}
	}
	if explicit {
		return namedSessionCommand(command, "", term.Name)
	}
	if id, labelled := strings.CutPrefix(term.Labels[labelTranscript], prefix); labelled && id != "" {
		return namedSessionCommand(command, id, term.Name)
	}
	id := newUUID()
	if address != "" {
		writeTranscriptLabel(ctx, hc, out, address, prefix+id)
	}
	return namedSessionCommand(command, id, term.Name)
}

func (t terminal) resumedTranscript() bool {
	command, err := resumeCommand(t.Argv, t.Labels[labelTranscript])
	return err == nil && slices.Equal(command, t.Argv)
}

func (run runInfo) leadCommand(m model, prompt string, labels map[string]string) []string {
	command := run.agentCommand(m, []string{run.GitDir, run.Worktrees})
	return append(m.withTranscript(command, labels), prompt)
}

func runAgentCommand(args []string, hc hcClient, out *terminalOutput) (bool, error) {
	if len(args) > 0 {
		switch args[0] {
		case "agent":
			return true, agentCLI(args[1:], hc, out)
		case "agent-env":
			return true, execAgent(args[1:], hc, out)
		case codexWatcherCommand:
			return true, watchCodex(context.Background(), args[1:], hc, out)
		}
	}
	return false, nil
}
