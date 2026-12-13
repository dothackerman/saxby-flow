package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSharedInstallerKeepsReleases(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home with spaces")
	bin, releases := t.TempDir(), t.TempDir()
	put(t, filepath.Join(bin, "uname"), "#!/bin/sh\ncase $1 in -s) echo Linux;; -m) echo x86_64;; esac\n", 0o755)
	for _, version := range []string{"v1.0.0", "v2.0.0"} {
		cmd := exec.Command("go", "build", "-buildvcs=false", "-ldflags=-X main.version="+version, "-o", filepath.Join(releases, version), ".")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build: %s %v", out, err)
		}
	}
	put(t, filepath.Join(bin, "gh"), `#!/bin/sh
if [ "$1 $2" = 'release view' ]; then echo "$RELEASE"; exit; fi
[ "$1 $2" = 'release download' ] || exit 1
version=$3
while [ "$#" -gt 0 ]; do
 case "$1" in -D) dir=$2; shift ;; esac
 shift
done
cp "$RELEASES/$version" "$dir/sxf_linux_amd64"
(cd "$dir" && if command -v sha256sum >/dev/null; then sha256sum sxf_linux_amd64; else shasum -a 256 sxf_linux_amd64; fi > checksums.txt)
`, 0o755)
	script, _ := filepath.Abs("../../install.sh")
	run := func(version string) {
		t.Helper()
		cmd := exec.Command("sh", script)
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+bin+":"+os.Getenv("PATH"), "RELEASE="+version, "RELEASES="+releases)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("install: %s %v", out, err)
		}
	}
	run("v1.0.0")
	run("v2.0.0")
	for _, tc := range []struct{ path, want string }{
		{filepath.Join(home, ".local/bin/sxf"), "v2.0.0"},
		{filepath.Join(home, "data/sxf/releases/v1.0.0/sxf_linux_amd64"), "v1.0.0"},
	} {
		cmd := exec.Command(tc.path, "--version")
		cmd.Dir = home
		out, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != tc.want {
			t.Fatalf("%s: %q %v", tc.path, out, err)
		}
	}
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
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+bin+":"+os.Getenv("PATH"), "REPO="+repo, "CALLS="+calls, "RELEASE="+version, "MODE="+mode)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("v1", "valid"); err != nil {
		t.Fatal(out, err)
	}
	if out, err := run("v2", "corrupt"); err == nil || !strings.Contains(out, "checksum") {
		t.Fatal(out, err)
	}
	if out, err := run("v1", "unavailable"); err != nil {
		t.Fatal(out, err)
	}
	out, err := exec.Command(filepath.Join(home, ".local/bin/sxf"), "--version").Output()
	if err != nil || string(out) != "one\n" {
		t.Fatal(string(out), err)
	}
	records, err := os.ReadFile(calls)
	if err != nil || string(records) != "v1\nv2\n" {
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
	run := func(answer string) string {
		t.Helper()
		cmd := exec.Command("script", "-q", "-c", `cat "$INSTALLER" | sh`, "/dev/null")
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+bin+":"+os.Getenv("PATH"), "SHELL=/bin/bash", "INSTALLER="+scriptPath)
		cmd.Stdin = strings.NewReader(answer + "\n")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(string(out), err)
		}
		return string(out)
	}
	if out := run("n"); !strings.Contains(out, "Add this to your shell profile") {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(home, ".bashrc")); !os.IsNotExist(err) {
		t.Fatalf("declined profile: %v", err)
	}
	run("y")
	run("y")
	profile, err := os.ReadFile(filepath.Join(home, ".bashrc"))
	if err != nil || strings.Count(string(profile), `export PATH="$HOME/.local/bin:$PATH"`) != 1 {
		t.Fatalf("profile: %q %v", profile, err)
	}
}
