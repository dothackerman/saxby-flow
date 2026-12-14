package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

type devToolInstall struct {
	home, repo, tools, program string
}

func newDevToolInstall(t *testing.T) devToolInstall {
	t.Helper()
	home, repo, tools := realTempDir(t), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	for _, tool := range []string{"gh", "claude", "codex"} {
		put(t, filepath.Join(tools, tool), "#!/bin/sh\nexit 0\n", 0o755)
	}
	t.Setenv("SXF_TEST_HC_SOCKET", newFakeHC(t).serveCLI(t, tools))
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	return devToolInstall{home, repo, tools, program}
}

func (f devToolInstall) command(args ...string) *exec.Cmd {
	return f.cli("install", args...)
}

func (f devToolInstall) cli(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(f.program, append([]string{name}, args...)...)
	cmd.Dir = f.repo
	cmd.Env = append(os.Environ(), "HOME="+f.home, "XDG_DATA_HOME="+filepath.Join(f.home, "data"), "PATH="+f.tools+":"+os.Getenv("PATH"))
	return cmd
}

func (f devToolInstall) run(t *testing.T, args ...string) string {
	t.Helper()
	out, err := f.unattended("install", args...)
	if err != nil {
		t.Fatalf("install: %s: %v", out, err)
	}
	return out
}

func (f devToolInstall) unattended(name string, args ...string) (string, error) {
	cmd := f.cli(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestInstallSharedCache(t *testing.T) {
	f := newDevToolInstall(t)
	for _, marker := range []string{"uv.lock", "go.mod"} {
		put(t, filepath.Join(f.repo, marker), "", 0o644)
		gitTest(t, f.repo, "add", marker)
	}
	put(t, filepath.Join(f.tools, "uv"), `#!/bin/sh
echo "$HOME/shared"
`, 0o755)
	put(t, filepath.Join(f.tools, "go"), `#!/bin/sh
echo "$HOME/shared"
echo "$HOME/modules"
echo "$HOME/go"
`, 0o755)
	if out := f.run(t, "--yes"); strings.Count(out, "~/shared (will create)") != 1 || !strings.Contains(out, "uv (uv.lock), go (go.mod): ~/shared") {
		t.Fatalf("expected one proposal naming both tools: %s", out)
	}
	local := filepath.Join(f.repo, ".sxf/config/access.local")
	data, err := os.ReadFile(local)
	if err != nil || strings.Count(string(data), "~/shared\n") != 1 {
		t.Fatalf("shared cache: %s %v", data, err)
	}
	put(t, local, "[folders]\n~/shared/\n", 0o644)
	if out := f.run(t, "--yes"); strings.Contains(out, "~/shared") {
		t.Fatal(out)
	}
}

func TestInstallFindsNestedNPMCache(t *testing.T) {
	f := newDevToolInstall(t)
	put(t, filepath.Join(f.repo, "web/npm-shrinkwrap.json"), "{}", 0o644)
	gitTest(t, f.repo, "add", "web/npm-shrinkwrap.json")
	put(t, filepath.Join(f.tools, "npm"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/npm-cache\"\n", 0o755)
	f.run(t, "--yes")
	data, err := os.ReadFile(filepath.Join(f.repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "~/npm-cache/_cacache\n") || !strings.Contains(string(data), "~/npm-cache/_logs\n") {
		t.Fatalf("access.local: %s: %v", data, err)
	}
}

func TestInstallFindsDotnetCaches(t *testing.T) {
	f := newDevToolInstall(t)
	put(t, filepath.Join(f.repo, "web/custom.slnx"), "{}", 0o644)
	gitTest(t, f.repo, "add", "web/custom.slnx")
	put(t, filepath.Join(f.tools, "dotnet"), "#!/bin/sh\nprintf 'http-cache: %s/http\\nglobal-packages: %s/packages\\n' \"$HOME\" \"$HOME\"\n", 0o755)
	f.run(t, "--yes")
	data, err := os.ReadFile(filepath.Join(f.repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "~/http\n") || !strings.Contains(string(data), "~/packages\n") || !strings.Contains(string(data), "~/.dotnet/toolResolverCache\n") {
		t.Fatalf("access.local: %s: %v", data, err)
	}
}

func TestInstallFindsPnpmStore(t *testing.T) {
	f := newDevToolInstall(t)
	put(t, filepath.Join(f.repo, "web/pnpm-lock.yaml"), "{}", 0o644)
	gitTest(t, f.repo, "add", "web/pnpm-lock.yaml")
	put(t, filepath.Join(f.tools, "pnpm"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/pnpm-store\"\n", 0o755)
	f.run(t, "--yes")
	data, err := os.ReadFile(filepath.Join(f.repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "~/pnpm-store\n") {
		t.Fatalf("access.local: %s: %v", data, err)
	}
	if strings.Count(string(data), "~/pnpm-store\n") != 1 {
		t.Fatalf("duplicate folder: %s", data)
	}
}

func TestInstallFindsYarnCache(t *testing.T) {
	f := newDevToolInstall(t)
	put(t, filepath.Join(f.repo, "web/yarn.lock"), "{}", 0o644)
	gitTest(t, f.repo, "add", "web/yarn.lock")
	put(t, filepath.Join(f.tools, "yarn"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/yarn-cache\"\n", 0o755)
	f.run(t, "--yes")
	data, err := os.ReadFile(filepath.Join(f.repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "~/yarn-cache\n") {
		t.Fatalf("access.local: %s: %v", data, err)
	}
}

func TestInstallFindsGoCaches(t *testing.T) {
	f := newDevToolInstall(t)
	put(t, filepath.Join(f.repo, "nested/go.mod"), "module example.org/test\n", 0o644)
	gitTest(t, f.repo, "add", "nested/go.mod")
	put(t, filepath.Join(f.tools, "go"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/build\" \"$HOME/modules\" \"$HOME/gopath\"\n", 0o755)
	f.run(t, "--yes")
	data, err := os.ReadFile(filepath.Join(f.repo, ".sxf/config/access.local"))
	for _, want := range []string{"~/build\n", "~/modules\n", "~/gopath/pkg/sumdb\n"} {
		if err != nil || !strings.Contains(string(data), want) {
			t.Fatalf("access.local: %s: %v", data, err)
		}
	}
}

func TestInstallAcceptsTrackedUVCache(t *testing.T) {
	f := newDevToolInstall(t)
	put(t, filepath.Join(f.repo, "nested/uv.lock"), "lock", 0o644)
	gitTest(t, f.repo, "add", "nested/uv.lock")
	put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)
	out := f.run(t, "--yes")
	data, err := os.ReadFile(filepath.Join(f.repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "[folders]\n~/.cache/uv\n") {
		t.Fatalf("access.local: %q %v", data, err)
	}
	if !strings.Contains(out, "nested/uv.lock") || !strings.Contains(out, "access.local") {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".cache/uv")); err != nil {
		t.Fatal(err)
	}
}

func TestInstallUVProposalsAndExistingEntries(t *testing.T) {
	f := newDevToolInstall(t)
	repo, tools := f.repo, f.tools
	put(t, filepath.Join(tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)
	put(t, filepath.Join(repo, "ignored/uv.lock"), "", 0o644)
	put(t, filepath.Join(repo, ".gitignore"), "ignored/\n", 0o644)
	if out := f.run(t, "--yes"); strings.Contains(out, "ignored/uv.lock") {
		t.Fatal(out)
	}
	put(t, filepath.Join(repo, "uv.lock"), "", 0o644)
	gitTest(t, repo, "add", "uv.lock")
	local := filepath.Join(repo, ".sxf/config/access.local")
	original := "# keep\n[folders]\n~/other\n# comment\n[variables]\nNAME\n"
	put(t, local, original, 0o644)
	for _, args := range [][]string{nil, {"--no-input"}} {
		out := f.run(t, args...)
		if !strings.Contains(out, "uv.lock") || !strings.Contains(out, "sxf configure --yes") {
			t.Fatal(out)
		}
		data, _ := os.ReadFile(local)
		if string(data) != original {
			t.Fatal(string(data))
		}
	}
	out := f.run(t, "--yes")
	if !strings.Contains(out, "Created") {
		t.Fatal(out)
	}
	want := "# keep\n[folders]\n~/other\n# comment\n~/.cache/uv\n[variables]\nNAME\n"
	data, _ := os.ReadFile(local)
	if string(data) != want {
		t.Fatalf("got %q", data)
	}
	f.run(t, "--yes")
	data, _ = os.ReadFile(local)
	if string(data) != want {
		t.Fatalf("duplicate: %q", data)
	}
	put(t, local, "[declined]\nuv\n", 0o644)
	if out := f.run(t, "--yes"); strings.Contains(out, "uv.lock") {
		t.Fatal(out)
	}
}

func TestPipedInstallerForwardsRepositoryOptions(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("Linux fixture")
	}
	home, bin := t.TempDir(), t.TempDir()
	put(t, filepath.Join(bin, "gh"), `#!/bin/sh
if [ "$1 $2" = 'release view' ]; then echo v1; exit; fi
while [ "$#" -gt 0 ]; do
 case "$1" in -D) dir=$2; shift;; esac
 shift
done
printf '#!/bin/sh\nprintf "%%s\\n" "$@" > "$ARGS"\n' > "$dir/sxf_linux_amd64"
(cd "$dir" && sha256sum sxf_linux_amd64 > checksums.txt)
`, 0o755)
	script, _ := filepath.Abs("../../install.sh")
	argsFile := filepath.Join(home, "args")
	repo := t.TempDir()
	gitTest(t, repo, "init", "-q")
	subdir := filepath.Join(repo, "subdir")
	if err := os.Mkdir(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(dir string) {
		t.Helper()
		cmd := exec.Command("sh", "-c", `cat "$INSTALLER" | sh -s -- --yes --upgrade`)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+bin+":"+os.Getenv("PATH"), "INSTALLER="+script, "ARGS="+argsFile)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	for _, dir := range []string{home, subdir} {
		run(dir)
		if _, err := os.Stat(argsFile); !os.IsNotExist(err) {
			t.Fatalf("unexpected checkout setup from %s: %v", dir, err)
		}
	}
	run(repo)
	data, err := os.ReadFile(argsFile)
	if err != nil || string(data) != "install\n--upgrade\n--yes\n" {
		t.Fatalf("args: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".bashrc")); !os.IsNotExist(err) {
		t.Fatalf("profile: %v", err)
	}
}

func TestInstallSkipsMissingUV(t *testing.T) {
	f := newDevToolInstall(t)
	repo, bin := f.repo, f.tools
	put(t, filepath.Join(repo, "uv.lock"), "", 0o644)
	gitTest(t, repo, "add", "uv.lock")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	cmd := f.command("--yes")
	cmd.Env = append(cmd.Env, "PATH="+bin)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "uv (uv.lock): not installed; skipped") {
		t.Fatalf("%s %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".sxf/config/access.local")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestInstallKeepsSetupWhenOneToolQueryFails(t *testing.T) {
	f := newDevToolInstall(t)
	for _, marker := range []string{"uv.lock", "package-lock.json"} {
		put(t, filepath.Join(f.repo, marker), "", 0o644)
		gitTest(t, f.repo, "add", marker)
	}
	put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\nexit 7\n", 0o755)
	put(t, filepath.Join(f.tools, "npm"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/npm-cache\"\n", 0o755)
	out := f.run(t, "--yes")
	for _, want := range []string{"uv (uv.lock)", "uv cache dir", "exit status 7", "optional dev-tool configuration is incomplete", "sxf configure", "Added ~/npm-cache/_cacache", "git push"} {
		if !strings.Contains(out, want) {
			t.Errorf("install output missing %q: %s", want, out)
		}
	}
	for path, want := range map[string]string{
		".sxf/version":             "v1\n",
		".sxf/config/access.local": "[folders]\n~/npm-cache/_cacache\n~/npm-cache/_logs\n",
	} {
		data, err := os.ReadFile(filepath.Join(f.repo, path))
		if err != nil || string(data) != want {
			t.Errorf("%s = %q, %v", path, data, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".agents/skills/sxf-tdd/SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeKeepsMigrationWhenCacheFoldersCannotBeCreated(t *testing.T) {
	f := newDevToolInstall(t)
	for _, marker := range []string{"uv.lock", "go.mod", "pnpm-lock.yaml", "yarn.lock"} {
		put(t, filepath.Join(f.repo, marker), "", 0o644)
		gitTest(t, f.repo, "add", marker)
	}
	launcher, err := os.ReadFile("testdata/install/v0.3.0/version-checking-launcher")
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(f.repo, "sxf"), string(launcher), 0o755)
	gitTest(t, f.repo, "add", "sxf")
	put(t, filepath.Join(f.repo, ".sxf/bin/sxf"), "legacy binary", 0o755)
	pin := filepath.Join(f.repo, ".sxf/version")
	put(t, pin, "v0.3.0\n", 0o644)
	skill := filepath.Join(f.repo, ".agents/skills/sxf-tdd/SKILL.md")
	put(t, skill, "old skill", 0o644)
	local := filepath.Join(f.repo, ".sxf/config/access.local")
	const original = "# keep\n[folders]\n~/custom\n[declined]\nyarn\n"
	put(t, local, original, 0o644)
	put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\necho relative-cache\n", 0o755)
	put(t, filepath.Join(f.tools, "yarn"), "#!/bin/sh\nexit 7\n", 0o755)
	put(t, filepath.Join(f.tools, "go"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/build\" \"$HOME/blocked/modules\" \"$HOME/go\"\n", 0o755)
	put(t, filepath.Join(f.tools, "pnpm"), `#!/bin/sh
case "$*" in
  'store path') echo "$HOME/pnpm-store";;
  'config get cache-dir') echo "$HOME/pnpm-cache";;
  'config get state-dir') echo "$HOME/pnpm-state";;
  '--version') echo 11.0.0;;
  *) exit 1;;
esac
`, 0o755)
	blocked := filepath.Join(f.home, "blocked")
	if err := os.Symlink(filepath.Join(f.home, "missing-target"), blocked); err != nil {
		t.Fatal(err)
	}

	out := f.run(t, "--upgrade", "--yes")
	for _, want := range []string{"uv (uv.lock): invalid cache folder", "go (go.mod): cannot create", "pnpm-store", "git push", "sxf configure"} {
		if !strings.Contains(out, want) {
			t.Errorf("upgrade output missing %q: %s", want, out)
		}
	}
	if strings.Index(out, "git push") > strings.Index(out, "go (go.mod): ~/build") {
		t.Errorf("expected the migration report before the folder proposals: %s", out)
	}
	for _, unwanted := range []string{"Added ~/build", "Added ~/blocked/modules", "yarn.lock", "[all/choose/none]"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("upgrade output contains %q: %s", unwanted, out)
		}
	}
	wantChoices := "# keep\n[folders]\n~/custom\n~/pnpm-store\n~/pnpm-cache\n~/pnpm-state\n[declined]\nyarn\n"
	if got, err := os.ReadFile(local); err != nil || string(got) != wantChoices {
		t.Fatalf("access.local = %q, %v", got, err)
	}
	for _, path := range []string{"sxf", ".sxf/bin/sxf"} {
		if _, err := os.Stat(filepath.Join(f.repo, path)); !os.IsNotExist(err) {
			t.Fatalf("legacy %s remains: %v", path, err)
		}
	}
	newSkill, err := os.ReadFile(skill)
	if err != nil || string(newSkill) == "old skill" {
		t.Fatalf("shipped skill was not refreshed: %v", err)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/uv-cache\"\n", 0o755)
	put(t, filepath.Join(f.tools, "yarn"), "#!/bin/sh\ncase \"$*\" in\n  --version) echo 1.22.0;;\n  'cache dir') echo \"$HOME/yarn-cache/v6\";;\n  *) exit 1;;\nesac\n", 0o755)
	for range 2 {
		if out, err := f.unattended("configure", "--yes"); err != nil {
			t.Fatalf("retry: %s %v", out, err)
		}
	}
	wantChoices = "# keep\n[folders]\n~/custom\n~/pnpm-store\n~/pnpm-cache\n~/pnpm-state\n~/uv-cache\n~/build\n~/blocked/modules\n~/go/pkg/sumdb\n~/yarn-cache\n[declined]\n"
	for path, want := range map[string]string{pin: "v1\n", skill: string(newSkill), local: wantChoices} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v", path, got, err)
		}
	}
}

func TestInstallSkipsDisabledGoCache(t *testing.T) {
	f := newDevToolInstall(t)
	put(t, filepath.Join(f.repo, "go.mod"), "", 0o644)
	gitTest(t, f.repo, "add", "go.mod")
	put(t, filepath.Join(f.tools, "go"), `#!/bin/sh
echo off
echo "$HOME/modules"
echo "$HOME/go"
`, 0o755)
	out := f.run(t, "--no-input")
	if !strings.Contains(out, "~/modules") || !strings.Contains(out, "sxf configure --yes") {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".sxf/config/access.local")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestConfigurePrintsProposalsWithoutRecordingUnconfirmedChoices(t *testing.T) {
	f := newDevToolInstall(t)
	if out, err := f.unattended("--help"); err != nil || !strings.Contains(out, "sxf configure [--yes | --no-input]") {
		t.Fatalf("help: %s %v", out, err)
	}
	f.run(t, "--no-input")
	put(t, filepath.Join(f.repo, "uv.lock"), "", 0o644)
	gitTest(t, f.repo, "add", "uv.lock")
	put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)
	put(t, filepath.Join(f.tools, "gh"), "#!/bin/sh\nexit 1\n", 0o755)
	pin := filepath.Join(f.repo, ".sxf/version")
	put(t, pin, "v-other\n", 0o644)
	local := filepath.Join(f.repo, ".sxf/config/access.local")
	original := "# choice from first setup\n[declined]\nuv\n"
	put(t, local, original, 0o644)
	gitTest(t, f.repo, "add", "-f", ".sxf/config/access.local")
	for _, args := range [][]string{nil, {"--no-input"}} {
		out, err := f.unattended("configure", args...)
		if err != nil || !strings.Contains(out, "uv (uv.lock): ~/.cache/uv (will create)") || !strings.Contains(out, "sxf configure --yes") || strings.Contains(out, "[all/choose/none]") {
			t.Fatalf("configure %v: %s %v", args, out, err)
		}
		if data, err := os.ReadFile(local); err != nil || string(data) != original {
			t.Fatalf("access.local = %q, %v", data, err)
		}
		if _, err := os.Stat(filepath.Join(f.home, ".cache/uv")); !os.IsNotExist(err) {
			t.Fatalf("unconfirmed folder: %v", err)
		}
	}
	if out, err := f.unattended("configure", "--yes"); err == nil || !strings.Contains(out, "untracked and Git-ignored") {
		t.Fatalf("tracked choices: %s %v", out, err)
	}
	gitTest(t, f.repo, "rm", "--cached", ".sxf/config/access.local")
	out, err := f.unattended("configure", "--yes")
	if err != nil || !strings.Contains(out, "Added ~/.cache/uv") {
		t.Fatalf("apply proposals: %s %v", out, err)
	}
	if data, err := os.ReadFile(pin); err != nil || string(data) != "v-other\n" {
		t.Fatalf("pin = %q, %v", data, err)
	}
}

func TestConfigureRetriesWhenChoicesCannotBeSaved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires a user subject to filesystem permissions")
	}
	f := newDevToolInstall(t)
	f.run(t, "--no-input")
	put(t, filepath.Join(f.repo, "uv.lock"), "", 0o644)
	gitTest(t, f.repo, "add", "uv.lock")
	put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/uv-cache\"\n", 0o755)
	local := filepath.Join(f.repo, ".sxf/config/access.local")
	const original = "# keep\n[folders]\n~/custom\n[declined]\nuv\n"
	put(t, local, original, 0o644)
	config := filepath.Dir(local)
	if err := os.Chmod(config, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(config, 0o755) })

	out, err := f.unattended("configure", "--yes")
	if err == nil || !strings.Contains(out, "could not save new choices") || !strings.Contains(out, "Restore write access") ||
		!strings.Contains(out, "run sxf configure") || strings.Contains(out, "Added ") || strings.Contains(out, "Saved choices") {
		t.Errorf("failed save: %s %v", out, err)
	}
	if data, err := os.ReadFile(local); err != nil || string(data) != original {
		t.Fatalf("choices after failed save: %q %v", data, err)
	}
	if err := os.Chmod(config, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := f.unattended("configure", "--yes"); err != nil || !strings.Contains(out, "Added ~/uv-cache") {
		t.Fatalf("retry: %s %v", out, err)
	}
	if data, err := os.ReadFile(local); err != nil || string(data) != "# keep\n[folders]\n~/custom\n~/uv-cache\n[declined]\n" {
		t.Fatalf("choices after retry: %q %v", data, err)
	}
}

func TestInstallQueriesToolsOutsideTheRepository(t *testing.T) {
	f := newDevToolInstall(t)
	for _, marker := range []string{"api/package-lock.json", "web/package-lock.json", "go.mod"} {
		put(t, filepath.Join(f.repo, marker), "{}", 0o644)
		gitTest(t, f.repo, "add", marker)
	}
	log := filepath.Join(f.home, "queries")
	put(t, filepath.Join(f.tools, "npm"), "#!/bin/sh\necho \"npm $PWD\" >> \"$HOME/queries\"\nprintf '%s\\n' \"$HOME/npm-cache\"\n", 0o755)
	put(t, filepath.Join(f.tools, "go"), "#!/bin/sh\necho \"go $PWD $GOTOOLCHAIN\" >> \"$HOME/queries\"\nprintf '%s\\n' \"$HOME/build\" \"$HOME/modules\" \"$HOME/gopath\"\n", 0o755)
	out := f.run(t, "--yes")
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	queries := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(queries) != 2 || !strings.HasPrefix(queries[0], "npm ") || !strings.HasSuffix(queries[1], " local") {
		t.Fatalf("queries: %q", queries)
	}
	for _, query := range queries {
		dir := strings.Fields(query)[1]
		if strings.HasPrefix(dir, f.repo) || filepath.Dir(dir) != f.home {
			t.Fatalf("tool ran in %s, want an empty folder in home", dir)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("probe folder %s left behind: %v", dir, err)
		}
	}
	if !strings.Contains(out, "npm (api/package-lock.json and 1 more): ~/npm-cache/_cacache") {
		t.Fatal(out)
	}
}

func TestInstallRecreatesListedMissingFolder(t *testing.T) {
	f := newDevToolInstall(t)
	put(t, filepath.Join(f.repo, "uv.lock"), "", 0o644)
	gitTest(t, f.repo, "add", "uv.lock")
	put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)
	local := filepath.Join(f.repo, ".sxf/config/access.local")
	put(t, local, "[folders]\n~/.cache/uv\n", 0o644)
	cache := filepath.Join(f.home, ".cache/uv")
	if out := f.run(t, "--no-input"); !strings.Contains(out, "uv (uv.lock): ~/.cache/uv (will create)") {
		t.Fatal(out)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("--no-input created the folder: %v", err)
	}
	if out := f.run(t, "--yes"); !strings.Contains(out, "Created "+cache) {
		t.Fatal(out)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(local); string(data) != "[folders]\n~/.cache/uv\n" {
		t.Fatalf("access.local changed: %q", data)
	}
	if out := f.run(t, "--yes"); strings.Contains(out, "~/.cache/uv") {
		t.Fatal(out)
	}
}

func TestConfigureRejectsCacheResolvingToHome(t *testing.T) {
	f := newDevToolInstall(t)
	f.run(t, "--no-input")
	put(t, filepath.Join(f.repo, "uv.lock"), "", 0o644)
	gitTest(t, f.repo, "add", "uv.lock")
	put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\necho \"$HOME/cache\"\n", 0o755)
	if err := os.Symlink(f.home, filepath.Join(f.home, "cache")); err != nil {
		t.Fatal(err)
	}
	out, err := f.unattended("configure", "--yes")
	if err == nil || !strings.Contains(out, "uv (uv.lock): invalid cache folder") || !strings.Contains(out, "sxf configure") {
		t.Fatalf("invalid folder: %s %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".sxf/config/access.local")); !os.IsNotExist(err) {
		t.Fatalf("unexpected local choices: %v", err)
	}
}

func TestConfigureReconsidersListedFoldersWithoutDuplicatingSharedAccess(t *testing.T) {
	f := newDevToolInstall(t)
	f.run(t, "--no-input")
	put(t, filepath.Join(f.repo, "uv.lock"), "", 0o644)
	gitTest(t, f.repo, "add", "uv.lock")
	put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\necho \"$HOME/cache\"\n", 0o755)
	if err := os.Mkdir(filepath.Join(f.home, "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(f.repo, ".sxf/config/access")
	local := shared + ".local"
	put(t, shared, "[folders]\n~/cache\n", 0o644)
	if out, err := f.unattended("configure", "--yes"); err != nil || strings.Contains(out, "uv.lock") {
		t.Fatalf("already shared cache should need no choice: %s %v", out, err)
	}
	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Fatalf("unexpected machine entry for shared folder: %v", err)
	}
	put(t, shared, "[folders]\n", 0o644)
	put(t, local, "[folders]\n~/cache\n[declined]\nuv\n", 0o644)
	if out, err := f.unattended("configure", "--yes"); err != nil || !strings.Contains(out, "uv.lock") {
		t.Fatalf("expected a chance to reconsider uv: %s %v", out, err)
	}
	if data, err := os.ReadFile(local); err != nil || string(data) != "[folders]\n~/cache\n[declined]\n" {
		t.Fatalf("expected only the decline removed: %q %v", data, err)
	}
}
