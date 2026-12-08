package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	codexWatcherCommand = "codex-transcript"
	codexWatchInterval  = time.Second
	codexWatchLimit     = 10 * time.Minute
)

type codexProcess struct {
	running       func() bool
	writableFiles func(context.Context) ([]string, error)
}

func startCodexWatcher(out *terminalOutput, address string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	watcher := exec.CommandContext(context.Background(), executable, codexWatcherCommand, strconv.Itoa(os.Getpid()), address)
	out.shareErrors(watcher)
	watcher.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return watcher.Start()
}

func watchCodex(ctx context.Context, args []string, hc hcClient, out *terminalOutput) error {
	usage := errors.New("usage: sxf " + codexWatcherCommand + " <process ID> <terminal address>")
	if len(args) != 2 {
		return usage
	}
	pid, err := strconv.Atoi(args[0])
	if err != nil {
		return usage
	}
	labelCodexTranscript(ctx, hc, out, args[1], codexProcess{
		running: func() bool { return os.Getppid() == pid },
		writableFiles: func(ctx context.Context) ([]string, error) {
			if runtime.GOOS == "darwin" {
				return runLsof(ctx, pid)
			}
			return procWritableFiles("/proc", pid)
		},
	}, sleep)
	return nil
}

func labelCodexTranscript(ctx context.Context, hc hcClient, out *terminalOutput, address string, codex codexProcess, pause func(context.Context, time.Duration) error) {
	ctx, cancel := context.WithTimeout(ctx, codexWatchLimit)
	defer cancel()
	var problem error
	for range int(codexWatchLimit / codexWatchInterval) {
		if !codex.running() {
			return
		}
		files, err := codex.writableFiles(ctx)
		problem = err
		if transcript := codexTranscript(files); transcript != "" {
			writing, cancel := context.WithTimeout(ctx, launchTimeout)
			defer cancel()
			writeTranscriptLabel(writing, hc, out, address, transcript)
			return
		}
		if pause(ctx, codexWatchInterval) != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				break
			}
			return
		}
	}
	warning := fmt.Errorf("warning: found no Codex transcript within %s, so this terminal gets no transcript label", codexWatchLimit)
	if problem != nil {
		warning = fmt.Errorf("%w: %w", warning, problem)
	}
	out.plainError(warning)
}

func runLsof(ctx context.Context, pid int) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, launchTimeout)
	defer cancel()
	listed, err := exec.CommandContext(ctx, "lsof", "-w", "-p", strconv.Itoa(pid), "-F", "an").Output()
	if len(listed) > 0 {
		err = nil
	}
	return lsofWritableFiles(string(listed)), err
}

var codexRollout = regexp.MustCompile(`^rollout-.+-([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\.jsonl$`)

const (
	approvalReviewerPrompt = "The following is the Codex agent history"
	linesBeforeFirstPrompt = 40
)

func codexTranscript(openForWriting []string) string {
	oldestFirst := slices.SortedFunc(slices.Values(openForWriting), func(a, b string) int {
		return strings.Compare(filepath.Base(a), filepath.Base(b))
	})
	for _, path := range oldestFirst {
		match := codexRollout.FindStringSubmatch(filepath.Base(path))
		if match == nil {
			continue
		}
		if isAgentTranscript(path) {
			return codexTranscriptPrefix + match[1]
		}
	}
	return ""
}

func isAgentTranscript(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	reader := bufio.NewReader(file)
	for range linesBeforeFirstPrompt {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return false
		}
		var entry struct {
			Type    string
			Payload struct {
				ThreadSource string `json:"thread_source"`
				Role         string
				Content      []struct{ Text string }
			}
		}
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		if entry.Type == "session_meta" && entry.Payload.ThreadSource != "" {
			return entry.Payload.ThreadSource == "user"
		}
		message := entry.Payload
		if message.Role == "user" && len(message.Content) > 0 {
			prompt := strings.TrimSpace(message.Content[0].Text)
			if prompt != "" && !strings.HasPrefix(prompt, "<") && !strings.HasPrefix(prompt, "# AGENTS.md instructions") {
				return !strings.HasPrefix(prompt, approvalReviewerPrompt)
			}
		}
	}
	return false
}

func procWritableFiles(proc string, pid int) ([]string, error) {
	dir := filepath.Join(proc, strconv.Itoa(pid))
	fds, err := os.ReadDir(filepath.Join(dir, "fd"))
	if err != nil {
		return nil, err
	}
	var files []string
	for _, fd := range fds {
		path, err := os.Readlink(filepath.Join(dir, "fd", fd.Name()))
		if err == nil && descriptorOpenForWriting(filepath.Join(dir, "fdinfo", fd.Name())) {
			files = append(files, path)
		}
	}
	return files, nil
}

func descriptorOpenForWriting(fdinfo string) bool {
	info, err := os.ReadFile(fdinfo)
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(info)) {
		if value, found := strings.CutPrefix(line, "flags:"); found {
			flags, err := strconv.ParseInt(strings.TrimSpace(value), 8, 64)
			return err == nil && flags&3 != 0
		}
	}
	return false
}

func lsofWritableFiles(listed string) []string {
	var files []string
	writing := false
	for line := range strings.Lines(listed) {
		field, value := line[0], strings.TrimSuffix(line[1:], "\n")
		switch field {
		case 'f':
			writing = false
		case 'a':
			writing = value == "w" || value == "u"
		case 'n':
			if writing {
				files = append(files, value)
			}
		}
	}
	return files
}
