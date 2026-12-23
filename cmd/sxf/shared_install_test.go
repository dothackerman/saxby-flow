package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestResumeSelectsRecordedReleaseBeforeReadingWorkflow(t *testing.T) {
	home := realTempDir(t)
	bin := t.TempDir()
	root := filepath.Join(home, "project")
	socket := serveLegacyRunCLI(t, bin, root)
	put(t, filepath.Join(root, ".sxf/version"), "v2.0.0\n", 0o644)
	put(t, filepath.Join(root, ".sxf/config/ticket.md"), "invalid workflow\n", 0o644)
	put(t, filepath.Join(root, ".sxf/runs/ticket-7.json"), fmt.Sprintf(`{"schema":1,"checkout":%q,"kind":"ticket","issue":"7","branch":"issue-7","run_id":"0123456789abcdef0123456789abcdef","version":"v1.0.0","env_names":[],"writable_folders":[%q],"phase":{"Name":"implement","Skill":"sxf-implement","Lead":{"Name":"opus","Effort":"high"},"Roles":[]},"attempt":"0123456789abcdef0123456789abcdef","completed":false}`, root, root+"-worktrees/7"), 0o600)
	for _, v := range []string{"v1.0.0", "v2.0.0"} {
		program := filepath.Join(releaseData(home), "sxf/releases", v, "sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
		if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
			t.Fatal(err)
		}
		build := exec.Command("go", "build", "-buildvcs=false", "-ldflags=-X main.version="+v, "-o", program, ".")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build: %s %v", out, err)
		}
	}
	for _, args := range [][]string{{"ticket", "7", "--resume"}, {"ticket", "7", "--resume", "implement"}} {
		program := filepath.Join(releaseData(home), "sxf/releases/v2.0.0", "sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
		cmd := exec.Command(program, args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"),
			"PATH="+bin+":"+os.Getenv("PATH"), "SXF_TEST_HC_SOCKET="+socket)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "v1.0.0") || !strings.Contains(string(out), "v2.0.0") || !strings.Contains(string(out), "ticket.md") {
			t.Fatalf("%v: %s %v", args, out, err)
		}
	}
}

func TestResumeKeepsSupervisorLockDuringReleaseHandoff(t *testing.T) {
	home := realTempDir(t)
	bin := t.TempDir()
	root := filepath.Join(home, "project")
	socket := serveLegacyRunCLI(t, bin, root)
	put(t, filepath.Join(root, ".sxf/version"), "v2.0.0\n", 0o644)
	put(t, filepath.Join(root, ".sxf/runs/ticket-7.json"), fmt.Sprintf(`{"schema":1,"checkout":%q,"kind":"ticket","issue":"7","branch":"issue-7","run_id":"0123456789abcdef0123456789abcdef","version":"v1.0.0","env_names":[],"writable_folders":[%q],"phase":{"Name":"implement","Skill":"sxf-implement","Lead":{"Name":"opus","Effort":"high"},"Roles":[]},"attempt":"0123456789abcdef0123456789abcdef","completed":false}`, root, root+"-worktrees/7"), 0o600)
	name := "sxf_" + runtime.GOOS + "_" + runtime.GOARCH
	newer := filepath.Join(releaseData(home), "sxf/releases/v2.0.0", name)
	if err := os.MkdirAll(filepath.Dir(newer), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-ldflags=-X main.version=v2.0.0", "-o", newer, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	older := filepath.Join(releaseData(home), "sxf/releases/v1.0.0", name)
	put(t, older, "#!/bin/sh\nunset SXF_SUPERVISOR_LOCK_FD\nexec \"$NEWER\" ticket 7 --resume\n", 0o755)
	cmd := exec.Command(newer, "ticket", "7", "--resume")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"),
		"PATH="+bin+":"+os.Getenv("PATH"), "SXF_TEST_HC_SOCKET="+socket, "NEWER="+newer)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "locked") {
		t.Fatalf("competing supervisor during handoff: %s %v", out, err)
	}
}

func serveLegacyRunCLI(t *testing.T, bin, root string) string {
	t.Helper()
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t1", cwd: root + "-worktrees/7/issue-7", labels: map[string]string{
		"issue": "7", "phase": "implement", "lead": "true",
		"sxf-checkout": root, "sxf-kind": "ticket",
		"sxf-run": "0123456789abcdef0123456789abcdef", "sxf-attempt": "0123456789abcdef0123456789abcdef",
	}})
	return hc.serveCLI(t, bin)
}

func TestSharedInstallerUpgradesOnlyCurrentCheckout(t *testing.T) {
	home := filepath.Join(realTempDir(t), "home with spaces")
	bin, releases := t.TempDir(), t.TempDir()
	first, second := t.TempDir(), t.TempDir()
	for _, repo := range []string{first, second} {
		gitTest(t, repo, "init", "-q")
		gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	}
	for _, tool := range []string{"claude", "codex"} {
		put(t, filepath.Join(bin, tool), "#!/bin/sh\nexit 0\n", 0o755)
	}
	socket := newFakeHC(t).serveCLI(t, bin)
	for _, version := range []string{"v1.0.0", "v2.0.0"} {
		cmd := exec.Command("go", "build", "-buildvcs=false", "-ldflags=-X main.version="+version, "-o", filepath.Join(releases, version), ".")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build: %s %v", out, err)
		}
	}
	put(t, filepath.Join(bin, "gh"), `#!/bin/sh
if [ "$1 $2" = 'release view' ]; then echo "$RELEASE"; exit; fi
case "$1 $2" in 'auth status'|'repo view') exit 0 ;; esac
[ "$1 $2" = 'release download' ] || exit 1
version=$3
while [ "$#" -gt 0 ]; do
 case "$1" in -D) dir=$2; shift ;; esac
 shift
done
cp "$RELEASES/$version" "$dir/$RELEASE_BINARY"
(cd "$dir" && if command -v sha256sum >/dev/null; then sha256sum "$RELEASE_BINARY"; else shasum -a 256 "$RELEASE_BINARY"; fi > checksums.txt)
`, 0o755)
	put(t, filepath.Join(bin, "uv"), "#!/bin/sh\necho \"$HOME/.cache/uv\"\n", 0o755)
	put(t, filepath.Join(first, "uv.lock"), "", 0o644)
	gitTest(t, first, "add", "uv.lock")
	binary := "sxf_" + runtime.GOOS + "_" + runtime.GOARCH
	script, _ := filepath.Abs("../../install.sh")
	env := append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+bin+":"+os.Getenv("PATH"),
		"SXF_TEST_HC_SOCKET="+socket, "RELEASE_BINARY="+binary, "RELEASES="+releases)
	run := func(repo, version string, flags ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "sh", append([]string{script}, flags...)...)
		cmd.Dir = repo
		cmd.Env = append(append([]string{}, env...), "RELEASE="+version)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("install: %s %v", out, err)
		}
		return string(out)
	}
	assertFile := func(dir, path, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil || string(got) != want {
			t.Fatalf("%s in %s: %q %v, want %q", path, dir, got, err, want)
		}
	}
	const pin = ".sxf/version"
	const local = ".sxf/config/access.local"
	const shared = ".sxf/config/access"
	const workflow = ".sxf/config/spec.md"
	const shipped = "skills/sxf-pr/SKILL.md"
	putLegacyLauncher(t, first, "version-checking-launcher")
	put(t, filepath.Join(first, ".sxf/bin/sxf"), "#!/bin/sh\necho 0.3.0\n", 0o755)
	out := run(first, "v1.0.0", "--no-input")
	if !strings.Contains(out, "uv.lock") || strings.Contains(out, "[all/choose/none]") || !strings.Contains(out, "Removed legacy launcher sxf") {
		t.Fatalf("expected unattended uv preview and launcher removal: %s", out)
	}
	for _, path := range []string{"sxf", ".sxf/bin/sxf"} {
		if _, err := os.Lstat(filepath.Join(first, path)); !os.IsNotExist(err) {
			t.Errorf("published installer left %s: %v", path, err)
		}
	}
	assertFile(first, pin, "v1.0.0\n")
	if _, err := os.Stat(filepath.Join(first, local)); !os.IsNotExist(err) {
		t.Fatalf("unattended proposal recorded a choice: %v", err)
	}
	run(first, "v1.0.0", "--yes")
	run(second, "v1.0.0")
	assertFile(second, pin, "v1.0.0\n")
	const scope = "[folders]\n~/.cache/uv\n[declined]\nnpm\n"
	assertFile(first, local, "[folders]\n~/.cache/uv\n")
	put(t, filepath.Join(first, local), scope, 0o644)
	put(t, filepath.Join(first, "package-lock.json"), "{}", 0o644)
	gitTest(t, first, "add", "package-lock.json")
	put(t, filepath.Join(bin, "npm"), "#!/bin/sh\necho \"$HOME/.cache/npm\"\n", 0o755)
	const settings = "## implement\nskill: sxf-implement-spec\nlead: opus-5.5:medium\nmerger: sonnet-5.5:high\n"
	const access = "[variables]\nTEAM_TOKEN\n"
	put(t, filepath.Join(first, workflow), settings, 0o644)
	put(t, filepath.Join(first, shared), access, 0o644)
	put(t, filepath.Join(first, ".agents", shipped), "local edits", 0o644)
	put(t, filepath.Join(first, ".agents/skills/project/SKILL.md"), "project skill", 0o644)
	wantShipped, err := os.ReadFile(filepath.Join("../../assets", shipped))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if out := run(first, "v2.0.0"); strings.Contains(out, "uv.lock") || strings.Contains(out, "package-lock.json") || strings.Contains(out, "[all/choose/none]") {
			t.Fatalf("the installer asked again about saved choices: %s", out)
		}
		assertFile(first, pin, "v2.0.0\n")
		assertFile(second, pin, "v1.0.0\n")
		assertFile(first, workflow, settings)
		assertFile(first, local, scope)
		assertFile(first, shared, access)
		assertFile(first, ".agents/skills/project/SKILL.md", "project skill")
		for _, harness := range []string{".agents", ".claude"} {
			assertFile(first, filepath.Join(harness, shipped), string(wantShipped))
		}
	}
	sharedCommand := filepath.Join(home, ".local/bin/sxf")
	for _, tc := range []struct{ dir, want string }{
		{home, "v2.0.0"},
		{first, "v2.0.0"},
		{second, "v1.0.0"},
	} {
		cmd := exec.CommandContext(t.Context(), sharedCommand, "--version")
		cmd.Dir, cmd.Env = tc.dir, env
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != tc.want {
			t.Fatalf("sxf --version in %s: %q %v", tc.dir, out, err)
		}
	}
	repair := exec.CommandContext(t.Context(), sharedCommand, "install", "--no-input")
	repair.Dir, repair.Env = second, env
	if out, err := repair.CombinedOutput(); err != nil {
		t.Fatalf("pinned repair: %s %v", out, err)
	}
	assertFile(second, pin, "v1.0.0\n")
}

func TestHelpOutsideCheckout(t *testing.T) {
	cmd := exec.Command("go", "run", ".", "--help")
	cmd.Dir = "."
	cmd.Env = append(os.Environ(), "GOCACHE="+os.Getenv("GOCACHE"))
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "sxf install") {
		t.Fatalf("help: %s %v", out, err)
	}
}

func releaseData(home string) string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support")
	}
	return filepath.Join(home, "data")
}

func TestCheckoutSelectsNearestPinnedRelease(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "project")
	nested := filepath.Join(root, "nested")
	put(t, filepath.Join(root, ".sxf/version"), "v1.0.0\n", 0o644)
	put(t, filepath.Join(nested, ".sxf/version"), "v2.0.0\n", 0o644)
	gitTest(t, root, "init", "-q")
	gitTest(t, root, "add", ".sxf/version")
	gitTest(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-qm", "pin")
	linked := filepath.Join(home, "linked")
	gitTest(t, root, "worktree", "add", "-qb", "linked", linked)
	if err := os.Mkdir(filepath.Join(linked, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"v1.0.0", "v2.0.0"} {
		put(t, filepath.Join(releaseData(home), "sxf/releases", v, "sxf_"+runtime.GOOS+"_"+runtime.GOARCH), "#!/bin/sh\necho "+v+"\n", 0o755)
	}
	bin := filepath.Join(home, "sxf")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	for _, tc := range []struct{ dir, want string }{{root, "v1.0.0"}, {nested, "v2.0.0"}, {filepath.Join(linked, "subdir"), "v1.0.0"}} {
		cmd := exec.Command(bin, "--version")
		cmd.Dir = tc.dir
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"))
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != tc.want {
			t.Fatalf("%s: %s %v", tc.dir, out, err)
		}
	}
}

func TestSharedInstallerFailurePreservesDefaultAndReuse(t *testing.T) {
	home, bin, repo := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, filepath.Join(bin, "uname"), "#!/bin/sh\ncase $1 in -s) echo Linux;; -m) echo x86_64;; esac\n", 0o755)
	put(t, filepath.Join(bin, "gh"), `#!/bin/sh
if [ "$1 $2" = 'release view' ]; then echo "$RELEASE"; exit; fi
printf '%s\n' "$3" >> "$CALLS"
[ "$MODE" != unavailable ] || exit 1
while [ "$#" -gt 0 ]; do
 case "$1" in -D) dir=$2; shift ;; esac
 shift
done
cp "$REPO/$RELEASE" "$dir/sxf_linux_amd64"
(cd "$dir" && if command -v sha256sum >/dev/null; then sha256sum sxf_linux_amd64; else shasum -a 256 sxf_linux_amd64; fi > checksums.txt)
[ "$MODE" != corrupt ] || echo bad >> "$dir/sxf_linux_amd64"
`, 0o755)
	put(t, filepath.Join(repo, "v1"), "#!/bin/sh\necho one\n", 0o755)
	put(t, filepath.Join(repo, "v2"), "#!/bin/sh\necho two\n", 0o755)
	script, _ := filepath.Abs("../../install.sh")
	calls := filepath.Join(repo, "calls")
	run := func(version, mode string) (string, error) {
		t.Helper()
		cmd := exec.Command("sh", script, "--no-modify-path")
		cmd.Dir = home
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+bin+":"+os.Getenv("PATH"), "REPO="+repo, "CALLS="+calls, "RELEASE="+version, "MODE="+mode)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("v1", "valid"); err != nil {
		t.Fatalf("expected a successful initial install: %s %v", out, err)
	}
	assertDefault := func() {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), filepath.Join(home, ".local/bin/sxf"), "--version")
		cmd.Dir = home
		out, err := cmd.Output()
		if err != nil || string(out) != "one\n" {
			t.Fatalf("expected the previous default to print one: %s %v", string(out), err)
		}
	}
	if out, err := run("v2", "unavailable"); err == nil {
		t.Fatalf("expected unavailable release to fail: %s %v", out, err)
	}
	assertDefault()
	if out, err := run("v2", "corrupt"); err == nil || !strings.Contains(out, "checksum") {
		t.Fatalf("expected checksum failure: %s %v", out, err)
	}
	assertDefault()
	if out, err := run("v1", "unavailable"); err != nil || !strings.Contains(out, "already installed") {
		t.Fatalf("expected installed release reuse: %s %v", out, err)
	}
	records, err := os.ReadFile(calls)
	if err != nil || string(records) != "v1\nv2\nv2\n" {
		t.Fatalf("downloads: %q %v", records, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".bashrc")); !os.IsNotExist(err) {
		t.Fatalf("profile changed: %v", err)
	}
}

func TestSharedInstallerPipedWithTerminal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("script invocation requires Linux")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script unavailable")
	}
	home, bin := t.TempDir(), t.TempDir()
	put(t, filepath.Join(bin, "gh"), `#!/bin/sh
if [ "$1 $2" = 'release view' ]; then echo v1; exit; fi
while [ "$#" -gt 0 ]; do
 case "$1" in -D) dir=$2; shift ;; esac
 shift
done
printf '#!/bin/sh\necho v1\n' > "$dir/sxf_linux_amd64"
(cd "$dir" && if command -v sha256sum >/dev/null; then sha256sum sxf_linux_amd64; else shasum -a 256 sxf_linux_amd64; fi > checksums.txt)
`, 0o755)
	scriptPath, _ := filepath.Abs("../../install.sh")
	run := func(answer string, flags ...string) string {
		t.Helper()
		cmd := exec.Command("script", "-q", "-e", "-c", `cat "$INSTALLER" | sh -s -- `+strings.Join(flags, " "), "/dev/null")
		cmd.Dir = home
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+bin+":"+os.Getenv("PATH"), "SHELL=/bin/bash", "INSTALLER="+scriptPath)
		cmd.Stdin = strings.NewReader(answer + "\n")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(string(out), err)
		}
		return string(out)
	}
	for _, flag := range []string{"--yes", "--no-input"} {
		if out := run("y", flag); strings.Contains(out, "[y/N]") || !strings.Contains(out, "Add this to your shell profile") {
			t.Fatalf("%s should skip the profile question: %s", flag, out)
		}
	}
	if out := run("n"); !strings.Contains(out, "Add this to your shell profile") {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(home, ".bashrc")); !os.IsNotExist(err) {
		t.Fatalf("declined profile: %v", err)
	}
	run("y")
	if out := run("y"); strings.Contains(out, "[y/N]") || !strings.Contains(out, "use sxf in this shell") {
		t.Fatalf("PATH setup was already saved: %s", out)
	}
	profile, err := os.ReadFile(filepath.Join(home, ".bashrc"))
	if err != nil || strings.Count(string(profile), `export PATH="$HOME/.local/bin:$PATH"`) != 1 {
		t.Fatalf("profile: %q %v", profile, err)
	}
}

type projectInstaller struct {
	home, repo, program, shared string
	env                         []string
}

func newProjectInstaller(t *testing.T) projectInstaller {
	t.Helper()
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "config", "user.name", "Test")
	gitTest(t, repo, "config", "user.email", "test@example.org")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	for _, tool := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, tool), "#!/bin/sh\nexit 0\n", 0o755)
	}
	data := releaseData(home)
	if err := os.MkdirAll(filepath.Dir(data), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), data); err != nil {
		t.Fatal(err)
	}
	program := buildProjectRelease(t, home, "v1.0.0")
	shared := filepath.Join(home, ".local/bin/sxf")
	if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(program, shared); err != nil {
		t.Fatal(err)
	}
	return projectInstaller{
		home: home, repo: repo, program: program, shared: shared,
		env: append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH")),
	}
}

func buildProjectRelease(t *testing.T, home, version string) string {
	t.Helper()
	program := filepath.Join(releaseData(home), "sxf/releases", version, "sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-ldflags=-X main.version="+version, "-o", program, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %s %v", version, out, err)
	}
	return program
}

func (p projectInstaller) install(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), p.shared, append([]string{"install"}, args...)...)
	cmd.Dir = p.repo
	cmd.Env = p.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sxf install in %s: %v\n%s", p.repo, err, out)
	}
	return string(out)
}

func TestProjectInstallSpecWorkflow(t *testing.T) {
	installer := newProjectInstaller(t)
	config := filepath.Join(installer.repo, ".sxf/config/spec.md")
	const skill = "skills/sxf-implement-spec/SKILL.md"
	shipped, err := os.ReadFile(filepath.Join("../../assets", skill))
	if err != nil {
		t.Fatal(err)
	}
	checkSkill := func(t *testing.T) {
		t.Helper()
		for _, root := range []string{".agents", ".claude"} {
			path := filepath.Join(installer.repo, root, skill)
			if got, err := os.ReadFile(path); err != nil || string(got) != string(shipped) {
				t.Errorf("installed %s differs from assets/%s (read error %v)", path, skill, err)
			}
		}
	}

	installer.install(t)
	checkSkill(t)
	fresh, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(fresh), "\nskill: sxf-implement-spec\n") || strings.Contains(string(fresh), "\nmerger:") {
		t.Errorf("fresh %s = %q, want sxf-implement-spec without a merger role", config, fresh)
	}

	const customSpec = `## implement
skill: sxf-implement-spec
lead: opus-5.5:medium
implementer: sonnet-5.5:medium
merger: haiku-5.5:high
`
	put(t, config, customSpec, 0o644)
	put(t, filepath.Join(installer.repo, ".agents", skill), "previous release", 0o644)
	installer.install(t)
	checkSkill(t)
	if got, err := os.ReadFile(config); err != nil || string(got) != customSpec {
		t.Errorf("reinstalled %s = %q, %v, want %q", config, got, err, customSpec)
	}
}

func TestProjectInstallMigratesAndRepairs(t *testing.T) {
	installer := newProjectInstaller(t)
	repo := installer.repo
	putLegacyLauncher(t, repo, "stock-launcher")
	put(t, filepath.Join(repo, ".sxf/bin/sxf"), "legacy binary", 0o755)
	put(t, filepath.Join(repo, ".sxf/config/spec.md"), "project settings", 0o644)
	out := installer.install(t)
	installer.install(t)
	if !strings.Contains(out, "git add") || !strings.Contains(out, "git push") {
		t.Fatal(out)
	}
	for _, path := range []string{"sxf", ".sxf/bin/sxf"} {
		if _, err := os.Stat(filepath.Join(repo, path)); !os.IsNotExist(err) {
			t.Fatalf("legacy %s remains: %v", path, err)
		}
	}
	for path, want := range map[string]string{".sxf/version": "v1.0.0\n", ".sxf/config/spec.md": "project settings"} {
		got, err := os.ReadFile(filepath.Join(repo, path))
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", path, got, err)
		}
	}
	development := filepath.Join(installer.home, "development")
	if data, err := os.ReadFile(installer.program); err != nil {
		t.Fatal(err)
	} else {
		put(t, development, string(data), 0o755)
	}
	cmd := exec.Command(development, "install", "--upgrade")
	cmd.Dir = repo
	cmd.Env = installer.env
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("unpublished upgrade succeeded: %s", out)
	}
	if got, err := os.ReadFile(filepath.Join(repo, ".sxf/version")); err != nil || string(got) != "v1.0.0\n" {
		t.Fatalf("failed upgrade changed pin: %q %v", got, err)
	}
	newer := buildProjectRelease(t, installer.home, "v2.0.0")
	put(t, filepath.Join(repo, ".agents/skills/sxf-pr/obsolete"), "stale", 0o644)
	cmd = exec.Command(newer, "install", "--upgrade")
	cmd.Dir = repo
	cmd.Env = installer.env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("upgrade: %s %v", out, err)
	}
	if got, err := os.ReadFile(filepath.Join(repo, ".sxf/version")); err != nil || string(got) != "v2.0.0\n" {
		t.Fatalf("upgrade pin: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".agents/skills/sxf-pr/obsolete")); !os.IsNotExist(err) {
		t.Fatalf("skills not refreshed: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(repo, ".sxf/config/spec.md")); err != nil || string(got) != "project settings" {
		t.Fatalf("settings changed: %q %v", got, err)
	}
}

func TestFailedRepairKeepsProjectUsable(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	for _, tool := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, tool), "#!/bin/sh\nexit 1\n", 0o755)
	}
	bin := filepath.Join(home, "sxf")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	put(t, filepath.Join(repo, ".sxf/config/spec.md"), "settings", 0o644)
	for _, pin := range []string{"../invalid", "v99.0.0"} {
		put(t, filepath.Join(repo, ".sxf/version"), pin+"\n", 0o644)
		cmd := exec.Command(bin, "install")
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"))
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("install unexpectedly succeeded: %s", out)
		}
		got, err := os.ReadFile(filepath.Join(repo, ".sxf/version"))
		if err != nil || string(got) != pin+"\n" {
			t.Fatalf("pin changed: %q %v", got, err)
		}
		got, err = os.ReadFile(filepath.Join(repo, ".sxf/config/spec.md"))
		if err != nil || string(got) != "settings" {
			t.Fatalf("settings changed: %q %v", got, err)
		}
	}
}

func TestMissingPinnedReleaseIsVerified(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, filepath.Join(repo, ".sxf/version"), "v1.2.3\n", 0o644)
	put(t, filepath.Join(tools, "gh"), `#!/bin/sh
while [ "$#" -gt 0 ]; do
 case "$1" in -D) dir=$2; shift;; esac
 shift
done
printf '#!/bin/sh\necho selected\n' > "$dir/sxf_linux_amd64"
(cd "$dir" && sha256sum sxf_linux_amd64 > checksums.txt)
[ "$CORRUPT" != yes ] || echo broken >> "$dir/sxf_linux_amd64"
`, 0o755)
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture is for Linux amd64")
	}
	binary := filepath.Join(home, "sxf")
	cmd := exec.Command("go", "build", "-buildvcs=false", "-o", binary, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	invoke := func(corrupt string) (string, error) {
		t.Helper()
		cmd := exec.Command(binary, "--version")
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"), "CORRUPT="+corrupt)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := invoke("yes"); err == nil || !strings.Contains(out, "checksum") {
		t.Fatalf("corrupt download: %s %v", out, err)
	}
	if out, err := invoke("no"); err != nil || strings.TrimSpace(out) != "selected" {
		t.Fatalf("verified download: %s %v", out, err)
	}
}
