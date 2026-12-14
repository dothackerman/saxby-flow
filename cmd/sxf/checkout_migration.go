package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dothackerman/saxby-flow/assets"
)

type checkoutMigration struct {
	out             *terminalOutput
	paths, notices  []string
	keptEnvironment string
}

func installProject(ctx context.Context, dir, executable string, out *terminalOutput) error {
	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return err
	}
	pin := filepath.Base(filepath.Dir(resolved))
	expected, err := releasePath(pin)
	if err != nil {
		return err
	}
	if !validRelease(pin) || resolved != expected {
		return errors.New("install a published sxf release with the shared installer before setting up this repository")
	}
	migration := checkoutMigration{out: out}
	if err := migration.apply(dir, pin); err != nil {
		return err
	}
	migration.report(ctx, dir, pin)
	return nil
}

func (m *checkoutMigration) apply(dir, pin string) (result error) {
	for _, parent := range []string{".sxf", ".sxf/config", ".agents", ".agents/skills", ".claude", ".claude/skills"} {
		info, err := os.Lstat(filepath.Join(dir, parent))
		if err == nil && !info.IsDir() {
			return fmt.Errorf("%s must be a directory", parent)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	retire, err := legacyCheckoutPaths(dir)
	if err != nil {
		return err
	}
	if len(retire) != 0 {
		m.out.plain("Finish or abandon runs started before v0.4.0 before migrating. The shared release cannot resume them.")
	}
	for _, parent := range []string{".sxf/config", ".agents/skills", ".claude/skills"} {
		if err := os.MkdirAll(filepath.Join(dir, parent), 0o755); err != nil {
			return err
		}
	}
	skills, err := assets.Files.ReadDir("skills")
	if err != nil {
		return err
	}
	backup, err := os.MkdirTemp(filepath.Join(dir, ".sxf"), "upgrade-")
	if err != nil {
		return err
	}
	type change struct{ path, original string }
	var changes []change
	defer func() {
		if result != nil {
			var failures []error
			for _, change := range slices.Backward(changes) {
				err := os.RemoveAll(change.path)
				if err == nil && change.original != "" {
					err = os.Rename(change.original, change.path)
				}
				failures = append(failures, err)
			}
			if err := errors.Join(failures...); err != nil {
				result = errors.Join(result, fmt.Errorf("restore the remaining files from %s: %w", backup, err))
				return
			}
		}
		result = errors.Join(result, os.RemoveAll(backup))
	}()
	preserve := func(relative string) error {
		path := filepath.Join(dir, relative)
		original := filepath.Join(backup, fmt.Sprintf("%d-%s", len(changes), filepath.Base(path)))
		if err := os.Rename(path, original); errors.Is(err, fs.ErrNotExist) {
			original = ""
		} else if err != nil {
			return err
		}
		changes = append(changes, change{path, original})
		m.paths = append(m.paths, relative)
		return nil
	}
	for _, kind := range []string{"spec", "ticket"} {
		name := "config/" + kind + ".md"
		target := ".sxf/" + name
		path := filepath.Join(dir, target)
		if _, err := os.Lstat(path); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := preserve(target); err != nil {
			return err
		}
		if err := installAsset(name, path, 0o644); err != nil {
			return err
		}
	}
	for _, entry := range skills {
		name := entry.Name()
		source, err := fs.Sub(assets.Files, "skills/"+name)
		if err != nil {
			return err
		}
		dest := ".agents/skills/" + name
		link := ".claude/skills/" + name
		if err := filepath.WalkDir(filepath.Join(dir, dest), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.IsDir() {
				return err
			}
			info, err := entry.Info()
			if err == nil && info.Mode().Perm()&0o222 == 0 {
				return fmt.Errorf("cannot replace read-only skill directory %s", path)
			}
			return err
		}); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := preserve(dest); err != nil {
			return err
		}
		if err := os.CopyFS(filepath.Join(dir, dest), source); err != nil {
			return err
		}
		if err := preserve(link); err != nil {
			return err
		}
		if err := os.Symlink("../../.agents/skills/"+name, filepath.Join(dir, link)); err != nil {
			return err
		}
	}
	const ignore = ".sxf/.gitignore"
	if err := preserve(ignore); err != nil {
		return err
	}
	if err := installAsset("ignore", filepath.Join(dir, ignore), 0o644); err != nil {
		return err
	}
	if err := m.installAccess(dir, preserve); err != nil {
		return err
	}
	for _, path := range retire {
		if err := preserve(path); err != nil {
			return err
		}
		if path == "sxf" {
			m.notices = append(m.notices, "Removed legacy launcher sxf.")
		} else {
			m.notices = append(m.notices, "Removed checkout-local executable "+path+".")
		}
	}
	m.paths = append(m.paths, ".sxf/version")
	return replaceFile(filepath.Join(dir, ".sxf/version"), strings.NewReader(pin+"\n"), 0o644)
}

func (m *checkoutMigration) report(ctx context.Context, dir, pin string) {
	m.out.plain("This checkout pins " + pin + " in .sxf/version.")
	m.out.plain("Refreshed shipped skills and harness links. Local edits to shipped skills are overwritten.")
	for _, notice := range m.notices {
		m.out.plain(notice)
	}
	if m.keptEnvironment != "" {
		m.out.plainError(ignoredLegacyEnv(m.keptEnvironment))
	}
	m.out.plain("Use the shared sxf command for future invocations.")
	args := append([]string{"status", "--porcelain=v1", "--no-renames", "--untracked-files=all", "--"}, m.paths...)
	status, err := command(ctx, dir, "git", args...)
	if err != nil {
		m.out.plainError(fmt.Errorf("could not list checkout setup changes. Review git status before committing: %w", err))
		return
	}
	if status == "" {
		m.out.plain("Git has no checkout setup changes to publish.")
		return
	}
	m.out.plain("Review these checkout setup changes.\n" + status + "\nStage the listed paths with git add -A -- <paths>, then commit and git push.")
}

func (m *checkoutMigration) installAccess(dir string, preserve func(string) error) error {
	const shared = ".sxf/config/access"
	const environment = ".sxf/config/env.md"
	access := filepath.Join(dir, shared)
	legacy := filepath.Join(dir, environment)
	if _, err := os.Lstat(access); err == nil {
		if _, err := os.Lstat(legacy); err == nil {
			m.keptEnvironment = legacy
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := preserve(shared); err != nil {
		return err
	}
	source, err := os.ReadFile(legacy)
	if errors.Is(err, fs.ErrNotExist) {
		return installAsset("config/access", access, 0o644)
	}
	if err != nil {
		return err
	}
	names, err := readEnvConfig(legacy)
	if err != nil {
		return err
	}
	var content strings.Builder
	content.WriteString("# Names in [variables] pass through to agents from each terminal.\n")
	for line := range strings.SplitSeq(string(source), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			content.WriteString(trimmed + "\n")
		} else if strings.HasPrefix(line, "    ") && trimmed != "" {
			content.WriteString("# " + trimmed + "\n")
		}
	}
	content.WriteString("[folders]\n\n[variables]\n")
	for _, name := range names {
		content.WriteString(name + "\n")
	}
	if err := replaceFile(access, strings.NewReader(content.String()), 0o644); err != nil {
		return err
	}
	if err := preserve(environment); err != nil {
		return err
	}
	m.notices = append(m.notices, "Converted "+environment+" to "+shared+".")
	return nil
}

func installAsset(name, path string, mode fs.FileMode) error {
	file, err := assets.Files.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	return replaceFile(path, file, mode)
}

const (
	legacyBinaryPath = ".sxf/bin/sxf"
	legacyProgramArg = `(?:"\$\(dirname[ \t]+(?:--[ \t]+)?"\$0"\)/\.sxf/bin/sxf"|"(?:\./)?\.sxf/bin/sxf"|(?:\./)?\.sxf/bin/sxf)`
	shellExec        = `^(?:exec[ \t]+)?`
	shellForwardArgs = `[ \t]+"\$@"(?:[ \t]|$)`
)

var (
	legacyProgram = regexp.MustCompile(`^` + legacyProgramArg + `$`)
	legacyForward = regexp.MustCompile(shellExec + `(?:"\$([a-zA-Z_][a-zA-Z0-9_]*)"|\$([a-zA-Z_][a-zA-Z0-9_]*))` + shellForwardArgs)
	legacyDirect  = regexp.MustCompile(shellExec + legacyProgramArg + shellForwardArgs)
)

func legacyCheckoutPaths(dir string) ([]string, error) {
	var paths []string
	launcher := filepath.Join(dir, "sxf")
	info, err := os.Lstat(launcher)
	switch {
	case err == nil && info.Mode().IsRegular():
		data, err := os.ReadFile(launcher)
		if err != nil {
			return nil, err
		}
		if isLegacyLauncher(string(data)) {
			paths = append(paths, "sxf")
		}
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	bin := filepath.Join(dir, ".sxf/bin")
	info, err = os.Lstat(bin)
	if errors.Is(err, fs.ErrNotExist) {
		return paths, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s must be a directory to retire the legacy executable", bin)
	}
	program := filepath.Join(dir, legacyBinaryPath)
	info, err = os.Lstat(program)
	if errors.Is(err, fs.ErrNotExist) {
		return paths, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return nil, fmt.Errorf("%s must be a file to retire the legacy executable", program)
	}
	return append(paths, legacyBinaryPath), nil
}

func isLegacyLauncher(script string) bool {
	if !strings.HasPrefix(script, "#!") {
		return false
	}
	bindings := make(map[string]bool)
	var invocation string
	for line := range strings.SplitSeq(script, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if name, value, ok := strings.Cut(line, "="); ok && envName.MatchString(name) {
			bindings[name] = legacyProgram.MatchString(value)
		}
		invocation = line
	}
	if legacyDirect.MatchString(invocation) {
		return true
	}
	forward := legacyForward.FindStringSubmatch(invocation)
	return forward != nil && bindings[forward[1]+forward[2]]
}
