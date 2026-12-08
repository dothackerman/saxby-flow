package main

import (
	"bytes"
	"cmp"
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
	dir := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	err := install(t.Context(), dir)
	if err == nil {
		t.Fatal("expected failed checks")
	}
	for _, want := range []string{"git repo", "gh auth login", "remote", "hc", "claude", "codex"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q: %v", want, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("install wrote files: %v %v", entries, err)
	}
}

func TestInstallAndReinstall(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "download")
	put(t, executable, "#!/bin/sh\nprintf '%s\\n' \"$@\"\n", 0o755)
	put(t, filepath.Join(dir, ".agents/skills/other/SKILL.md"), "user", 0o644)
	for i := range 2 {
		if err := installFiles(dir, executable); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			path := filepath.Join(dir, ".sxf/config/env.md")
			want, err := assets.Files.ReadFile("config/env.md")
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			names, configErr := readEnvConfig(path)
			if err != nil || configErr != nil || string(got) != string(want) || len(names) != 0 {
				t.Fatalf("installed env.md: %q, %v, names %q, %v", got, err, names, configErr)
			}
			put(t, path, "JAVA_HOME\n", 0o644)
			put(t, filepath.Join(dir, ".sxf/config/spec.md"), "custom", 0o644)
			put(t, filepath.Join(dir, ".agents/skills/sxf-pr/obsolete"), "old", 0o644)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, ".sxf/config/env.md")); err != nil || string(b) != "JAVA_HOME\n" {
		t.Fatalf("reinstalled env.md: %q %v", b, err)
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
	launcher := filepath.Join(dir, "sxf")
	got, err := exec.Command(launcher, "one word", "two").Output()
	if err != nil || string(got) != "one word\ntwo\n" {
		t.Fatalf("launcher: %q %v", got, err)
	}
	if err := os.Remove(filepath.Join(dir, ".sxf/bin/sxf")); err != nil {
		t.Fatal(err)
	}
	got, err = exec.Command(launcher).CombinedOutput()
	if err == nil || !strings.Contains(string(got), "gh release download") {
		t.Fatalf("missing binary: %q %v", got, err)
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

const fakeDownload = `#!/bin/sh
printf '%s\n' "$*" >> "$REC/gh"
[ "$1 $2" = "release download" ] || exit 1
dir=
name=
while [ "$#" -gt 0 ]; do
  if [ "$1" = -D ]; then dir=$2; fi
  if [ "$1" = -p ] && [ -z "$name" ]; then name=$2; fi
  shift
done
sum() {
  if command -v sha256sum > /dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d ' ' -f 1
}
cat > "$dir/$name" <<'EOF'
#!/bin/sh
printf '%s|%s\n' "$*" "$(pwd -P)" > "$REC/ran"
EOF
printf 'other' > "$dir/$name.old"
hash=$(cd "$dir" && sum "$name")
old=$(cd "$dir" && sum "$name.old")
case "$MODE" in
 valid) printf '%s  %s\n' "$hash" "$name" ;;
 binary) printf '%s *%s\n' "$hash" "$name" ;;
 corrupt) printf '%s  %s\n' "$hash" "$name"; printf 'changed' >> "$dir/$name" ;;
 missing) printf '%s  %s.old\n' "$old" "$name" ;;
 duplicate) printf '%s  %s\n%s  %s\n' "$hash" "$name" "$hash" "$name" ;;
esac > "$dir/checksums.txt"
`

const fakeUname = `#!/bin/sh
case "$1" in
 -s) echo "$FAKE_SYSTEM" ;;
 -m) echo "$FAKE_MACHINE" ;;
esac
`

func TestInstallScript(t *testing.T) {
	script, err := filepath.Abs("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		mode       string
		args       []string
		system     string
		wantFail   bool
		wantRan    bool
		wantCalled bool
		wantStderr string
		wantBinary string
	}{
		{name: "valid download", mode: "valid", wantRan: true, wantCalled: true, wantBinary: "sxf_linux_amd64"},
		{name: "corrupt program", mode: "corrupt", wantFail: true, wantCalled: true, wantStderr: "Missing or incorrect checksum"},
		{name: "no entry", mode: "missing", wantFail: true, wantCalled: true, wantStderr: "Missing or incorrect checksum"},
		{name: "two entries", mode: "duplicate", wantFail: true, wantCalled: true, wantStderr: "Missing or incorrect checksum"},
		{name: "binary mode entry", mode: "binary", wantRan: true, wantCalled: true},
		{name: "macOS on Apple silicon", mode: "valid", system: "Darwin/arm64", wantRan: true, wantCalled: true, wantBinary: "sxf_darwin_arm64"},
		{name: "macOS on Intel", mode: "valid", system: "Darwin/x86_64", wantRan: true, wantCalled: true, wantBinary: "sxf_darwin_amd64"},
		{name: "unsupported system", mode: "valid", system: "Linux/aarch64", wantFail: true, wantStderr: "Linux/aarch64"},
		{name: "argument", mode: "valid", args: []string{"extra"}, wantFail: true, wantStderr: "takes no arguments"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bin, rec, work, tmp := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
			put(t, filepath.Join(bin, "gh"), fakeDownload, 0o755)
			put(t, filepath.Join(bin, "uname"), fakeUname, 0o755)
			system, machine, _ := strings.Cut(cmp.Or(tt.system, "Linux/x86_64"), "/")
			cmd := exec.CommandContext(t.Context(), "sh", append([]string{script}, tt.args...)...)
			cmd.Dir = work
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "REC="+rec, "MODE="+tt.mode, "TMPDIR="+tmp, "FAKE_SYSTEM="+system, "FAKE_MACHINE="+machine)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			err := cmd.Run()
			var exit *exec.ExitError
			failed := errors.As(err, &exit)
			if err != nil && !failed {
				t.Fatal(err)
			}
			if failed != tt.wantFail || (failed && exit.ExitCode() == 0) {
				t.Fatalf("wantFail %v, got %v\n%s", tt.wantFail, err, &stderr)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr %q lacks %q", &stderr, tt.wantStderr)
			}
			ran, err := os.ReadFile(filepath.Join(rec, "ran"))
			if tt.wantRan {
				realWork, evalErr := filepath.EvalSymlinks(work)
				if evalErr != nil {
					t.Fatal(evalErr)
				}
				if want := "install|" + realWork + "\n"; err != nil || string(ran) != want {
					t.Errorf("program ran as %q, %v; want %q", ran, err, want)
				}
			} else if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("program ran: %q %v", ran, err)
			}
			calls, err := os.ReadFile(filepath.Join(rec, "gh"))
			if called := err == nil; called != tt.wantCalled {
				t.Errorf("gh called %v, want %v", called, tt.wantCalled)
			}
			if tt.wantBinary != "" && !strings.Contains(string(calls), "-p "+tt.wantBinary+" ") {
				t.Errorf("gh called with %q, want binary %q", calls, tt.wantBinary)
			}
			if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
				t.Errorf("download folder remains: %v %v", entries, err)
			}
		})
	}
}
