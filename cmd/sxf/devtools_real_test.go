package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRealDevTools(t *testing.T) {
	for _, tool := range knownDevTools {
		t.Run(tool.name, func(t *testing.T) { testRealDevTool(t, tool) })
	}
}

func testRealDevTool(t *testing.T, tool knownDevTool) {
	t.Helper()
	if _, err := exec.LookPath(tool.name); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s is required in CI: %v", tool.name, err)
		}
		t.Skipf("%s is not installed", tool.name)
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	home, repo, bin := t.TempDir(), t.TempDir(), t.TempDir()
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	fixture := filepath.Join("testdata", "devtools", tool.name)
	entries, err := os.ReadDir(fixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(fixture, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(repo, entry.Name()), string(data), 0o644)
	}
	gitTest(t, repo, "add", ".")
	for _, name := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(bin, name), "#!/bin/sh\nexit 0\n", 0o755)
	}
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s: %v", out, err)
	}
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if key == "HOME" || key == "PATH" || strings.HasPrefix(key, "XDG_") || strings.HasPrefix(key, "UV_") || strings.HasPrefix(key, "PYTHON") || key == "VIRTUAL_ENV" || key == "GOCACHE" || key == "GOMODCACHE" || key == "GOPATH" {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "HOME="+home, "XDG_DATA_HOME="+releaseData(home), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "UV_PYTHON_DOWNLOADS=never", "UV_PYTHON="+python, "UV_NO_CONFIG=1")
	install := exec.Command(program, "install", "--yes")
	install.Dir, install.Env = repo, env
	out, err := install.CombinedOutput()
	if err != nil || !strings.Contains(string(out), tool.name+" ("+tool.marker+"):") {
		t.Fatalf("installer did not find fixture: %s: %v", out, err)
	}
	data, err := os.ReadFile(filepath.Join(repo, ".sxf/config/access.local"))
	if err != nil {
		t.Fatal(err)
	}
	var folders []string
	section := ""
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		if section != "[folders]" || line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		folder := line
		if relative, ok := strings.CutPrefix(line, "~/"); ok {
			folder = filepath.Join(home, relative)
		}
		rel, err := filepath.Rel(home, folder)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Fatalf("proposal outside home: %q", folder)
		}
		folders = append(folders, folder)
	}
	if len(folders) == 0 {
		t.Fatalf("no folders proposed: %s", data)
	}
	if err := os.RemoveAll(releaseData(home)); err != nil {
		t.Fatal(err)
	}
	if err := filepath.Walk(home, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return os.Chmod(path, 0o555)
		}
		return os.Chmod(path, 0o444)
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.Walk(home, func(path string, info os.FileInfo, err error) error {
			if err == nil && info.IsDir() {
				_ = os.Chmod(path, 0o755)
			}
			return nil
		})
	})
	if err := os.WriteFile(filepath.Join(home, "permission-probe"), nil, 0o600); err == nil {
		t.Fatal("home is writable despite read-only permissions")
	}
	for _, folder := range folders {
		if err := os.Chmod(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sync := func() ([]byte, error) {
		cmd := exec.Command("sh", "run")
		cmd.Dir, cmd.Env = repo, env
		return cmd.CombinedOutput()
	}
	if out, err := sync(); err != nil {
		t.Fatalf("cold sync with proposed folders: %s: %v", out, err)
	}
	if err := os.RemoveAll(filepath.Join(repo, ".venv")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(repo, "node_modules")); err != nil {
		t.Fatal(err)
	}
	if tool.name == "go" {
		if err := os.Remove(filepath.Join(repo, "go.sum")); err != nil {
			t.Fatal(err)
		}
	}
	for _, folder := range folders {
		if err := filepath.Walk(folder, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return os.Chmod(path, 0o755)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(folder)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if err := os.RemoveAll(filepath.Join(folder, entry.Name())); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(folder, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := sync(); err == nil || (!strings.Contains(strings.ToLower(string(out)), "permission denied") && !strings.Contains(string(out), "EACCES")) {
		t.Fatalf("cold sync without writable folders should fail with permission denied: %s: %v", out, err)
	}
}
