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

func (m model) withTranscript(command []string, labels map[string]string) []string {
	if m.Harness == "codex" {
		return command
	}
	id, label := newTranscript(m.Harness + ":")
	labels[labelTranscript] = label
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
	skillDirs []string
	skillCall string
	command   func(model) []string
	options   map[string]option
	resume    func(command []string, id string) (head, rest []string, ok bool)
}

var harnesses = map[string]harness{
	"claude": {
		skillDirs: []string{".claude"},
		skillCall: "/%s",
		command: func(m model) []string {
			return []string{"claude", "--permission-mode", "auto", "--model", "claude-" + strings.ReplaceAll(m.Name, ".", "-"), "--effort", m.Effort, "--disallowedTools", "Agent,Task,Workflow"}
		},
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
	"codex": {
		skillDirs: []string{".agents"},
		skillCall: "$%s",
		command: func(m model) []string {
			return []string{"codex", "--no-daemon", "--approve-for-me", "-m", m.Name, "-c", "model_reasoning_effort=" + m.Effort, "-c", "check_for_update_on_startup=false", "-c", "sandbox_workspace_write.network_access=true", "-c", "features.multi_agent=false", "-c", "features.multi_agent_v2=false", "-c", "agents.enabled=false"}
		},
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
	"pi": {
		skillDirs: []string{".agents", ".pi"},
		skillCall: "/skill:%s ",
		command: func(m model) []string {
			return []string{"pi", "--provider", m.Provider, "--model", m.Name, "--thinking", m.Effort, "--approve"}
		},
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

func recordedHarnessCommand(argv []string) []string {
	separator := slices.Index(argv, "--")
	if separator < 2 || argv[1] != "agent-env" || separator == len(argv)-1 {
		return nil
	}
	return argv[separator+1:]
}

func recordedPiProvider(command []string) (string, error) {
	invalid := errors.New("cannot inherit Pi provider: the recorded launch must contain exactly one valid --provider")
	flags, ok := recordedOptions(command[1:], harnesses["pi"].options)
	if !ok {
		return "", invalid
	}
	var provider string
	for _, flag := range flags {
		if strings.HasPrefix(flag.value, "--") {
			return "", invalid
		}
		if flag.name != "--provider" {
			continue
		}
		if provider != "" || strings.HasPrefix(flag.value, "-") || !validPiField(flag.value) {
			return "", invalid
		}
		provider = flag.value
	}
	if provider == "" {
		return "", invalid
	}
	return provider, nil
}

func resumeCommand(recorded []string, transcript string) ([]string, error) {
	if transcript == "" {
		return nil, errors.New("it has no transcript label")
	}
	unknown := errors.New("sxf cannot resume its recorded start command")
	command := recordedHarnessCommand(recorded)
	if len(command) == 0 {
		return nil, unknown
	}
	program := filepath.Base(command[0])
	h, known := harnesses[program]
	id, ours := strings.CutPrefix(transcript, program+":")
	if !known || !ours {
		return nil, unknown
	}
	head, rest, ok := h.resume(command, id)
	if !ok {
		return nil, unknown
	}
	flags, ok := recordedOptions(rest, h.options)
	if !ok {
		return nil, unknown
	}
	resumed := slices.Concat(recorded[:len(recorded)-len(command)], head)
	for _, flag := range flags {
		if h.options[flag.name].keep {
			resumed = append(resumed, flag.args...)
		}
	}
	return resumed, nil
}

type recordedOption struct {
	name, value string
	args        []string
}

func recordedOptions(args []string, options map[string]option) ([]recordedOption, bool) {
	var flags []recordedOption
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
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
		if words == 2 {
			value = args[i+1]
		}
		flags = append(flags, recordedOption{name: name, value: value, args: args[i : i+words]})
		i += words - 1
	}
	return flags, true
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

func newTranscript(prefix string) (id, label string) {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	id = fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
	return id, prefix + id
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
	if id, labelled := strings.CutPrefix(term.Labels[labelTranscript], prefix); labelled && (id != "" || prefix == claudeTranscriptPrefix) {
		return namedSessionCommand(command, id, term.Name)
	}
	id, label := newTranscript(prefix)
	if address != "" {
		writeTranscriptLabel(ctx, hc, out, address, label)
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
