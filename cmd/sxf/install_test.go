package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dothackerman/saxby-flow/assets"
)

func put(t *testing.T, path, contents string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
}

func TestInstallPreflightWritesNothing(t *testing.T) {
	installer := newProjectInstaller(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), installer.shared, "install", "--no-input")
	cmd.Dir, cmd.Env = installer.repo, append(installer.env, "PATH="+bin)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected failed checks")
	}
	for _, want := range []string{"gh auth login", "remote", "hc", "claude", "codex", "pi"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %q: %s", want, out)
		}
	}
	entries, err := os.ReadDir(installer.repo)
	if err != nil || len(entries) != 1 || entries[0].Name() != ".git" {
		t.Fatalf("install wrote files: %v %v", entries, err)
	}
}

func TestInstallWithPiAsTheOnlyHarness(t *testing.T) {
	installer := newProjectInstaller(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"gh", "hc", "pi"} {
		put(t, filepath.Join(bin, tool), "#!/bin/sh\nexit 0\n", 0o755)
	}
	installer.env = append(installer.env, "PATH="+bin)
	installer.install(t, "--no-input")
	if _, err := os.Stat(filepath.Join(installer.repo, ".sxf/version")); err != nil {
		t.Fatal(err)
	}
}

func TestInstallConvertsLegacyEnvironment(t *testing.T) {
	installer := newProjectInstaller(t)
	dir := installer.repo
	legacy := filepath.Join(dir, ".sxf/config/env.md")
	put(t, legacy, "# Environment\n\n    A note about names.\nGOPRIVATE\nGOPRIVATE\n", 0o644)
	installer.install(t, "--no-input")
	access := filepath.Join(dir, ".sxf/config/access")
	content, err := os.ReadFile(access)
	if err != nil || !strings.Contains(string(content), "# A note about names.") {
		t.Fatalf("notes: %s %v", content, err)
	}
	if !strings.HasSuffix(string(content), "[variables]\nGOPRIVATE\n") {
		t.Fatalf("converted names: %s", content)
	}
	if _, err := os.Stat(legacy); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("legacy remains: %v", err)
	}
}

func TestInstallKeepsExistingAccessAndIgnoresLocalAccess(t *testing.T) {
	installer := newProjectInstaller(t)
	dir := installer.repo
	access := filepath.Join(dir, ".sxf/config/access")
	legacy := filepath.Join(dir, ".sxf/config/env.md")
	put(t, access, "[variables]\nKEPT\n", 0o644)
	put(t, legacy, "LEGACY\n", 0o644)
	installer.install(t, "--no-input")
	for path, want := range map[string]string{access: "[variables]\nKEPT\n", legacy: "LEGACY\n"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", path, got, err)
		}
	}
	gitTest(t, dir, "check-ignore", ".sxf/config/access.local")
}

func TestInstallAndReinstall(t *testing.T) {
	installer := newProjectInstaller(t)
	dir := installer.repo
	put(t, filepath.Join(dir, ".agents/skills/other/SKILL.md"), "user", 0o644)
	for i := range 2 {
		installer.install(t, "--no-input")
		if i == 0 {
			path := filepath.Join(dir, ".sxf/config/access")
			want, err := assets.Files.ReadFile("config/access")
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != string(want) {
				t.Fatalf("installed access: %q, %v", got, err)
			}
			put(t, path, "[variables]\nJAVA_HOME\n", 0o644)
			put(t, filepath.Join(dir, ".sxf/config/spec.md"), "custom", 0o644)
			put(t, filepath.Join(dir, ".agents/skills/sxf-pr/obsolete"), "old", 0o644)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, ".sxf/config/access")); err != nil || string(b) != "[variables]\nJAVA_HOME\n" {
		t.Fatalf("reinstalled access: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, ".sxf/config/spec.md")); err != nil || string(b) != "custom" {
		t.Fatalf("config: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agents/skills/sxf-pr/obsolete")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("obsolete file remains", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agents/skills/other/SKILL.md")); err != nil {
		t.Fatal(err)
	}
	err := fs.WalkDir(assets.Files, "skills", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		want, err := assets.Files.ReadFile(path)
		if err != nil {
			return err
		}
		for _, base := range []string{".agents", ".claude"} {
			got, err := os.ReadFile(filepath.Join(dir, base, path))
			if err != nil || string(got) != string(want) {
				t.Errorf("%s/%s differs: %v", base, path, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	link, err := os.Readlink(filepath.Join(dir, ".claude/skills/sxf-pr"))
	if err != nil || link != "../../.agents/skills/sxf-pr" {
		t.Fatal(link, err)
	}
}

func TestFailedSkillUpdateRestoresEarlierSkillsAndPin(t *testing.T) {
	installer := newProjectInstaller(t)
	dir := installer.repo
	pin := filepath.Join(dir, ".sxf/version")
	first := filepath.Join(dir, ".agents/skills/sxf-code-review/SKILL.md")
	last := filepath.Join(dir, ".agents/skills/sxf-pr")
	put(t, pin, "v1", 0o644)
	put(t, first, "original", 0o644)
	put(t, filepath.Join(last, "SKILL.md"), "locked", 0o644)
	if err := os.Chmod(last, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(last, 0o755) })
	cmd := exec.CommandContext(t.Context(), installer.shared, "install", "--upgrade", "--no-input")
	cmd.Dir, cmd.Env = dir, installer.env
	if err := cmd.Run(); err == nil {
		t.Fatal("installed over a read-only skill")
	}
	for path, want := range map[string]string{pin: "v1", first: "original"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v", path, data, err)
		}
	}
}

func TestFailedConversionKeepsPin(t *testing.T) {
	installer := newProjectInstaller(t)
	dir := installer.repo
	pin := filepath.Join(dir, ".sxf/version")
	put(t, pin, "v1\n", 0o644)
	put(t, filepath.Join(dir, ".sxf/config/env.md"), "INVALID=VALUE\n", 0o644)
	cmd := exec.CommandContext(t.Context(), installer.shared, "install", "--upgrade", "--no-input")
	cmd.Dir, cmd.Env = dir, installer.env
	if err := cmd.Run(); err == nil {
		t.Fatal("converted invalid name")
	}
	if data, err := os.ReadFile(pin); err != nil || string(data) != "v1\n" {
		t.Fatalf("pin: %q %v", data, err)
	}
}

func TestFailedPinUpdateRestoresSkills(t *testing.T) {
	installer := newProjectInstaller(t)
	dir := installer.repo
	legacy := filepath.Join(dir, ".sxf/config/env.md")
	put(t, legacy, "KEEP_ME\n", 0o644)
	old := filepath.Join(dir, ".agents/skills/sxf-pr/SKILL.md")
	put(t, old, "previous release", 0o644)
	if err := os.MkdirAll(filepath.Join(dir, ".sxf/version"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), installer.shared, "install", "--upgrade", "--no-input")
	cmd.Dir, cmd.Env = dir, installer.env
	if err := cmd.Run(); err == nil {
		t.Fatal("installed over an invalid pin")
	}
	if data, err := os.ReadFile(legacy); err != nil || string(data) != "KEEP_ME\n" {
		t.Fatalf("previous env.md: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".sxf/config/access")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("conversion survived failed upgrade: %v", err)
	}
	if data, err := os.ReadFile(old); err != nil || string(data) != "previous release" {
		t.Fatalf("previous skill = %q, %v", data, err)
	}
}

func TestOriginURL(t *testing.T) {
	bin := t.TempDir()
	put(t, filepath.Join(bin, "ssh"), `#!/bin/sh
[ "$1" = -G ] || exit 1
case "$3" in
 *over-443) printf 'user git\nhostname ssh.github.com\nport 443\n' ;;
 *) printf 'user git\nhostname github.com\nport 22\n' ;;
esac
`, 0o755)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	gitOnly := t.TempDir()
	if err := os.Symlink(realGit, filepath.Join(gitOnly, "git")); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, origin, want string
		noSSH              bool
	}{
		{"scp alias", "github-work:me/app.git", "ssh://github.com/me/app.git", false},
		{"scp alias with user", "git@github-work:me/app.git", "ssh://git@github.com/me/app.git", false},
		{"ssh url", "ssh://git@github-work/me/app.git", "ssh://git@github.com/me/app.git", false},
		{"ssh url with port", "ssh://git@github-work:2222/me/app.git", "ssh://git@github.com:2222/me/app.git", false},
		{"ssh over port 443", "git@over-443:me/app.git", "ssh://git@github.com/me/app.git", false},
		{"https", "https://github.com/me/app.git", "https://github.com/me/app.git", false},
		{"no ssh", "git@github-work:me/app.git", "ssh://git@github-work/me/app.git", true},
		{"no ssh url", "ssh://github-work/me/app.git", "ssh://github-work/me/app.git", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			gitTest(t, dir, "init", "-q")
			gitTest(t, dir, "remote", "add", "origin", tt.origin)
			path := gitOnly
			if !tt.noSSH {
				path = bin + ":" + gitOnly
			}
			t.Setenv("PATH", path)
			got, err := originURL(t.Context(), dir)
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}
