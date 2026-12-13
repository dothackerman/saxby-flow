package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dothackerman/saxby-flow/assets"
)

func checkRoot(ctx context.Context, dir string) error {
	top, err := command(ctx, dir, "git", "rev-parse", "--show-toplevel")
	root, e := filepath.EvalSymlinks(dir)
	if err != nil || e != nil || root != top {
		return errors.New("start in the root of a git repo (install git and run git init if needed)")
	}
	return nil
}

func originURL(ctx context.Context, dir string) (string, error) {
	remote, err := command(ctx, dir, "git", "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	if host, path, ok := strings.Cut(remote, ":"); ok && !strings.Contains(host, "/") && !strings.HasPrefix(path, "//") {
		remote = "ssh://" + host + "/" + path
	}
	rest, ok := strings.CutPrefix(remote, "ssh://")
	if !ok {
		return remote, nil
	}
	authority, path, _ := strings.Cut(rest, "/")
	user, hostPort := "", authority
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		user, hostPort = authority[:i+1], authority[i+1:]
	}
	host, port := hostPort, ""
	if !strings.HasPrefix(hostPort, "[") {
		if h, p, found := strings.Cut(hostPort, ":"); found {
			host, port = h, ":"+p
		}
	}
	if host == "" || strings.HasPrefix(host, "[") || strings.HasPrefix(host, "-") {
		return remote, nil
	}
	out, err := command(ctx, dir, "ssh", "-G", "--", user+host)
	if err != nil {
		return remote, nil
	}
	for line := range strings.SplitSeq(out, "\n") {
		if name, found := strings.CutPrefix(line, "hostname "); found && strings.TrimSpace(name) != "" {
			host = strings.TrimSpace(name)
			break
		}
	}
	if strings.EqualFold(host, "ssh.github.com") {
		host = "github.com"
	}
	return "ssh://" + user + host + port + "/" + path, nil
}

func install(ctx context.Context, dir string) error {
	var checks []error
	checks = append(checks, checkRoot(ctx, dir))
	if _, err := command(ctx, dir, "gh", "auth", "status"); err != nil {
		checks = append(checks, errors.New("install gh and sign in with gh auth login"))
	}
	remote, err := originURL(ctx, dir)
	if err == nil {
		_, err = command(ctx, dir, "gh", "repo", "view", remote, "--json", "nameWithOwner")
	}
	if err != nil {
		checks = append(checks, errors.New("set origin to a GitHub remote that your gh account can reach"))
	}
	for _, tool := range []string{"hc", "claude", "codex"} {
		if _, err := exec.LookPath(tool); err != nil {
			checks = append(checks, fmt.Errorf("install %s and put it on PATH", tool))
		}
	}
	if err := errors.Join(checks...); err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	return installProject(dir, executable)
}

func installFiles(dir, pin string) (result error) {
	for _, parent := range []string{".sxf", ".sxf/config", ".agents", ".agents/skills", ".claude", ".claude/skills"} {
		info, err := os.Lstat(filepath.Join(dir, parent))
		if err == nil && !info.IsDir() {
			return fmt.Errorf("%s must be a directory", parent)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	for _, parent := range []string{".sxf/config", ".agents/skills", ".claude/skills"} {
		if err := os.MkdirAll(filepath.Join(dir, parent), 0o755); err != nil {
			return err
		}
	}
	for _, kind := range []string{"spec", "ticket"} {
		name := "config/" + kind + ".md"
		path := filepath.Join(dir, ".sxf", name)
		if _, err := os.Lstat(path); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := installAsset(name, path, 0o644); err != nil {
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
	preserve := func(path string) error {
		original := filepath.Join(backup, fmt.Sprintf("%d-%s", len(changes), filepath.Base(path)))
		if err := os.Rename(path, original); errors.Is(err, fs.ErrNotExist) {
			original = ""
		} else if err != nil {
			return err
		}
		changes = append(changes, change{path, original})
		return nil
	}
	for _, entry := range skills {
		name := entry.Name()
		source, err := fs.Sub(assets.Files, "skills/"+name)
		if err != nil {
			return err
		}
		dest := filepath.Join(dir, ".agents/skills", name)
		link := filepath.Join(dir, ".claude/skills", name)
		if err := filepath.WalkDir(dest, func(path string, entry fs.DirEntry, err error) error {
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
		if err := os.CopyFS(dest, source); err != nil {
			return err
		}
		if err := preserve(link); err != nil {
			return err
		}
		if err := os.Symlink("../../.agents/skills/"+name, link); err != nil {
			return err
		}
	}
	ignore := filepath.Join(dir, ".sxf/.gitignore")
	if err := preserve(ignore); err != nil {
		return err
	}
	if err := installAsset("ignore", ignore, 0o644); err != nil {
		return err
	}
	if err := installAccess(dir, preserve); err != nil {
		return err
	}
	return replaceFile(filepath.Join(dir, ".sxf/version"), strings.NewReader(pin+"\n"), 0o644)
}

func installAccess(dir string, preserve func(string) error) error {
	access := filepath.Join(dir, ".sxf/config/access")
	if _, err := os.Lstat(access); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := preserve(access); err != nil {
		return err
	}
	legacy := filepath.Join(dir, ".sxf/config/env.md")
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
	return preserve(legacy)
}

func installAsset(name, path string, mode fs.FileMode) error {
	file, err := assets.Files.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	return replaceFile(path, file, mode)
}

func replaceFile(path string, source io.Reader, mode fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sxf-install-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = io.Copy(tmp, source)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func installProject(dir, executable string) error {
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
	if err := installFiles(dir, pin); err != nil {
		return err
	}
	launcher := filepath.Join(dir, "sxf")
	contents, err := os.ReadFile(launcher)
	if err == nil {
		old, e := assets.Files.ReadFile("launcher")
		if e != nil {
			return e
		}
		if string(contents) == string(old) {
			if e = os.Remove(launcher); e != nil {
				return e
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Remove(filepath.Join(dir, ".sxf/bin/sxf")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
