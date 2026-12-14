package main

import (
	"os"
	"os/exec"
	"path/filepath"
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
	put(t, filepath.Join(r.root, ".sxf/config/access.local"), "[folders]\n"+original+"\n", 0o644)
	configured := filepath.Join(r.home, "uv-cache")
	runCLI := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), r.v1, args...)
		cmd.Dir = r.root
		cmd.Env = append(hcEnvironment("sxf-test", r.home), "HOME="+r.home, "PATH="+r.bin+string(os.PathListSeparator)+os.Getenv("PATH"), "SXF_TEST_HC_SOCKET="+r.socket)
		if out, err := cmd.CombinedOutput(); err != nil {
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
	put(t, filepath.Join(r.bin, "uv"), "#!/bin/sh\n[ \"$*\" = 'cache dir' ] || exit 1\nprintf '%s\\n' \"$HOME/uv-cache\"\n", 0o755)
	runCLI("configure", "--yes")

	r.hc.expect(turnEnds("t2", "done").label("verdict", "done"))
	runCLI("ticket", "7", "--resume", "review")
	checkLaunch("recorded run", 1, false)

	r.hc.expect(turnEnds("t3", "done").label("verdict", "done"))
	runCLI("ticket", "7")
	checkLaunch("fresh run", 2, true)
}
