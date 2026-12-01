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
			put(t, filepath.Join(dir, ".sxf/config/spec.md"), "custom", 0o644)
			put(t, filepath.Join(dir, ".agents/skills/sxf-pr/obsolete"), "old", 0o644)
		}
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
