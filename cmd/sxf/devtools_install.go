package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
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
		if len(lines) != 3 {
			return nil, fmt.Errorf("go returned invalid cache folders %q", output)
		}
		return []string{lines[0], lines[1], filepath.Join(strings.Split(lines[2], string(os.PathListSeparator))[0], "pkg", "sumdb")}, nil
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

func toolOutput(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func installDevTools(ctx context.Context, dir string, accept, noInput bool, out *terminalOutput) error {
	tracked, err := exec.CommandContext(ctx, "git", "-C", dir, "ls-files", "-z").Output()
	if err != nil {
		return fmt.Errorf("list tracked files: %w", err)
	}
	path := filepath.Join(dir, ".sxf/config/access.local")
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	type proposal struct {
		name, folder, entry string
		missing             bool
	}
	var proposals []proposal
	seen := make(map[string]bool)
	for _, tool := range knownDevTools {
		marker := ""
		for file := range strings.SplitSeq(string(tracked), "\x00") {
			for _, pattern := range tool.markers {
				matched, err := filepath.Match(pattern, filepath.Base(file))
				if err != nil {
					return fmt.Errorf("invalid marker pattern: %w", err)
				}
				if matched {
					marker = file
					break
				}
			}
			if marker != "" {
				break
			}
		}
		if marker == "" || localHas(string(data), "declined", tool.name) {
			continue
		}
		if _, err := exec.LookPath(tool.name); err != nil {
			out.plain(fmt.Sprintf("%s (%s): not installed; skipped", tool.name, marker))
			continue
		}
		var result string
		if tool.query != nil {
			result, err = tool.query(ctx, dir)
		} else {
			result, err = toolOutput(ctx, dir, tool.name, tool.command...)
		}
		if err != nil {
			return fmt.Errorf("%s cache folder: %w", tool.name, err)
		}
		folders, err := tool.folders(result, home)
		if err != nil {
			return err
		}
		for _, folder := range folders {
			if !filepath.IsAbs(folder) || folder == "/" || folder == home || strings.ContainsAny(folder, "\r\n") {
				return fmt.Errorf("%s returned invalid cache folder %q", tool.name, folder)
			}
			folder = filepath.Clean(folder)
			if folder == "/" || folder == filepath.Clean(home) {
				return fmt.Errorf("%s returned invalid cache folder %q", tool.name, folder)
			}
			entry := folder
			if relative, ok := strings.CutPrefix(folder, home+string(filepath.Separator)); ok {
				entry = "~/" + relative
			}
			if localHas(string(data), "folders", entry) || localHas(string(data), "folders", folder) {
				continue
			}
			key := tool.name + "\x00" + folder
			if seen[key] {
				continue
			}
			seen[key] = true
			info, err := os.Stat(folder)
			missing := errors.Is(err, os.ErrNotExist)
			if err != nil && !missing {
				return err
			}
			if err == nil && !info.IsDir() {
				return fmt.Errorf("%s is not a directory", folder)
			}
			description := fmt.Sprintf("%s (%s): %s", tool.name, marker, entry)
			if missing {
				description += " (will create)"
			}
			out.plain(description)
			proposals = append(proposals, proposal{tool.name, folder, entry, missing})
		}
	}
	if len(proposals) == 0 {
		return nil
	}
	choice := "all"
	var tty *os.File
	var reader *bufio.Reader
	if !accept && !noInput {
		tty, _ = os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if tty != nil && !isTerminal(tty) {
			_ = tty.Close()
			tty = nil
		}
		if tty != nil {
			defer func() { _ = tty.Close() }()
			reader = bufio.NewReader(tty)
		}
	}
	if !accept && tty == nil {
		out.plain("To add these folders, run: sxf install --yes")
		return nil
	}
	if tty != nil {
		for {
			if _, err := fmt.Fprint(tty, "Add dev-tool folders? [all/choose/none] (default: all): "); err != nil {
				return err
			}
			answer, err := reader.ReadString('\n')
			if err != nil {
				return fmt.Errorf("read dev-tool choice: %w", err)
			}
			switch strings.ToLower(strings.TrimSpace(answer)) {
			case "", "all", "a":
				choice = "all"
			case "choose", "c":
				choice = "choose"
			case "none", "n":
				choice = "none"
			default:
				continue
			}
			break
		}
	}
	decisions := make(map[string]bool)
	for _, p := range proposals {
		add := choice == "all"
		if choice == "choose" {
			if previous, ok := decisions[p.name]; ok {
				add = previous
			} else {
				for {
					if _, err := fmt.Fprintf(tty, "Add folders for %s? [y/n]: ", p.name); err != nil {
						return err
					}
					answer, err := reader.ReadString('\n')
					if err != nil {
						return fmt.Errorf("read %s choice: %w", p.name, err)
					}
					switch strings.ToLower(strings.TrimSpace(answer)) {
					case "y", "yes":
						add = true
					case "n", "no":
						add = false
					default:
						continue
					}
					break
				}
				decisions[p.name] = add
			}
		}
		if add {
			if p.missing {
				if err := os.MkdirAll(p.folder, 0o755); err != nil {
					return err
				}
				out.plain("Created " + p.folder)
			}
			data = addLocalLine(data, "folders", p.entry)
		} else if !localHas(string(data), "declined", p.name) {
			data = addLocalLine(data, "declined", p.name)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
		if add {
			out.plain(fmt.Sprintf("Added %s to %s; edit this file to change it", p.entry, path))
		} else {
			out.plain(fmt.Sprintf("Declined %s in %s; edit this file to change it", p.name, path))
		}
	}
	return nil
}

func localHas(data, section, value string) bool {
	current := ""
	for line := range strings.SplitSeq(data, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			current = strings.TrimSuffix(strings.TrimPrefix(line, "["), "]")
			continue
		}
		if current == section && line == value {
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
		if section && strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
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
