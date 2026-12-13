package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInstallFindsNestedNPMCache(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	put(t, filepath.Join(repo, "web/npm-shrinkwrap.json"), "{}", 0o644)
	gitTest(t, repo, "add", "web/npm-shrinkwrap.json")
	for _, name := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, name), "#!/bin/sh\nexit 0\n", 0o755)
	}
	put(t, filepath.Join(tools, "npm"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/npm-cache\"\n", 0o755)
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	cmd := exec.Command(program, "install", "--yes")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	data, err := os.ReadFile(filepath.Join(repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "~/npm-cache/_cacache\n") || !strings.Contains(string(data), "~/npm-cache/_logs\n") {
		t.Fatalf("access.local: %s: %v", data, err)
	}
}

func TestInstallFindsDotnetCaches(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	put(t, filepath.Join(repo, "web/custom.slnx"), "{}", 0o644)
	gitTest(t, repo, "add", "web/custom.slnx")
	for _, name := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, name), "#!/bin/sh\nexit 0\n", 0o755)
	}
	put(t, filepath.Join(tools, "dotnet"), "#!/bin/sh\nprintf 'http-cache: %s/http\\nglobal-packages: %s/packages\\n' \"$HOME\" \"$HOME\"\n", 0o755)
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	cmd := exec.Command(program, "install", "--yes")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	data, err := os.ReadFile(filepath.Join(repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "~/http\n") || !strings.Contains(string(data), "~/packages\n") || !strings.Contains(string(data), "~/.dotnet/toolResolverCache\n") {
		t.Fatalf("access.local: %s: %v", data, err)
	}
}

func TestInstallFindsPnpmStore(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	put(t, filepath.Join(repo, "web/pnpm-lock.yaml"), "{}", 0o644)
	gitTest(t, repo, "add", "web/pnpm-lock.yaml")
	for _, name := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, name), "#!/bin/sh\nexit 0\n", 0o755)
	}
	put(t, filepath.Join(tools, "pnpm"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/pnpm-store\"\n", 0o755)
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	cmd := exec.Command(program, "install", "--yes")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	data, err := os.ReadFile(filepath.Join(repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "~/pnpm-store\n") {
		t.Fatalf("access.local: %s: %v", data, err)
	}
	if strings.Count(string(data), "~/pnpm-store\n") != 1 {
		t.Fatalf("duplicate folder: %s", data)
	}
}

func TestInstallFindsYarnCache(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	put(t, filepath.Join(repo, "web/yarn.lock"), "{}", 0o644)
	gitTest(t, repo, "add", "web/yarn.lock")
	for _, name := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, name), "#!/bin/sh\nexit 0\n", 0o755)
	}
	put(t, filepath.Join(tools, "yarn"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/yarn-cache\"\n", 0o755)
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	cmd := exec.Command(program, "install", "--yes")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	data, err := os.ReadFile(filepath.Join(repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "~/yarn-cache\n") {
		t.Fatalf("access.local: %s: %v", data, err)
	}
}

func TestInstallFindsGoCaches(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	put(t, filepath.Join(repo, "nested/go.mod"), "module example.org/test\n", 0o644)
	gitTest(t, repo, "add", "nested/go.mod")
	for _, name := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, name), "#!/bin/sh\nexit 0\n", 0o755)
	}
	put(t, filepath.Join(tools, "go"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/build\" \"$HOME/modules\" \"$HOME/gopath\"\n", 0o755)
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	cmd := exec.Command(program, "install", "--yes")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	data, err := os.ReadFile(filepath.Join(repo, ".sxf/config/access.local"))
	for _, want := range []string{"~/build\n", "~/modules\n", "~/gopath/pkg/sumdb\n"} {
		if err != nil || !strings.Contains(string(data), want) {
			t.Fatalf("access.local: %s: %v", data, err)
		}
	}
}

func TestInstallAcceptsTrackedUVCache(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	put(t, filepath.Join(repo, "nested/uv.lock"), "lock", 0o644)
	gitTest(t, repo, "add", "nested/uv.lock")
	for _, tool := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, tool), "#!/bin/sh\nexit 0\n", 0o755)
	}
	put(t, filepath.Join(tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	cmd := exec.Command(program, "install", "--yes")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("install: %s %v", out, err)
	}
	data, err := os.ReadFile(filepath.Join(repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "[folders]\n~/.cache/uv\n") {
		t.Fatalf("access.local: %q %v", data, err)
	}
	if !strings.Contains(string(out), "nested/uv.lock") || !strings.Contains(string(out), "access.local") {
		t.Fatal(string(out))
	}
	if _, err := os.Stat(filepath.Join(home, ".cache/uv")); err != nil {
		t.Fatal(err)
	}
}

func TestInstallUVProposalsAndExistingEntries(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	for _, tool := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, tool), "#!/bin/sh\nexit 0\n", 0o755)
	}
	put(t, filepath.Join(tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(program, append([]string{"install"}, args...)...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(string(out), err)
		}
		return string(out)
	}
	put(t, filepath.Join(repo, "ignored/uv.lock"), "", 0o644)
	put(t, filepath.Join(repo, ".gitignore"), "ignored/\n", 0o644)
	if out := run("--yes"); strings.Contains(out, "ignored/uv.lock") {
		t.Fatal(out)
	}
	put(t, filepath.Join(repo, "uv.lock"), "", 0o644)
	gitTest(t, repo, "add", "uv.lock")
	local := filepath.Join(repo, ".sxf/config/access.local")
	original := "# keep\n[folders]\n~/other\n# comment\n[variables]\nNAME\n"
	put(t, local, original, 0o644)
	for _, args := range [][]string{nil, {"--no-input"}} {
		out := run(args...)
		if !strings.Contains(out, "uv.lock") || !strings.Contains(out, "sxf install --yes") {
			t.Fatal(out)
		}
		data, _ := os.ReadFile(local)
		if string(data) != original {
			t.Fatal(string(data))
		}
	}
	out := run("--yes")
	if !strings.Contains(out, "Created") {
		t.Fatal(out)
	}
	want := "# keep\n[folders]\n~/other\n# comment\n~/.cache/uv\n[variables]\nNAME\n"
	data, _ := os.ReadFile(local)
	if string(data) != want {
		t.Fatalf("got %q", data)
	}
	run("--yes")
	data, _ = os.ReadFile(local)
	if string(data) != want {
		t.Fatalf("duplicate: %q", data)
	}
	put(t, local, "[declined]\nuv\n", 0o644)
	if out := run("--yes"); strings.Contains(out, "uv.lock") {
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
	cmd := exec.Command("sh", "-c", `cat "$INSTALLER" | sh -s -- --yes --upgrade`)
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+bin+":"+os.Getenv("PATH"), "INSTALLER="+script, "ARGS="+argsFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	data, err := os.ReadFile(argsFile)
	if err != nil || string(data) != "install\n--yes\n--upgrade\n" {
		t.Fatalf("args: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".bashrc")); !os.IsNotExist(err) {
		t.Fatalf("profile: %v", err)
	}
}

func TestInstallSkipsMissingUV(t *testing.T) {
	home, repo, bin := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	put(t, filepath.Join(repo, "uv.lock"), "", 0o644)
	gitTest(t, repo, "add", "uv.lock")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(bin, tool), "#!/bin/sh\nexit 0\n", 0o755)
	}
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	cmd := exec.Command(program, "install", "--yes")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+bin)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "uv (uv.lock): not installed; skipped") {
		t.Fatalf("%s %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".sxf/config/access.local")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
