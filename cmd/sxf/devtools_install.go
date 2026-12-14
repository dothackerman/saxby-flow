package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

type knownDevTool struct {
	name    string
	markers []string
	command []string
	folders func(string, string) ([]string, error)
	query   func(context.Context, string) (string, error)
}

func singleCache(output, _ string) ([]string, error) { return []string{output}, nil }

var knownDevTools = []knownDevTool{
	{"uv", []string{"uv.lock"}, []string{"cache", "dir"}, singleCache, nil},
	{"npm", []string{"package-lock.json", "npm-shrinkwrap.json"}, []string{"config", "get", "cache"}, func(output, _ string) ([]string, error) {
		return []string{filepath.Join(output, "_cacache"), filepath.Join(output, "_logs")}, nil
	}, nil},
	{"go", []string{"go.mod"}, []string{"env", "GOCACHE", "GOMODCACHE", "GOPATH"}, func(output, _ string) ([]string, error) {
		lines := strings.Split(output, "\n")
		if len(lines) != 3 || lines[2] == "" {
			return nil, fmt.Errorf("go returned invalid cache folders %q", output)
		}
		folders := []string{lines[1], filepath.Join(filepath.SplitList(lines[2])[0], "pkg", "sumdb")}
		if lines[0] == "off" {
			return folders, nil
		}
		return append([]string{lines[0]}, folders...), nil
	}, nil},
	{"dotnet", []string{"*.sln", "*.slnx"}, []string{"nuget", "locals", "all", "--list"}, func(output, home string) ([]string, error) {
		var httpCache, packages string
		for line := range strings.SplitSeq(output, "\n") {
			key, value, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			switch strings.TrimSpace(key) {
			case "http-cache":
				httpCache = strings.TrimSpace(value)
			case "global-packages":
				packages = strings.TrimSpace(value)
			}
		}
		if httpCache == "" || packages == "" {
			return nil, fmt.Errorf("dotnet returned invalid NuGet cache folders %q", output)
		}
		if cliHome := os.Getenv("DOTNET_CLI_HOME"); cliHome != "" {
			home = cliHome
		}
		return []string{httpCache, packages, filepath.Join(home, ".dotnet", "toolResolverCache")}, nil
	}, nil},
	{"pnpm", []string{"pnpm-lock.yaml"}, nil, func(output, home string) ([]string, error) {
		lines := strings.Split(output, "\n")
		if len(lines) != 4 {
			return nil, fmt.Errorf("pnpm returned invalid cache folders %q", output)
		}
		cache, state := lines[1], lines[2]
		if cache == "undefined" || cache == "" {
			base := os.Getenv("XDG_CACHE_HOME")
			if base == "" {
				if runtime.GOOS == "darwin" {
					base = filepath.Join(home, "Library", "Caches")
				} else {
					base = filepath.Join(home, ".cache")
				}
			}
			cache = filepath.Join(base, "pnpm")
		}
		if state == "undefined" || state == "" {
			base := os.Getenv("XDG_STATE_HOME")
			major, _ := strconv.Atoi(strings.SplitN(lines[3], ".", 2)[0])
			if base != "" {
				state = filepath.Join(base, "pnpm")
			} else if runtime.GOOS == "darwin" && major < 12 {
				state = filepath.Join(home, ".pnpm-state")
			} else {
				state = filepath.Join(home, ".local", "state", "pnpm")
			}
		}
		return []string{lines[0], cache, state}, nil
	}, func(ctx context.Context, dir string) (string, error) {
		var outputs []string
		for _, args := range [][]string{{"store", "path"}, {"config", "get", "cache-dir"}, {"config", "get", "state-dir"}, {"--version"}} {
			out, err := toolOutput(ctx, dir, "pnpm", args...)
			if err != nil {
				return "", err
			}
			outputs = append(outputs, out)
		}
		return strings.Join(outputs, "\n"), nil
	}},
	{"yarn", []string{"yarn.lock"}, nil, func(output, _ string) ([]string, error) { return strings.Split(output, "\n"), nil }, func(ctx context.Context, dir string) (string, error) {
		version, err := toolOutput(ctx, dir, "yarn", "--version")
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(version, "1.") {
			cache, err := toolOutput(ctx, dir, "yarn", "cache", "dir")
			if err != nil {
				return "", err
			}
			return filepath.Dir(cache), nil
		}
		cache, err := toolOutput(ctx, dir, "yarn", "config", "get", "cacheFolder")
		if err != nil {
			return "", err
		}
		global, err := toolOutput(ctx, dir, "yarn", "config", "get", "globalFolder")
		if err != nil {
			return "", err
		}
		return cache + "\n" + filepath.Join(global, "index"), nil
	}},
}

const keepInstalledGoToolchain = "GOTOOLCHAIN=local"

func toolOutput(ctx context.Context, emptyFolderOutsideRepository, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = emptyFolderOutsideRepository
	cmd.Env = append(os.Environ(), keepInstalledGoToolchain)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w", strings.Join(cmd.Args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func checkConfigureCheckout(ctx context.Context, dir string) error {
	if err := checkRoot(ctx, dir); err != nil {
		return err
	}
	pin, err := readCheckoutPin(dir)
	if err != nil {
		return err
	}
	if pin == "" {
		return errors.New("no sxf version pin found; run the shared installer from the repository root")
	}
	return nil
}

func configureDevTools(ctx context.Context, dir string, accept, noInput, revisitDeclines bool, out *terminalOutput) error {
	tracked, err := exec.CommandContext(ctx, "git", "-C", dir, "ls-files", "--deduplicate", "-z").Output()
	if err != nil {
		return fmt.Errorf("cannot list tracked files: %w. Check that git ls-files works in this checkout", err)
	}
	const localPath = ".sxf/config/access.local"
	path := filepath.Join(dir, localPath)
	data, _, err := readDevToolChoices(path)
	if err != nil {
		return fmt.Errorf("cannot read choices in %s: %w. Restore a readable, regular file at that path", localPath, err)
	}
	shared, err := os.ReadFile(filepath.Join(dir, sharedAccessPath))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("cannot read shared folders: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	probe := ""
	defer func() {
		if probe != "" {
			_ = os.RemoveAll(probe)
		}
	}()
	var proposals []toolProposal
	var problems []error
	for _, tool := range knownDevTools {
		var markers []string
		for file := range strings.SplitSeq(string(tracked), "\x00") {
			for _, pattern := range tool.markers {
				matched, err := filepath.Match(pattern, filepath.Base(file))
				if err != nil {
					return fmt.Errorf("invalid marker pattern: %w", err)
				}
				if matched {
					markers = append(markers, file)
					break
				}
			}
		}
		if len(markers) == 0 || (!revisitDeclines && localHas(string(data), "declined", tool.name)) {
			continue
		}
		found := markers[0]
		if len(markers) > 1 {
			found += fmt.Sprintf(" and %d more", len(markers)-1)
		}
		source := fmt.Sprintf("%s (%s)", tool.name, found)
		if _, err := exec.LookPath(tool.name); err != nil {
			out.plain(fmt.Sprintf("%s: not installed; skipped. Install %s, put it on PATH, then run sxf configure.", source, tool.name))
			continue
		}
		if probe == "" {
			if probe, err = emptyFolderWithOnlyUserConfigAbove(home); err != nil {
				return fmt.Errorf("cannot create a folder for dev-tool queries: %w. Make sure your home directory is writable", err)
			}
		}
		var result string
		if tool.query != nil {
			result, err = tool.query(ctx, probe)
		} else {
			result, err = toolOutput(ctx, probe, tool.name, tool.command...)
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: cache query failed; skipped. Check that the query works in your shell: %w", source, err))
			continue
		}
		proposal, err := tool.propose(source, result, home, string(data), string(shared))
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: invalid cache folder; skipped. Correct the tool's cache settings: %w", source, err))
			continue
		}
		if len(proposal.folders) > 0 {
			proposals = append(proposals, proposal)
		}
	}
	if len(proposals) == 0 {
		return errors.Join(problems...)
	}
	showDevToolProposals(proposals, out)
	const applyProposals = "Run sxf configure in a terminal to review folder choices. Run sxf configure --yes to accept all proposals, including previously declined tools."
	if !accept {
		if noInput {
			out.plain(applyProposals)
			return errors.Join(problems...)
		}
		tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil || !isTerminal(tty) {
			if tty != nil {
				_ = tty.Close()
			}
			out.plain(applyProposals)
			return errors.Join(problems...)
		}
		defer func() { _ = tty.Close() }()
		if err := chooseDevTools(tty, proposals); err != nil {
			return errors.Join(errors.Join(problems...), fmt.Errorf("no choices from this prompt were saved: %w", err))
		}
	}
	if _, err := command(ctx, dir, "git", "check-ignore", "-q", "--", localPath); err != nil {
		return errors.Join(errors.Join(problems...), fmt.Errorf("cannot save new choices. Make %s untracked and Git-ignored: %w", localPath, err))
	}
	return errors.Join(append(problems, saveDevTools(path, proposals, revisitDeclines, out))...)
}

func (tool knownDevTool) propose(source, result, home, data, shared string) (toolProposal, error) {
	folders, err := tool.folders(result, home)
	if err != nil {
		return toolProposal{}, err
	}
	proposal := toolProposal{name: tool.name, source: source}
	seen := make(map[string]bool)
	for _, reported := range folders {
		folder := filepath.Clean(reported)
		if !filepath.IsAbs(folder) || strings.ContainsAny(reported, "\r\n") {
			return toolProposal{}, fmt.Errorf("invalid path %q", reported)
		}
		if seen[folder] {
			continue
		}
		seen[folder] = true
		entry := folder
		if relative, ok := strings.CutPrefix(folder, home+string(filepath.Separator)); ok {
			entry = "~/" + relative
		}
		_, reason, err := resolveAccessFolder(entry)
		if err != nil {
			return toolProposal{}, err
		}
		missing := reason == missingAccessFolder
		if reason != "" && !missing {
			return toolProposal{}, fmt.Errorf("%s: %s", folder, reason)
		}
		listed := localHas(data, "folders", entry) || localHas(data, "folders", folder)
		sharedFolder := localHas(shared, "folders", entry) || localHas(shared, "folders", folder)
		if !listed && !sharedFolder || missing || localHas(data, "declined", tool.name) {
			proposal.folders = append(proposal.folders, cacheFolder{path: folder, entry: entry, missing: missing, shared: sharedFolder})
		}
	}
	return proposal, nil
}

func emptyFolderWithOnlyUserConfigAbove(home string) (string, error) {
	return os.MkdirTemp(home, ".sxf-probe-")
}

type cacheFolder struct {
	path, entry     string
	missing, shared bool
}

type toolProposal struct {
	name, source string
	folders      []cacheFolder
	declined     bool
}

func showDevToolProposals(proposals []toolProposal, out *terminalOutput) {
	var folders []cacheFolder
	sources := make(map[string][]string)
	for _, proposal := range proposals {
		for _, folder := range proposal.folders {
			if len(sources[folder.path]) == 0 {
				folders = append(folders, folder)
			}
			sources[folder.path] = append(sources[folder.path], proposal.source)
		}
	}
	for _, folder := range folders {
		description := strings.Join(sources[folder.path], ", ") + ": " + folder.entry
		if folder.missing {
			description += " (will create)"
		}
		out.plain(description)
	}
}

func chooseDevTools(tty *os.File, proposals []toolProposal) error {
	reader := bufio.NewReader(tty)
	ask := func(prompt string) (string, error) {
		if err := writePrompt(tty, prompt); err != nil {
			return "", err
		}
		answer, err := reader.ReadString('\n')
		return strings.ToLower(strings.TrimSpace(answer)), err
	}
	for {
		answer, err := ask("Add dev-tool folders? [all/choose/none] (default: all): ")
		if err != nil {
			return fmt.Errorf("read dev-tool choice: %w", err)
		}
		switch answer {
		case "", "all", "a":
			return nil
		case "none", "n":
			for i := range proposals {
				proposals[i].declined = true
			}
			return nil
		case "choose", "c":
			for i, p := range proposals {
				for {
					answer, err := ask(fmt.Sprintf("Add folders for %s? [y/n]: ", p.name))
					if err != nil {
						return fmt.Errorf("read %s choice: %w", p.name, err)
					}
					switch answer {
					case "y", "yes":
					case "n", "no":
						proposals[i].declined = true
					default:
						continue
					}
					break
				}
			}
			return nil
		}
	}
}

func readDevToolChoices(path string) ([]byte, fs.FileMode, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0o644, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%s must be a regular file", path)
	}
	data, err := os.ReadFile(path)
	return data, info.Mode().Perm(), err
}

func saveDevTools(path string, proposals []toolProposal, revisitDeclines bool, out *terminalOutput) error {
	saveError := func(err error) error {
		return fmt.Errorf("could not save new choices in %s: %w. Restore write access to the file and its directory", path, err)
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return saveError(err)
	}
	defer func() { _ = dir.Close() }()
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return saveError(err)
	}
	original, mode, err := readDevToolChoices(path)
	if err != nil {
		return saveError(err)
	}
	data := original
	var messages []string
	var problems []error
	for _, p := range proposals {
		if !revisitDeclines && localHas(string(data), "declined", p.name) {
			continue
		}
		if p.declined {
			if !localHas(string(data), "declined", p.name) {
				data = addLocalLine(data, "declined", p.name)
			}
			messages = append(messages, "Declined "+p.name)
			continue
		}
		if err := p.createFolders(out); err != nil {
			problems = append(problems, err)
			continue
		}
		for _, folder := range p.folders {
			if folder.shared || localHas(string(data), "folders", folder.entry) || localHas(string(data), "folders", folder.path) {
				continue
			}
			data = addLocalLine(data, "folders", folder.entry)
			messages = append(messages, "Added "+folder.entry)
		}
		data = removeLocalLine(data, "declined", p.name)
	}
	changed := !bytes.Equal(data, original)
	if changed {
		if err := replaceFile(path, bytes.NewReader(data), mode); err != nil {
			return errors.Join(append(problems, saveError(err))...)
		}
	}
	for _, message := range messages {
		out.plain(message)
	}
	if changed {
		out.plain("Saved choices in " + path + ". Run sxf configure to revisit declines or edit this file to manage its entries.")
	}
	return errors.Join(problems...)
}

func (p toolProposal) createFolders(out *terminalOutput) error {
	for _, folder := range p.folders {
		_, statErr := os.Stat(folder.path)
		if err := os.MkdirAll(folder.path, 0o755); err != nil {
			return fmt.Errorf("%s: cannot create cache folder %q: %w. Make the destination writable or change the tool's cache settings; no new choices for %s were saved", p.source, folder.path, err, p.name)
		}
		if errors.Is(statErr, os.ErrNotExist) {
			out.plain("Created " + folder.path)
		}
	}
	return nil
}

func removeLocalLine(data []byte, section, value string) []byte {
	var result bytes.Buffer
	current := ""
	for line := range strings.SplitAfterSeq(string(data), "\n") {
		entry := strings.TrimSpace(line)
		if accessHeader(entry) {
			current = entry
		}
		if current != "["+section+"]" || entry != value {
			result.WriteString(line)
		}
	}
	return result.Bytes()
}

func localHas(data, section, value string) bool {
	current := ""
	for line := range strings.SplitSeq(data, "\n") {
		line = strings.TrimSpace(line)
		if accessHeader(line) {
			current = line
			continue
		}
		if section == "folders" && current == "["+section+"]" {
			line = filepath.Clean(line)
		}
		if current == "["+section+"]" && line == value {
			return true
		}
	}
	return false
}

func addLocalLine(data []byte, name, entry string) []byte {
	text := string(data)
	pos, section := 0, false
	for pos < len(text) {
		end := strings.IndexByte(text[pos:], '\n')
		if end < 0 {
			end = len(text)
		} else {
			end += pos + 1
		}
		line := strings.TrimSpace(text[pos:end])
		if section && accessHeader(line) {
			break
		}
		if line == "["+name+"]" {
			section = true
		}
		pos = end
	}
	prefix := text[:pos]
	suffix := text[pos:]
	if prefix != "" && !strings.HasSuffix(prefix, "\n") {
		prefix += "\n"
	}
	if !section {
		prefix += "[" + name + "]\n"
	}
	return []byte(prefix + entry + "\n" + suffix)
}
