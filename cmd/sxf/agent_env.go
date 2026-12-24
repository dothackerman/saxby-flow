package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

const launchTimeout = 10 * time.Second

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type accessScope struct {
	names, folders []string
}

func readAccessScope(dir string, out *terminalOutput, refresh bool) (accessScope, error) {
	var scope accessScope
	access := filepath.Join(dir, "access")
	legacy := filepath.Join(dir, "env.md")
	if _, err := os.Stat(access); errors.Is(err, fs.ErrNotExist) {
		scope.names, err = readEnvConfig(legacy)
		if err != nil {
			return scope, err
		}
	} else if err != nil {
		return scope, err
	} else {
		if err := scope.readFile(access, false, out, refresh); err != nil {
			return scope, err
		}
		if _, err := os.Stat(legacy); err == nil {
			out.plainError(ignoredLegacyEnv(legacy))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return scope, err
		}
	}
	err := scope.readFile(filepath.Join(dir, "access.local"), true, out, refresh)
	return scope, err
}

func ignoredLegacyEnv(path string) error {
	return fmt.Errorf("warning: %s exists; access is used and env.md is not read", path)
}

func accessHeader(line string) bool { return strings.HasPrefix(line, "[") }

type accessLine struct {
	section, text string
}

func accessLines(source []byte) iter.Seq2[int, accessLine] {
	return func(yield func(int, accessLine) bool) {
		section := ""
		for i, raw := range strings.Split(string(source), "\n") {
			line := strings.TrimSpace(raw)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if accessHeader(line) {
				section = line
			}
			if !yield(i, accessLine{section, line}) {
				return
			}
		}
	}
}

func (scope *accessScope) readFile(path string, local bool, out *terminalOutput, refresh bool) error {
	source, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	var problems []error
	for i, entry := range accessLines(source) {
		section, line := entry.section, entry.text
		if accessHeader(line) {
			if section != "[variables]" && section != "[folders]" && (!local || (section != "[declined]" && section != "[herdr]")) {
				problems = append(problems, fmt.Errorf("line %d: unknown section %q", i+1, line))
			}
			continue
		}
		if section == "" {
			problems = append(problems, fmt.Errorf("line %d: entry before first section", i+1))
			continue
		}
		if section == "[folders]" {
			folder, reason, err := resolveAccessFolder(line)
			if err != nil {
				problems = append(problems, fmt.Errorf("line %d: %w", i+1, err))
				continue
			}
			if refresh && reason == notAccessFolder {
				problems = append(problems, fmt.Errorf("line %d: %q is %s", i+1, line, reason))
				continue
			}
			if reason != "" {
				out.plainError(fmt.Errorf("WARNING: skipping folder %q in %s line %d: %s", line, path, i+1, reason))
				continue
			}
			if !slices.Contains(scope.folders, folder) {
				scope.folders = append(scope.folders, folder)
			}
		}
		if section == "[variables]" {
			if !envName.MatchString(line) {
				problems = append(problems, fmt.Errorf("line %d: expected a name", i+1))
				continue
			}
			if !slices.Contains(scope.names, line) {
				scope.names = append(scope.names, line)
			}
		}
	}
	if err := errors.Join(problems...); err != nil {
		return fmt.Errorf("%s:\n%w", path, err)
	}
	return nil
}

func resolvedPath(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolvedPath(parent), filepath.Base(path))
}

func containsPath(parent, child string) bool {
	rel, err := filepath.Rel(resolvedPath(parent), resolvedPath(child))
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

const (
	notAccessFolder     = "not a folder"
	missingAccessFolder = "folder does not exist"
)

func resolveAccessFolder(entry string) (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	if !filepath.IsAbs(entry) && !strings.HasPrefix(entry, "~/") {
		return "", "", fmt.Errorf("folder %q must be absolute or start with ~/", entry)
	}
	if slices.Contains(strings.Split(entry, "/"), "..") {
		return "", "", fmt.Errorf("folder %q contains a .. component", entry)
	}
	folder := entry
	if suffix, ok := strings.CutPrefix(entry, "~/"); ok {
		folder = filepath.Join(home, suffix)
	}
	folder = filepath.Clean(folder)
	if containsPath(folder, home) && containsPath(home, folder) || containsPath(folder, "/") {
		return "", "", fmt.Errorf("folder %q must not be home or /", entry)
	}
	protected := filepath.SplitList(os.Getenv("PATH"))
	protected = append(protected, filepath.Join(home, ".local", "bin"))
	release, err := releasePath("placeholder")
	if err != nil {
		return "", "", err
	}
	protected = append(protected, filepath.Dir(filepath.Dir(release)))
	releases := filepath.Dir(filepath.Dir(release))
	entries, readErr := os.ReadDir(releases)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return "", "", readErr
	}
	for _, version := range entries {
		if version.IsDir() || version.Type()&os.ModeSymlink != 0 {
			protected = append(protected, filepath.Join(releases, version.Name()))
		}
	}
	if executable, e := os.Executable(); e == nil {
		protected = append(protected, filepath.Dir(executable))
	}
	for _, dir := range protected {
		if dir == "" {
			dir = "."
		}
		if !filepath.IsAbs(dir) {
			dir, err = filepath.Abs(dir)
			if err != nil {
				return "", "", err
			}
		}
		if containsPath(folder, dir) {
			return "", "contains an executable directory", nil
		}
	}
	info, err := os.Stat(folder)
	if errors.Is(err, os.ErrNotExist) {
		return "", missingAccessFolder, nil
	}
	if err != nil {
		return "", "", err
	}
	if !info.IsDir() {
		return "", notAccessFolder, nil
	}
	return folder, "", nil
}

func readEnvConfig(path string) ([]string, error) {
	source, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	var problems []error
	seen := make(map[string]bool)
	for i, line := range strings.Split(string(source), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "    ") {
			continue
		}
		name := strings.Trim(line, " \t")
		if name == "" || strings.HasPrefix(name, "#") {
			continue
		}
		if !envName.MatchString(name) {
			problems = append(problems, fmt.Errorf("line %d: expected a name", i+1))
			continue
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	if err := errors.Join(problems...); err != nil {
		return nil, fmt.Errorf("%s:\n%w", path, err)
	}
	return names, nil
}

func agentEnvironment(environment, names []string) []string {
	allowed := make(map[string]bool, len(names))
	for _, name := range names {
		allowed[name] = true
	}
	var filtered []string
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		if allowed[name] || builtinEnv(name) {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

func builtinEnv(name string) bool {
	switch name {
	case "HOME", "USER", "LOGNAME", "SHELL", "PATH",
		"LANG", "LANGUAGE", "TZ", "TMPDIR",
		"TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION",
		"SSH_AUTH_SOCK", "DBUS_SESSION_BUS_ADDRESS",
		"GH_TOKEN", "GH_HOST", "GH_ENTERPRISE_TOKEN", "GH_CONFIG_DIR", "GITHUB_TOKEN",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS":
		return true
	}
	return strings.HasPrefix(name, "LC_") || strings.HasPrefix(name, "XDG_") || strings.HasPrefix(name, "HC_")
}

func writeTranscriptLabel(ctx context.Context, hc hcClient, out *terminalOutput, address, transcript string) {
	write := func() error { return hc.label(ctx, address, map[string]string{labelTranscript: transcript}) }
	if write() == nil {
		return
	}
	if err := write(); err != nil {
		out.plainError(fmt.Errorf("warning: could not write the label %s=%s: %w", labelTranscript, transcript, err))
	}
}

func linkedGitDirs(ctx context.Context, env []string) (common, gitDir string, ok bool) {
	git := exec.CommandContext(ctx, "git", "rev-parse", "--path-format=absolute", "--git-common-dir", "--absolute-git-dir")
	git.Env = env
	git.WaitDelay = waitDelay
	dirs, err := output(ctx, git)
	if err != nil {
		return "", "", false
	}
	common, gitDir, ok = strings.Cut(dirs, "\n")
	relative, err := filepath.Rel(common, gitDir)
	return common, gitDir, ok && err == nil && relative != "." && filepath.IsLocal(relative)
}

type agentLaunchOptions struct {
	names, roots []string
	github       githubPreflight
}

func parseAgentLaunchOptions(args []string) (agentLaunchOptions, error) {
	var options agentLaunchOptions
	for i := 0; i < len(args); i++ {
		name := args[i]
		switch name {
		case "--github", "--github-worktree", "--writable":
			if i+1 >= len(args) {
				return options, fmt.Errorf("agent-env: %s requires a value", name)
			}
			i++
			switch name {
			case "--github":
				options.github.repo = args[i]
			case "--github-worktree":
				options.github.worktree = args[i]
			case "--writable":
				options.roots = append(options.roots, args[i])
			}
		default:
			if !envName.MatchString(name) {
				return options, fmt.Errorf("agent-env: argument %d: expected a name", i+1)
			}
			options.names = append(options.names, name)
		}
	}
	return options, nil
}

func execAgent(args []string, hc hcClient, out *terminalOutput) error {
	separator := slices.Index(args, "--")
	if separator < 0 || separator == len(args)-1 {
		return errors.New("usage: sxf agent-env [NAME | --writable FOLDER]… -- program [args…]")
	}
	options, err := parseAgentLaunchOptions(args[:separator])
	if err != nil {
		return err
	}
	command := args[separator+1:]
	path, err := exec.LookPath(command[0])
	if err != nil && !errors.Is(err, exec.ErrDot) {
		return err
	}
	env := agentCoreEnvironment(agentEnvironment(os.Environ(), options.names))
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	binDir := filepath.Dir(executable)
	dir := binDir
	for i, entry := range env {
		if path, ok := strings.CutPrefix(entry, "PATH="); ok {
			if path != dir && !strings.HasPrefix(path, dir+":") {
				env[i] = "PATH=" + dir + ":" + path
			}
			dir = ""
			break
		}
	}
	if dir != "" {
		env = append(env, "PATH="+dir)
	}
	address := os.Getenv("HC_TERMINAL_ID")
	auth := options.github.checkAuthentication(env, binDir)
	if auth.warning != nil {
		out.plainError(auth.warning)
	}
	if err := auth.failure; err != nil {
		if address == "" {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), launchTimeout)
		defer cancel()
		if labelErr := hc.label(ctx, address, map[string]string{labelStartupFailure: err.Error()}); labelErr != nil {
			return errors.Join(err, errors.New("could not report the startup failure to the supervisor"))
		}
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), launchTimeout)
	defer cancel()
	roots := options.roots
	if isCodex(command) {
		if common, gitDir, ok := linkedGitDirs(ctx, env); ok && codexRoots(roots).resolvesTo(common) {
			roots = append(roots, gitDir)
		}
		at := 1
		if isResumedCodex(command) && len(command) >= 3 {
			at = 3
		}
		command = slices.Concat(command[:at], []string{"-c", codexRoots(roots).option()}, command[at:])
	}
	command = launchCommand(ctx, hc, out, address, command, env)
	if err := syscall.Exec(path, command, env); err != nil {
		return fmt.Errorf("exec %s: %w", path, err)
	}
	return nil
}
