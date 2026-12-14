package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
		if fixture == "ignore" {
			data = append(data, []byte("# Project files\nprivate/")...)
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
	gitTest(t, repo, "check-ignore", ".sxf/private/settings")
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
		{name: "conditional launcher", launcher: "conditional-launcher", binary: true, wantRetire: []string{"sxf", ".sxf/bin/sxf"}},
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
			backups, err := filepath.Glob(filepath.Join(installer.repo, ".git/sxf-install.*"))
			if err != nil || len(backups) != 1 || filepath.Base(backups[0]) != "sxf-install.lock" {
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

func TestProjectUpgradeRetriesInvalidLegacySetting(t *testing.T) {
	installer := newProjectInstaller(t)
	repo := installer.repo
	putLegacyLauncher(t, repo, "version-checking-launcher")
	put(t, filepath.Join(repo, ".sxf/bin/sxf"), "#!/bin/sh\necho 0.3.0\n", 0o755)
	put(t, filepath.Join(repo, ".agents/skills/sxf-pr/SKILL.md"), "previous instructions\n", 0o644)
	const env = ".sxf/config/env.md"
	put(t, filepath.Join(repo, env), "TEAM_TOKEN=value\n", 0o644)
	cmd := exec.CommandContext(t.Context(), installer.shared, "install", "--upgrade", "--no-input")
	cmd.Dir, cmd.Env = repo, installer.env
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), env) || !strings.Contains(string(out), "one variable name per line") {
		t.Fatalf("invalid legacy setting: %s %v", out, err)
	}
	old := exec.Command(filepath.Join(repo, "sxf"), "--version")
	if out, err := old.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "0.3.0" {
		t.Fatalf("legacy command after failed preflight: %s %v", out, err)
	}
	put(t, filepath.Join(repo, env), "TEAM_TOKEN\nTEAM_TOKEN\n", 0o644)
	installer.install(t, "--upgrade", "--no-input")
	if got, err := os.ReadFile(filepath.Join(repo, ".sxf/config/access")); err != nil || strings.Count(string(got), "TEAM_TOKEN") != 1 {
		t.Fatalf("recovered access: %q %v", got, err)
	}
}

func TestProjectUpgradeRollsBackFailedLegacyRetirement(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to constrain rename")
	}
	installer := newProjectInstaller(t)
	repo := installer.repo
	launcher := filepath.Join(repo, "sxf")
	putLegacyLauncher(t, repo, "version-checking-launcher")
	put(t, filepath.Join(repo, legacyBinaryPath), "#!/bin/sh\necho 0.3.0\n", 0o755)
	const skill = ".agents/skills/sxf-pr/SKILL.md"
	put(t, filepath.Join(repo, skill), "legacy instructions\n", 0o644)
	put(t, filepath.Join(repo, ".sxf/config/env.md"), "TEAM_TOKEN\n", 0o644)
	bin := filepath.Join(repo, ".sxf/bin")
	if err := os.Chmod(bin, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bin, 0o755) })

	cmd := exec.CommandContext(t.Context(), installer.shared, "install", "--upgrade", "--no-input")
	cmd.Dir, cmd.Env = repo, installer.env
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), legacyBinaryPath) || !strings.Contains(string(out), "Restored the previous checkout") {
		t.Fatalf("failed retirement: %s %v", out, err)
	}
	if got, err := os.ReadFile(filepath.Join(repo, skill)); err != nil || string(got) != "legacy instructions\n" {
		t.Fatalf("old skill: %q %v", got, err)
	}
	if out, err := exec.Command(launcher, "--version").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "0.3.0" {
		t.Fatalf("restored launcher: %s %v", out, err)
	}

	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	installer.install(t, "--upgrade", "--no-input")
	for _, path := range []string{"sxf", legacyBinaryPath, ".sxf/config/env.md"} {
		if _, err := os.Lstat(filepath.Join(repo, path)); !os.IsNotExist(err) {
			t.Fatalf("retired %s: %v", path, err)
		}
	}
}

func TestProjectUpgradeRollsBackFailedHarnessReplacement(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to constrain rename")
	}
	installer := newProjectInstaller(t)
	pin := filepath.Join(installer.repo, ".sxf/version")
	old := buildProjectRelease(t, installer.home, "v0.4.0")
	put(t, pin, "v0.4.0\n", 0o644)
	const skill = "skills/sxf-code-review/SKILL.md"
	put(t, filepath.Join(installer.repo, ".agents", skill), "old instructions\n", 0o644)
	harness := filepath.Join(installer.repo, ".claude/skills")
	if err := os.MkdirAll(harness, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(harness, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(harness, 0o755) })

	cmd := exec.CommandContext(t.Context(), installer.shared, "install", "--upgrade", "--no-input")
	cmd.Dir, cmd.Env = installer.repo, installer.env
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), ".claude/skills/") || !strings.Contains(string(out), "Restored the previous checkout") {
		t.Fatalf("failed replacement: %s %v", out, err)
	}
	if got, err := os.ReadFile(filepath.Join(installer.repo, ".agents", skill)); err != nil || string(got) != "old instructions\n" {
		t.Fatalf("previous instructions: %q %v", got, err)
	}
	for _, program := range []string{installer.shared, old} {
		cmd := exec.CommandContext(t.Context(), program, "--version")
		cmd.Dir, cmd.Env = installer.repo, installer.env
		if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "v0.4.0" {
			t.Fatalf("selected version after rollback: %s %v", out, err)
		}
	}

	if err := os.Chmod(harness, 0o755); err != nil {
		t.Fatal(err)
	}
	installer.install(t, "--upgrade", "--no-input")
	if data, err := os.ReadFile(pin); err != nil || string(data) != "v1.0.0\n" {
		t.Fatalf("updated pin: %q %v", data, err)
	}
	if link, err := os.Readlink(filepath.Join(harness, "sxf-code-review")); err != nil || link != "../../.agents/skills/sxf-code-review" {
		t.Fatalf("updated harness link: %q %v", link, err)
	}
}

func interruptUpgrade(t *testing.T, r *resumeCLI, skill string) {
	t.Helper()
	for range 5 {
		put(t, skill, "old instructions\n", 0o644)
		before, err := os.Stat(skill)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		cmd := r.command(r.root, r.newer, "install", "--upgrade", "--no-input")
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		if err := cmd.Start(); err != nil {
			cancel()
			t.Fatal(err)
		}
		for ctx.Err() == nil {
			if current, err := os.Stat(skill); err != nil || !os.SameFile(before, current) {
				break
			}
		}
		_ = cmd.Process.Kill()
		err = cmd.Wait()
		cancel()
		if out, check := r.invoke(r.root, r.newer, "--version"); check != nil && strings.Contains(out, "interrupted") {
			return
		}
		if _, statErr := os.Stat(filepath.Join(r.root, ".sxf/version")); statErr != nil {
			t.Fatalf("upgrade stopped before replacing the skill: %v %s", err, &output)
		}
		if err := os.Remove(filepath.Join(r.root, ".sxf/version")); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("upgrade completed before interruption on every attempt")
}

func interruptedCheckout(t *testing.T) *resumeCLI {
	t.Helper()
	r := newResumeCLIWithReleases(t, buildUpgradeResumeReleases(t), historicalResumeRelease, upgradedResumeRelease)
	r.extra = []string{"SXF_TEST_LATEST_RELEASE=" + upgradedResumeRelease}
	for _, tool := range []string{"claude", "codex"} {
		put(t, filepath.Join(r.bin, tool), "#!/bin/sh\nexit 1\n", 0o755)
	}
	const skill = ".agents/skills/sxf-code-review/SKILL.md"
	if err := os.Remove(filepath.Join(r.root, ".sxf/version")); err != nil {
		t.Fatal(err)
	}
	interruptUpgrade(t, r, filepath.Join(r.root, skill))
	return r
}

func TestPublishedInstallerRecoversInterruptedCheckoutWithMissingPin(t *testing.T) {
	r := interruptedCheckout(t)
	const skill = ".agents/skills/sxf-code-review/SKILL.md"
	noGit := exec.CommandContext(t.Context(), r.newer, "--version")
	noGit.Dir, noGit.Env = r.root, []string{"HOME=" + r.home, "PATH=" + t.TempDir()}
	if out, err := noGit.CombinedOutput(); err == nil || !strings.Contains(string(out), "interrupted") {
		t.Fatalf("expected pending recovery to block startup even without git: %s %v", out, err)
	}
	if out, err := r.invoke(r.root, r.newer, "--version"); err == nil || !strings.Contains(out, "interrupted") {
		t.Fatalf("incomplete checkout appeared usable: %q %v", out, err)
	}
	status := gitTest(t, r.root, "status", "--porcelain", "--untracked-files=all")
	if strings.Contains(status, "sxf-install") || strings.Contains(status, "manifest") {
		t.Fatalf("Git exposed recovery data during migration:\n%s", status)
	}
	script, err := filepath.Abs("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		skills := filepath.Join(r.root, ".agents/skills")
		if err := os.Chmod(skills, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(skills, 0o755) })
		if out, err := r.invoke(r.root, "sh", script, "--no-input"); err == nil || !strings.Contains(out, "Keep ") ||
			!strings.Contains(out, "rerun the published installer") {
			t.Fatalf("blocked recovery: %q %v", out, err)
		}
		if err := os.Chmod(skills, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := r.invoke(r.root, "sh", script, "--no-input"); err != nil || !strings.Contains(out, "Restored the previous checkout after an interrupted migration") {
		t.Fatalf("installer recovery: %q %v", out, err)
	}
	shared := filepath.Join(r.home, ".local/bin/sxf")
	if out, err := r.invoke(r.root, shared, "--version"); err != nil || strings.TrimSpace(out) != upgradedResumeRelease {
		t.Fatalf("selected version after retry: %q %v", out, err)
	}
	want, err := os.ReadFile("../../assets/skills/sxf-code-review/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(r.root, skill)); err != nil || string(data) != string(want) {
		t.Fatalf("instructions after recovery: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(r.root, ".sxf/config/ticket.md")); err != nil || string(data) != originalWorkflow {
		t.Fatalf("workflow after recovery: %q %v", data, err)
	}
	for _, path := range []string{filepath.Join(r.root, ".git/sxf-install.pending"), filepath.Join(r.root, ".git/sxf-install.cleanup")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("recovery files remain in %s: %v", path, err)
		}
	}
}

func TestProjectInstallSerializesPinnedRepairAndUpgrade(t *testing.T) {
	installer := newProjectInstaller(t)
	buildProjectRelease(t, installer.home, "v0.4.0")
	put(t, filepath.Join(installer.repo, ".sxf/version"), "v0.4.0\n", 0o644)
	control, tools := t.TempDir(), t.TempDir()
	put(t, filepath.Join(tools, "gh"), "#!/bin/sh\n"+`
if [ "$1 $2" = 'auth status' ]; then
	touch "$CONTROL/ready"
	while [ ! -e "$CONTROL/continue" ]; do sleep 0.02; done
fi
`, 0o755)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	repair := exec.CommandContext(ctx, installer.shared, "install", "--no-input")
	repair.Dir, repair.Env = installer.repo, append(installer.env, "CONTROL="+control)
	for _, env := range installer.env {
		if path, ok := strings.CutPrefix(env, "PATH="); ok {
			repair.Env = append(repair.Env, "PATH="+tools+":"+path)
		}
	}
	var output bytes.Buffer
	repair.Stdout, repair.Stderr = &output, &output
	if err := repair.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- repair.Wait() }()
	continueRepair := filepath.Join(control, "continue")
	t.Cleanup(func() { _ = os.WriteFile(continueRepair, nil, 0o600) })

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(filepath.Join(control, "ready")); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("repair exited before preflight: %v\n%s", err, &output)
		case <-ctx.Done():
			t.Fatal("timed out waiting for the pinned repair")
		case <-ticker.C:
		}
	}
	upgrade := exec.CommandContext(ctx, installer.shared, "install", "--upgrade", "--no-input")
	upgrade.Dir, upgrade.Env = installer.repo, installer.env
	if out, err := upgrade.CombinedOutput(); err == nil || !strings.Contains(string(out), "another installer is migrating this checkout") {
		t.Fatalf("concurrent upgrade: %q %v", out, err)
	}

	put(t, continueRepair, "", 0o600)
	if err := <-done; err != nil {
		t.Fatalf("pinned repair: %v\n%s", err, &output)
	}
	installer.install(t, "--upgrade", "--no-input")
	if got, err := os.ReadFile(filepath.Join(installer.repo, ".sxf/version")); err != nil || string(got) != "v1.0.0\n" {
		t.Fatalf("pin after retry: %q %v", got, err)
	}
}

func TestProjectInstallPreservesUnrelatedUpgradeDirectories(t *testing.T) {
	installer := newProjectInstaller(t)
	for _, name := range []string{"upgrade-pending", "upgrade-cleanup"} {
		put(t, filepath.Join(installer.repo, ".sxf", name, "project-file"), name, 0o644)
	}
	installer.install(t, "--upgrade", "--no-input")
	for _, name := range []string{"upgrade-pending", "upgrade-cleanup"} {
		got, err := os.ReadFile(filepath.Join(installer.repo, ".sxf", name, "project-file"))
		if err != nil || string(got) != name {
			t.Fatalf("unrelated file in %s: %q %v", name, got, err)
		}
	}
}

func TestProjectInstallRejectsUnsafeRecoveryPaths(t *testing.T) {
	r := interruptedCheckout(t)
	repo := r.root
	outside := t.TempDir()
	put(t, filepath.Join(outside, "sxf-pr/SKILL.md"), "outside the checkout\n", 0o644)
	put(t, filepath.Join(repo, ".agents/skills/custom/SKILL.md"), "project instructions\n", 0o644)
	manifest := filepath.Join(repo, ".git/sxf-install.pending/manifest")
	original, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	assertRefused := func(want string) {
		t.Helper()
		if out, err := r.invoke(repo, r.newer, "install", "--upgrade", "--no-input"); err == nil || !strings.Contains(out, want) {
			t.Fatalf("expected recovery to refuse %q: %q %v", want, out, err)
		}
	}
	put(t, manifest, strings.Replace(string(original), ".agents/skills/sxf-pr", ".agents/skills/custom", 1), 0o600)
	assertRefused("invalid recovery path")
	put(t, manifest, string(original), 0o600)
	skills := filepath.Join(repo, ".agents/skills")
	if err := os.Rename(skills, filepath.Join(repo, ".agents/project-skills")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, skills); err != nil {
		t.Fatal(err)
	}
	assertRefused(".agents/skills must be a directory")
	for _, check := range []struct{ path, want string }{
		{filepath.Join(repo, ".agents/project-skills/custom/SKILL.md"), "project instructions\n"},
		{filepath.Join(outside, "sxf-pr/SKILL.md"), "outside the checkout\n"},
	} {
		if data, err := os.ReadFile(check.path); err != nil || string(data) != check.want {
			t.Errorf("recovery changed %s: %q %v", check.path, data, err)
		}
	}
}

func TestUpgradeRejectsUnusableWorkflowFile(t *testing.T) {
	installer := newProjectInstaller(t)
	pin := filepath.Join(installer.repo, ".sxf/version")
	put(t, pin, "v0.4.0\n", 0o644)
	workflow := filepath.Join(installer.repo, ".sxf/config/ticket.md")
	if err := os.MkdirAll(workflow, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), installer.shared, "install", "--upgrade", "--no-input")
	cmd.Dir, cmd.Env = installer.repo, installer.env
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), workflow) || !strings.Contains(string(out), "rerun") {
		t.Fatalf("unusable workflow: %s %v", out, err)
	}
	if got, err := os.ReadFile(pin); err != nil || string(got) != "v0.4.0\n" {
		t.Fatalf("previous pin: %q %v", got, err)
	}
	if err := os.Remove(workflow); err != nil {
		t.Fatal(err)
	}
	installer.install(t, "--upgrade", "--no-input")
}

func TestUpgradeWithSeparateGitFilesystem(t *testing.T) {
	metadata, err := os.MkdirTemp("/dev/shm", "sxf-git-")
	if err != nil {
		t.Skipf("separate writable filesystem unavailable: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(metadata) })
	installer := newProjectInstaller(t)
	installer.repo = t.TempDir()
	gitTest(t, installer.repo, "init", "--separate-git-dir="+filepath.Join(metadata, "git"))
	gitTest(t, installer.repo, "remote", "add", "origin", "https://github.com/example/project")
	putLegacyLauncher(t, installer.repo, "stock-launcher")
	put(t, filepath.Join(installer.repo, ".sxf/bin/sxf"), "old", 0o755)
	installer.install(t, "--upgrade", "--no-input")
	if data, err := os.ReadFile(filepath.Join(installer.repo, ".sxf/version")); err != nil || string(data) != "v1.0.0\n" {
		t.Fatalf("upgraded pin: %q %v", data, err)
	}
	if matches, err := filepath.Glob(filepath.Join(installer.repo, ".sxf-install-*")); err != nil || len(matches) != 0 {
		t.Fatalf("unexpected upgrade leftovers: %v %v", matches, err)
	}
}
