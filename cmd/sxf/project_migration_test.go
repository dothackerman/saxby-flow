package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func putLegacyLauncher(t *testing.T, repo, fixture string) {
	t.Helper()
	launcher, err := os.ReadFile(filepath.Join("testdata/install/v0.3.0", fixture))
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(repo, "sxf"), string(launcher), 0o755)
}

func TestProjectInstallRetiresVersionCheckingLauncher(t *testing.T) {
	installer := newProjectInstaller(t)
	putLegacyLauncher(t, installer.repo, "version-checking-launcher")
	put(t, filepath.Join(installer.repo, ".sxf/bin/sxf"), "#!/bin/sh\necho 0.3.0\n", 0o755)
	old := exec.Command(filepath.Join(installer.repo, "sxf"), "--version")
	if out, err := old.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "0.3.0" {
		t.Fatalf("historical launcher: %s %v", out, err)
	}

	installer.install(t, "--upgrade", "--no-input")
	for _, path := range []string{"sxf", ".sxf/bin/sxf"} {
		if _, err := os.Lstat(filepath.Join(installer.repo, path)); !os.IsNotExist(err) {
			t.Errorf("retired %s: %v", path, err)
		}
	}
}

func TestProjectInstallPublishesLegacyMigration(t *testing.T) {
	installer := newProjectInstaller(t)
	repo := installer.repo
	putLegacyLauncher(t, repo, "stock-launcher")
	put(t, filepath.Join(repo, ".sxf/bin/sxf"), "#!/bin/sh\necho 0.3.0\n", 0o755)
	for path, fixture := range map[string]string{".sxf/.gitignore": "ignore", ".sxf/config/env.md": "env.md"} {
		data, err := os.ReadFile(filepath.Join("testdata/install/v0.3.0", fixture))
		if err != nil {
			t.Fatal(err)
		}
		if fixture == "env.md" {
			data = append(data, []byte("GOPRIVATE\nGOPRIVATE\n")...)
		}
		put(t, filepath.Join(repo, path), string(data), 0o644)
	}

	const shippedSkill = "skills/sxf-pr/SKILL.md"
	put(t, filepath.Join(repo, ".agents", shippedSkill), "local edits to shipped instructions\n", 0o644)
	put(t, filepath.Join(repo, ".agents/skills/sxf-pr/obsolete.md"), "obsolete instructions\n", 0o644)
	put(t, filepath.Join(repo, ".claude", shippedSkill), "old harness copy\n", 0o644)
	kept := map[string]string{
		".sxf/config/spec.md":                   "## custom-review\nskill: custom-review\nlead: opus:high\nreviewer: sonnet:medium\n",
		".sxf/config/project.ini":               "project-specific setting\n",
		".sxf/config/ticket.md":                 "## custom-review\nskill: custom-review\nlead: opus:medium\n",
		".agents/skills/custom-review/SKILL.md": "review project settings\n",
		".claude/skills/independent/SKILL.md":   "harness-specific skill\n",
	}
	for path, content := range kept {
		put(t, filepath.Join(repo, path), content, 0o644)
	}
	gitTest(t, repo, "add", ".")
	gitTest(t, repo, "commit", "-qm", "v0.3.0 checkout")
	const localAccess = ".sxf/config/access.local"
	put(t, filepath.Join(repo, localAccess), "[variables]\nLOCAL_ONLY\n[declined]\ngo\n", 0o644)

	out := installer.install(t)
	for _, want := range []string{
		"before v0.4.0", "Finish or abandon", "shared sxf command",
		"v1.0.0", "shipped skills", "harness links", "overwritten",
		"Converted .sxf/config/env.md to .sxf/config/access",
		"Removed legacy launcher sxf", "Removed checkout-local executable .sxf/bin/sxf",
		"D sxf", "D .sxf/config/env.md", "?? .sxf/version", "git add", "git push",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in setup output:\n%s", want, out)
		}
	}
	if strings.Contains(out, localAccess) || strings.Contains(out, "custom-review") {
		t.Errorf("unrelated settings in publish instructions:\n%s", out)
	}

	kept[localAccess] = "[variables]\nLOCAL_ONLY\n[declined]\ngo\n"
	kept[".sxf/version"] = "v1.0.0\n"
	for path, want := range kept {
		got, err := os.ReadFile(filepath.Join(repo, path))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", path, got, err, want)
		}
	}
	access, err := os.ReadFile(filepath.Join(repo, ".sxf/config/access"))
	if err != nil || !strings.Contains(string(access), "# A name in this file passes") || !strings.HasSuffix(string(access), "[variables]\nGOPRIVATE\n") {
		t.Fatalf("converted access: %q, %v", access, err)
	}
	for _, path := range []string{"sxf", ".sxf/bin/sxf", ".sxf/config/env.md", ".agents/skills/sxf-pr/obsolete.md"} {
		if _, err := os.Lstat(filepath.Join(repo, path)); !os.IsNotExist(err) {
			t.Errorf("retired %s: %v", path, err)
		}
	}
	gitTest(t, repo, "check-ignore", localAccess)
	gitTest(t, repo, "add", "-A")
	gitTest(t, repo, "commit", "-qm", "Migrate Saxby Flow")
	remote := t.TempDir()
	gitTest(t, remote, "init", "--bare", "-q")
	gitTest(t, repo, "remote", "set-url", "origin", remote)
	gitTest(t, repo, "push", "-q", "origin", "HEAD:refs/heads/migrated")

	linked := filepath.Join(t.TempDir(), "linked")
	gitTest(t, repo, "fetch", "-q", "origin", "refs/heads/migrated")
	gitTest(t, repo, "worktree", "add", "-q", "--detach", linked, "FETCH_HEAD")
	if _, err := os.Lstat(filepath.Join(linked, localAccess)); !os.IsNotExist(err) {
		t.Errorf("local access was published: %v", err)
	}
	shipped, err := os.ReadFile(filepath.Join("../../assets", shippedSkill))
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{".agents", ".claude"} {
		if got, err := os.ReadFile(filepath.Join(linked, root, shippedSkill)); err != nil || string(got) != string(shipped) {
			t.Errorf("published %s skill differs from release: %v", root, err)
		}
	}
	if link, err := os.Readlink(filepath.Join(linked, ".claude/skills/sxf-pr")); err != nil || link != "../../.agents/skills/sxf-pr" {
		t.Errorf("published harness link = %q, %v", link, err)
	}

	newer := buildProjectRelease(t, installer.home, "v2.0.0")
	if err := os.Remove(installer.shared); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(newer, installer.shared); err != nil {
		t.Fatal(err)
	}

	for _, checkout := range []string{repo, linked} {
		current := installer
		current.repo = checkout
		if out := current.install(t); strings.Contains(out, "Converted") || strings.Contains(out, "Removed legacy") {
			t.Errorf("repeat setup reported a migration:\n%s", out)
		}
		cmd := exec.Command(installer.shared, "--version")
		cmd.Dir, cmd.Env = checkout, installer.env
		if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "v1.0.0" {
			t.Errorf("shared release from %s: %s %v", checkout, out, err)
		}
		if status := gitTest(t, checkout, "status", "--porcelain"); status != "" {
			t.Errorf("repeat setup changed %s:\n%s", checkout, status)
		}
	}
}

func TestProjectInstallPartialLegacyCheckout(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		launcher   string
		binary     bool
		wantRetire []string
	}{
		{name: "launcher only", launcher: "stock-launcher", wantRetire: []string{"sxf"}},
		{name: "executable only", binary: true, wantRetire: []string{".sxf/bin/sxf"}},
		{name: "unrelated command", launcher: "unrelated-command", binary: true, wantRetire: []string{".sxf/bin/sxf"}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			installer := newProjectInstaller(t)
			if scenario.launcher != "" {
				putLegacyLauncher(t, installer.repo, scenario.launcher)
				gitTest(t, installer.repo, "add", "sxf")
				gitTest(t, installer.repo, "commit", "-qm", scenario.name)
			}
			if scenario.binary {
				put(t, filepath.Join(installer.repo, ".sxf/bin/sxf"), "#!/bin/sh\necho 0.3.0\n", 0o755)
			}

			out := installer.install(t, "--upgrade", "--no-input")
			for _, path := range scenario.wantRetire {
				if _, err := os.Lstat(filepath.Join(installer.repo, path)); !os.IsNotExist(err) {
					t.Errorf("retired %s: %v", path, err)
				}
			}
			if scenario.launcher == "unrelated-command" {
				cmd := exec.Command(filepath.Join(installer.repo, "sxf"), "unrelated command\n")
				cmd.Dir, cmd.Env = installer.repo, installer.env
				if got, err := cmd.CombinedOutput(); err != nil || string(got) != "unrelated command\n" {
					t.Fatalf("unrelated command: %s %v", got, err)
				}
				if strings.Contains(out, "Removed legacy launcher") || strings.Contains(out, "D sxf") {
					t.Errorf("unrelated command in setup report:\n%s", out)
				}
			}
			backups, err := filepath.Glob(filepath.Join(installer.repo, ".sxf/upgrade-*"))
			if err != nil || len(backups) != 0 {
				t.Errorf("migration backups: %v %v", backups, err)
			}
		})
	}
}

func TestProjectInstallKeepsBothAccessFormats(t *testing.T) {
	installer := newProjectInstaller(t)
	settings := map[string]string{
		".sxf/config/access":       "[folders]\n~/repo-cache\n[variables]\nSHARED_NAME\n",
		".sxf/config/access.local": "[folders]\n~/machine-cache\n[variables]\nLOCAL_NAME\n",
		".sxf/config/env.md":       "this legacy syntax is intentionally ignored\n",
	}
	for path, data := range settings {
		put(t, filepath.Join(installer.repo, path), data, 0o644)
	}
	out := installer.install(t)
	if !strings.Contains(out, "access is used and env.md is not read") || strings.Contains(out, "Converted") {
		t.Errorf("setup did not report access precedence:\n%s", out)
	}
	for path, want := range settings {
		if got, err := os.ReadFile(filepath.Join(installer.repo, path)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", path, got, err, want)
		}
	}
}
