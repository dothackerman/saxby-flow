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

func installProject(ctx context.Context, transaction checkoutTransaction, executable string, out *terminalOutput) error {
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
	if err := migration.apply(ctx, transaction, pin); err != nil {
		return fmt.Errorf("checkout setup failed. Correct the reported problem and rerun the installer: %w", err)
	}
	migration.report(ctx, transaction.root, pin)
	return nil
}

var checkoutParents = []string{".sxf", ".sxf/config", ".agents", ".agents/skills", ".claude", ".claude/skills"}

func missingCheckoutDirectories(dir string, paths []string) ([]string, error) {
	var missing []string
	for _, relative := range paths {
		path := filepath.Join(dir, relative)
		info, err := os.Lstat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			missing = append(missing, relative)
		case err != nil:
			return nil, err
		case !info.IsDir():
			return nil, fmt.Errorf("%s must be a directory", path)
		}
	}
	return missing, nil
}

func (m *checkoutMigration) apply(ctx context.Context, transaction checkoutTransaction, pin string) error {
	dir := transaction.root
	parents, err := missingCheckoutDirectories(dir, checkoutParents)
	if err != nil {
		return err
	}
	if _, err := readCheckoutPin(dir); err != nil {
		return err
	}
	updates, err := m.plan(dir, pin)
	if err != nil {
		return err
	}
	if err := transaction.apply(ctx, updates, parents); err != nil {
		restored, recovery := transaction.recover()
		if recovery != nil {
			return errors.Join(err, recovery)
		}
		if restored {
			return fmt.Errorf("%w\nRestored the previous checkout", err)
		}
		return err
	}
	if err := transaction.cleanup(); err != nil {
		m.out.plainError(fmt.Errorf("checkout upgrade completed. Rerun the installer after restoring write access to clean up its files: %w", err))
	}
	return nil
}

func checkoutFileExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, linkErr := os.Lstat(path); errors.Is(linkErr, fs.ErrNotExist) {
			return false, nil
		}
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s must be a regular file", path)
	}
	return true, nil
}

func (m *checkoutMigration) plan(dir, pin string) ([]checkoutUpdate, error) {
	access, convertEnvironment, err := m.prepareAccess(dir)
	if err != nil {
		return nil, err
	}
	retire, err := legacyCheckoutPaths(dir)
	if err != nil {
		return nil, err
	}
	if len(retire) != 0 {
		m.out.plain("Finish or abandon runs started before v0.4.0 before migrating. The shared release cannot resume them.")
	}

	var updates []checkoutUpdate
	add := func(path string, stage func(string) error) {
		updates = append(updates, checkoutUpdate{path, stage})
		m.paths = append(m.paths, path)
	}
	for _, kind := range []string{"spec", "ticket"} {
		name := "config/" + kind + ".md"
		target := ".sxf/" + name
		exists, err := checkoutFileExists(filepath.Join(dir, target))
		if err != nil {
			return nil, err
		}
		if !exists {
			add(target, func(path string) error { return installAsset(name, path, 0o644) })
		}
	}

	skills, err := assets.Files.ReadDir("skills")
	if err != nil {
		return nil, err
	}
	for _, entry := range skills {
		name := entry.Name()
		source, err := fs.Sub(assets.Files, "skills/"+name)
		if err != nil {
			return nil, err
		}
		dest := ".agents/skills/" + name
		link := ".claude/skills/" + name
		for _, relative := range []string{dest, link} {
			path := filepath.Join(dir, relative)
			if err := checkRemovableSkill(path); err != nil {
				return nil, err
			}
		}
		add(dest, func(path string) error { return os.CopyFS(path, source) })
		add(link, func(path string) error { return os.Symlink("../../.agents/skills/"+name, path) })
	}
	const ignore = ".sxf/.gitignore"
	rules, err := checkoutIgnoreRules(filepath.Join(dir, ignore))
	if err != nil {
		return nil, err
	}
	add(ignore, func(path string) error { return os.WriteFile(path, rules, 0o644) })
	if access != nil {
		add(sharedAccessPath, func(path string) error { return os.WriteFile(path, access, 0o644) })
	}
	if convertEnvironment {
		add(legacyEnvPath, nil)
		m.notices = append(m.notices, "Converted "+legacyEnvPath+" to "+sharedAccessPath+".")
	}
	for _, path := range retire {
		add(path, nil)
		if path == "sxf" {
			m.notices = append(m.notices, "Removed legacy launcher sxf.")
		} else {
			m.notices = append(m.notices, "Removed checkout-local executable "+path+".")
		}
	}
	add(checkoutPinPath, func(path string) error { return os.WriteFile(path, []byte(pin+"\n"), 0o644) })
	return updates, nil
}

func checkoutIgnoreRules(path string) ([]byte, error) {
	required, err := assets.Files.ReadFile("ignore")
	if err != nil {
		return nil, err
	}
	exists, err := checkoutFileExists(path)
	if err != nil || !exists {
		return required, err
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	rules := string(current)
	existing := strings.Split(strings.ReplaceAll(rules, "\r\n", "\n"), "\n")
	for rule := range strings.Lines(string(required)) {
		if slices.Contains(existing, strings.TrimSpace(rule)) {
			continue
		}
		if rules != "" && !strings.HasSuffix(rules, "\n") {
			rules += "\n"
		}
		rules += rule
	}
	return []byte(rules), nil
}

func checkRemovableSkill(path string) error {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return filepath.WalkDir(path, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err == nil && info.Mode().Perm()&0o222 == 0 {
			return fmt.Errorf("cannot replace read-only skill directory %s", path)
		}
		return err
	})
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

const (
	sharedAccessPath = ".sxf/config/access"
	legacyEnvPath    = ".sxf/config/env.md"
)

func (m *checkoutMigration) prepareAccess(dir string) ([]byte, bool, error) {
	access := filepath.Join(dir, sharedAccessPath)
	legacy := filepath.Join(dir, legacyEnvPath)
	exists, err := checkoutFileExists(access)
	if err != nil {
		return nil, false, err
	}
	if exists {
		if _, err := os.Lstat(legacy); err == nil {
			m.keptEnvironment = legacy
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, false, err
		}
		return nil, false, nil
	}
	exists, err = checkoutFileExists(legacy)
	if err != nil {
		return nil, false, err
	}
	if !exists {
		content, err := assets.Files.ReadFile("config/access")
		return content, false, err
	}
	source, err := os.ReadFile(legacy)
	if err != nil {
		return nil, false, err
	}
	names, err := readEnvConfig(legacy)
	if err != nil {
		return nil, false, fmt.Errorf("edit %s to list one variable name per line: %w", legacyEnvPath, err)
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
	return []byte(content.String()), true, nil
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
	for line := range strings.SplitSeq(script, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if name, value, ok := strings.Cut(line, "="); ok && envName.MatchString(name) {
			bindings[name] = legacyProgram.MatchString(value)
		}
		if legacyDirect.MatchString(line) {
			return true
		}
		if forward := legacyForward.FindStringSubmatch(line); forward != nil && bindings[forward[1]+forward[2]] {
			return true
		}
	}
	return false
}
