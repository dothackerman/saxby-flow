package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestBuiltCLIConfigureUpdatesFreshRunScopeOnly(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	releases := t.TempDir()
	binary := filepath.Join(releases, "v1.0.0")
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-ldflags=-X main.version=v1.0.0", "-o", binary, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s: %v", out, err)
	}
	if err := os.Link(binary, filepath.Join(releases, "v2.0.0")); err != nil {
		t.Fatal(err)
	}
	r := newResumeCLI(t, releases)
	put(t, filepath.Join(r.root, ".sxf/.gitignore"), "config/access.local\nruns/\n", 0o644)
	put(t, filepath.Join(r.root, ".sxf/config/ticket.md"), "## review\nskill: sxf-review\nlead: gpt-test:high\n", 0o644)
	put(t, filepath.Join(r.root, ".agents/skills/sxf-review/SKILL.md"), "skill", 0o644)
	gitTest(t, r.root, "add", ".")
	gitTest(t, r.root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-qm", "configure scope fixture")
	gitTest(t, r.root, "push", "origin", "main", "HEAD:refs/heads/issue-7")

	original := realTempDir(t)
	local := filepath.Join(r.root, ".sxf/config/access.local")
	previousChoices := "[folders]\n" + original + "\n[declined]\nuv\n"
	put(t, local, previousChoices, 0o644)
	configured := filepath.Join(r.home, "uv-cache")
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), r.older, args...)
		cmd.Dir = r.root
		cmd.Env = append(hcEnvironment("sxf-test", r.home), "HOME="+r.home, "PATH="+r.bin+string(os.PathListSeparator)+os.Getenv("PATH"), "SXF_TEST_HC_SOCKET="+r.socket)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	runCLI := func(args ...string) {
		t.Helper()
		if out, err := run(args...); err != nil {
			t.Fatalf("sxf %q: %s: %v", args, out, err)
		}
	}
	checkLaunch := func(run string, index int, wantConfigured bool) {
		t.Helper()
		commands := r.hc.runCommands()
		if len(commands) != index+1 {
			t.Fatalf("%s launches: %q", run, commands)
		}
		cmd := commands[index]
		writable := func(folder string) bool {
			for i, arg := range cmd[1:] {
				if cmd[i] == "--writable" && arg == folder {
					return true
				}
			}
			return false
		}
		if !writable(original) || writable(configured) != wantConfigured {
			t.Errorf("%s launch: want original folder %q and configured folder %q present=%t, got %q", run, original, configured, wantConfigured, cmd)
		}
	}

	r.hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	runCLI("ticket", "7")
	checkLaunch("original run", 0, false)

	put(t, filepath.Join(r.root, "nested/uv.lock"), "", 0o644)
	gitTest(t, r.root, "add", "nested/uv.lock")
	put(t, filepath.Join(r.bin, "uv"), "#!/bin/sh\nexit 3\n", 0o755)
	if out, err := run("configure"); err == nil || !strings.Contains(out, "uv (nested/uv.lock): cache query failed") ||
		!strings.Contains(out, "run sxf configure") || strings.Contains(out, "[all/choose/none]") {
		t.Fatalf("unattended configuration with a failed query: %s %v", out, err)
	}
	if choices, err := os.ReadFile(local); err != nil || string(choices) != previousChoices {
		t.Fatalf("choices after failure: %q %v", choices, err)
	}
	put(t, filepath.Join(r.bin, "uv"), "#!/bin/sh\n[ \"$*\" = 'cache dir' ] || exit 1\nprintf '%s\\n' \"$HOME/uv-cache\"\n", 0o755)
	runCLI("configure", "--yes")
	if choices, err := os.ReadFile(local); err != nil || string(choices) != "[folders]\n"+original+"\n~/uv-cache\n[declined]\n" {
		t.Fatalf("choices after retry: %q %v", choices, err)
	}

	r.hc.expect(turnEnds("t2", "done").label("verdict", "done"))
	runCLI("ticket", "7", "--resume", "review")
	checkLaunch("recorded run", 1, false)

	r.hc.expect(turnEnds("t3", "done").label("verdict", "done"))
	runCLI("ticket", "7")
	checkLaunch("fresh run", 2, true)
}
