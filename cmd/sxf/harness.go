package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var codexModel = regexp.MustCompile(`^(gpt-|o[0-9])`)

const claudeTranscriptPrefix = "claude:"

func (m model) command(gitDir string) []string {
	if codexModel.MatchString(m.Name) {
		roots, _ := json.Marshal([]string{gitDir})
		return []string{"codex", "--no-daemon", "--approve-for-me", "-m", m.Name, "-c", "model_reasoning_effort=" + m.Effort, "-c", "check_for_update_on_startup=false", "-c", "sandbox_workspace_write.network_access=true", "-c", "sandbox_workspace_write.writable_roots=" + string(roots)}
	}
	return []string{"claude", "--permission-mode", "auto", "--model", "claude-" + strings.ReplaceAll(m.Name, ".", "-"), "--effort", m.Effort}
}

func (m model) skillSigil() string {
	if codexModel.MatchString(m.Name) {
		return "$"
	}
	return "/"
}

func (m model) newTranscript() string {
	if codexModel.MatchString(m.Name) {
		return ""
	}
	return claudeTranscriptPrefix + newUUID()
}

func isClaude(command []string) bool {
	return filepath.Base(command[0]) == "claude"
}

func claudeChoosesTranscript(command []string) bool {
	return !hasOption(command, "--session-id", "--resume", "-r", "--continue", "-c")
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

func claudeCommand(command []string, transcriptID, name string) []string {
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
