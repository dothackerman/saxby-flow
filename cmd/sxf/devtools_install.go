package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type knownDevTool struct {
	name, marker string
	command      []string
}

var knownDevTools = []knownDevTool{{"uv", "uv.lock", []string{"cache", "dir"}}}

func installDevTools(ctx context.Context, dir string, accept bool, out *terminalOutput) error {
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
	for _, tool := range knownDevTools {
		marker := ""
		for file := range strings.SplitSeq(string(tracked), "\x00") {
			if filepath.Base(file) == tool.marker {
				marker = file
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
		cmd := exec.CommandContext(ctx, tool.name, tool.command...)
		cmd.Dir = dir
		result, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("%s cache folder: %w", tool.name, err)
		}
		folder := strings.TrimSpace(string(result))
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
		out.plain(fmt.Sprintf("%s (%s): %s", tool.name, marker, entry))
		if !accept {
			out.plain("To add these folders, run: sxf install --yes")
			continue
		}
		if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(folder, 0o755); err != nil {
				return err
			}
			out.plain("Created " + folder)
		} else if err != nil {
			return err
		}
		data = addFolderLine(data, entry)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
		out.plain(fmt.Sprintf("Added %s to %s; edit this file to change it", entry, path))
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

func addFolderLine(data []byte, entry string) []byte {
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
		if line == "[folders]" {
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
		prefix += "[folders]\n"
	}
	return []byte(prefix + entry + "\n" + suffix)
}
