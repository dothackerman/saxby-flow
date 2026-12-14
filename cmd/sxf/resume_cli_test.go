package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const (
	originalWorkflow = "## implement\nskill: sxf-implement\nlead: opus:high\nreviewer: gpt-old:high\n## review\nskill: sxf-review\nlead: opus:high\n"
	changedWorkflow  = "## implement\nskill: sxf-implement\nlead: opus:low\nreviewer: gpt-new:low\n## review\nskill: sxf-review\nlead: opus:low\n"
)

type resumeCLI struct {
	t                                               *testing.T
	root, worktree, bin, home, older, newer, socket string
	hc                                              *fakeHC
	extra                                           []string
}

func newResumeCLI(t *testing.T, releases string) *resumeCLI {
	t.Helper()
	return newResumeCLIWithReleases(t, releases, "v1.0.0", "v2.0.0")
}

func newResumeCLIWithReleases(t *testing.T, releases, oldRelease, newRelease string) *resumeCLI {
	t.Helper()
	tmp := realTempDir(t)
	root, bin, home := filepath.Join(tmp, "repo"), filepath.Join(tmp, "bin"), filepath.Join(tmp, "home")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	r := &resumeCLI{t: t, root: root, worktree: root + "-worktrees/7/issue-7", bin: bin, home: home, hc: newFakeHC(t)}
	r.git(tmp, "init", "--bare", "-b", "main", "origin")
	r.git(tmp, "clone", "origin", "repo")
	put(t, filepath.Join(root, ".sxf/version"), oldRelease+"\n", 0o644)
	put(t, filepath.Join(root, ".sxf/config/ticket.md"), originalWorkflow, 0o644)
	put(t, filepath.Join(root, ".sxf/config/env.md"), "ORIGINAL_SCOPE\n", 0o644)
	for _, skill := range []string{"sxf-implement", "sxf-review"} {
		put(t, filepath.Join(root, ".claude/skills", skill, "SKILL.md"), "skill", 0o644)
	}
	r.git(root, "add", ".")
	r.git(root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-qm", "install")
	r.git(root, "push", "origin", "main", "HEAD:refs/heads/issue-7")
	put(t, filepath.Join(bin, "gh"), `#!/bin/sh
case "$1 $2" in
 'auth status') exit 0 ;;
 'release view') printf '%s\n' "$SXF_TEST_LATEST_RELEASE" ;;
 'issue view') printf '{"id":"I_7","state":"%s"}\n' "${SXF_TEST_ISSUE_STATE:-OPEN}" ;;
 'repo view') echo '{"defaultBranchRef":{"name":"main"},"url":"https://github.com/owner/repo"}' ;;
 'api graphql')
   case "$*" in
     *'subIssues(first: 1)'*) ;;
     *) echo 'expected the complete sub-issue count' >&2; exit 1 ;;
   esac
   if [ "$SXF_TEST_RELATIONSHIPS" = fail ]; then
     echo 'GitHub API unavailable' >&2
     exit 1
   fi
   if [ -n "$SXF_TEST_RELATIONSHIPS" ]; then
     printf '%s\n' "$SXF_TEST_RELATIONSHIPS"
   else
     echo '{"data":{"node":{"parent":null,"subIssues":{"totalCount":0}}}}'
   fi ;;
 'pr list')
   if [ -n "$SXF_TEST_BRANCH_LOOKUP" ]; then touch "$SXF_TEST_BRANCH_LOOKUP"; fi
   echo '[{"headRefName":"issue-7","closingIssuesReferences":[{"id":"I_7"}]}]' ;;
 'pr view') echo https://example.test/pull/7 ;;
 *) exit 1 ;;
esac
`, 0o755)
	name := "sxf_" + runtime.GOOS + "_" + runtime.GOARCH
	paths := make([]string, 0, 2)
	for _, v := range []string{oldRelease, newRelease} {
		target := filepath.Join(releaseData(home), "sxf/releases", v, name)
		data, err := os.ReadFile(filepath.Join(releases, v))
		if err != nil {
			t.Fatal(err)
		}
		put(t, target, string(data), 0o755)
		paths = append(paths, target)
	}
	r.older, r.newer = paths[0], paths[1]
	r.socket = r.hc.serveCLI(t, bin)
	return r
}

func (r *resumeCLI) run(args ...string) (string, error) {
	r.t.Helper()
	return r.invoke(r.root, r.newer, append([]string{"ticket", "7"}, args...)...)
}

func (r *resumeCLI) invoke(dir, program string, args ...string) (string, error) {
	r.t.Helper()
	out, err := r.command(dir, program, args...).CombinedOutput()
	return string(out), err
}

func (r *resumeCLI) command(dir, program string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(r.t.Context(), program, args...)
	cmd.Dir = dir
	cmd.Env = append([]string{
		"HOME=" + r.home,
		"XDG_DATA_HOME=" + filepath.Join(r.home, "data"),
		"XDG_CONFIG_HOME=" + filepath.Join(r.home, "config"),
		"XDG_STATE_HOME=" + filepath.Join(r.home, "state"),
		"XDG_CACHE_HOME=" + filepath.Join(r.home, "cache"),
		"PATH=" + strings.Join([]string{r.bin, filepath.Join(r.home, ".local/bin"), os.Getenv("PATH")}, string(os.PathListSeparator)),
		"GIT_CONFIG_NOSYSTEM=1",
		"GORACE=" + os.Getenv("GORACE"),
		"SXF_TEST_HC_SOCKET=" + r.socket,
	}, r.extra...)
	return cmd
}

func (r *resumeCLI) git(dir string, args ...string) {
	r.t.Helper()
	if out, err := r.invoke(dir, "git", args...); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (r *resumeCLI) upgrade() {
	r.t.Helper()
	put(r.t, filepath.Join(r.root, ".sxf/version"), "v2.0.0\n", 0o644)
	put(r.t, filepath.Join(r.root, ".sxf/config/ticket.md"), changedWorkflow, 0o644)
	put(r.t, filepath.Join(r.root, ".sxf/config/env.md"), "CHANGED_SCOPE\n", 0o644)
}

func TestBuiltCLIChecksIssueRelationships(t *testing.T) {
	releases := t.TempDir()
	release := "v1.0.0"
	cmd := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-ldflags=-X main.version="+release, "-o", filepath.Join(releases, release), ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	const (
		parent   = `{"number":19,"url":"https://github.com/other/repo/issues/19"}`
		leaf     = `"subIssues":{"totalCount":0}`
		children = `"subIssues":{"totalCount":1,"nodes":[{"state":"CLOSED"}]}`
	)
	for _, tc := range []struct {
		name, kind, parent, subIssues string
		state, reply, wantErr         string
		args                          []string
		warn                          bool
	}{
		{name: "standalone ticket", kind: "ticket", parent: "null", subIssues: leaf},
		{name: "spec without sub-issues", kind: "spec", parent: "null", subIssues: leaf, wantErr: "sxf ticket 7"},
		{name: "sub-issue ticket", kind: "ticket", parent: parent, subIssues: leaf, warn: true},
		{name: "sub-issue spec without sub-issues", kind: "spec", parent: parent, subIssues: leaf, wantErr: "sxf ticket 7"},
		{name: "ticket with a closed sub-issue", kind: "ticket", parent: "null", subIssues: children, wantErr: "sxf spec 7"},
		{name: "custom spec workflow with a closed sub-issue", kind: "spec", parent: "null", subIssues: children},
		{name: "ticket with both relationships", kind: "ticket", parent: parent, subIssues: children, wantErr: "sxf spec 7"},
		{name: "nested spec", kind: "spec", parent: parent, subIssues: children},
		{name: "adopting a branch with the wrong workflow", kind: "ticket", parent: "null", subIssues: children, args: []string{"--adopt"}, wantErr: "sxf spec 7"},
		{name: "named start without a record", kind: "spec", parent: parent, subIssues: leaf, args: []string{"--resume", "implement"}, wantErr: "sxf ticket 7"},
		{name: "closed issue", kind: "ticket", state: "CLOSED", reply: "fail", wantErr: "issue #7 is closed"},
		{name: "relationship lookup fails", kind: "ticket", reply: "fail", wantErr: "GitHub relationships for issue #7"},
		{name: "incomplete relationships", kind: "spec", reply: `{"data":{"node":{"subIssues":{"totalCount":0}}}}`, wantErr: "incomplete relationships for issue #7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newResumeCLIWithReleases(t, releases, release, release)
			put(t, filepath.Join(r.root, ".sxf/config/spec.md"), originalWorkflow, 0o644)
			if slices.Contains(tc.args, "--adopt") {
				head := gitTest(t, r.root, "-c", "user.name=Test", "-c", "user.email=test@example.org",
					"commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "work on linked branch")
				r.git(r.root, "push", "origin", head+":refs/heads/issue-7")
			}
			reply := tc.reply
			if reply == "" {
				reply = `{"data":{"node":{"parent":` + tc.parent + "," + tc.subIssues + "}}}"
			}
			branchLookup := filepath.Join(t.TempDir(), "branch-lookup")
			r.extra = []string{"SXF_TEST_RELATIONSHIPS=" + reply, "SXF_TEST_BRANCH_LOOKUP=" + branchLookup, "SXF_TEST_ISSUE_STATE=" + tc.state}
			if tc.wantErr == "" {
				r.hc.expect(turnEnds("t1", "done").label("verdict", "done"), turnEnds("t2", "done").label("verdict", "done"))
			}
			out, err := r.invoke(r.root, r.newer, append([]string{tc.kind, "7"}, tc.args...)...)
			if tc.wantErr == "" {
				if err != nil || !strings.Contains(out, "run #7: done") || len(r.hc.runCommands()) != 2 {
					t.Fatalf("run did not complete: %v\n%s", err, out)
				}
			} else {
				if !exitCode(err, 1) || !strings.Contains(out, tc.wantErr) {
					t.Errorf("wanted failure with %q: %v\n%s", tc.wantErr, err, out)
				}
				if !strings.HasPrefix(tc.wantErr, "sxf ") && (strings.Contains(out, "sxf ticket 7") || strings.Contains(out, "sxf spec 7")) {
					t.Errorf("suggested a workflow after failing to verify the issue: %s", out)
				}
				for _, path := range []string{branchLookup, r.worktree} {
					if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("created %s after rejection: %v", path, err)
					}
				}
				if branch := gitTest(t, r.root, "branch", "--list", "issue-7"); branch != "" {
					t.Errorf("local run branch exists after rejection: %s", branch)
				}
				if got := r.hc.runCommands(); len(got) != 0 {
					t.Errorf("agent launches after rejection: %q", got)
				}
			}
			warning := strings.Index(out, "WARNING")
			if tc.warn {
				if warning < 0 || warning > strings.Index(out, "finding or creating the run branch") ||
					!strings.Contains(out, "https://github.com/other/repo/issues/19") || !strings.Contains(out, "individually") {
					t.Errorf("missing parent warning before branch preparation: %s", out)
				}
			} else if warning >= 0 {
				t.Errorf("unexpected warning: %s", out)
			}
		})
	}
}

func TestBuiltCLIResumesAcrossUpgrade(t *testing.T) {
	const addedSubIssue = `SXF_TEST_RELATIONSHIPS={"data":{"node":{"parent":null,"subIssues":{"totalCount":1}}}}`
	releases := t.TempDir()
	for _, v := range []string{"v1.0.0", "v2.0.0"} {
		cmd := exec.Command("go", "build", "-buildvcs=false", "-ldflags=-X main.version="+v, "-o", filepath.Join(releases, v), ".")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build: %s %v", out, err)
		}
	}
	t.Run("revives lost lead and advances with current workflow and original scope", func(t *testing.T) {
		r := newResumeCLI(t, releases)
		if out, err := r.run(); err == nil {
			t.Fatalf("expected unfinished phase: %s", out)
		}
		r.upgrade()
		r.extra = []string{addedSubIssue}
		r.hc.stopHerdr("stopped_by_restart")
		r.hc.expect(startsIdle("t2"), turnEnds("t2", "done").label("verdict", "done"), turnEnds("t3", "done").label("verdict", "done"))
		out, err := r.run("--resume")
		if err != nil {
			t.Fatalf("resume: %s %v", out, err)
		}
		for _, want := range []string{"v1.0.0", "v2.0.0", "reviewer=gpt-old:high", "phase review: skill=sxf-review, lead=opus:low"} {
			if !strings.Contains(out, want) {
				t.Errorf("resume output missing %q: %s", want, out)
			}
		}
		commands := r.hc.runCommands()
		if len(commands) != 3 {
			t.Fatalf("launches: %q", commands)
		}
		for _, command := range commands {
			if command[0] != r.older || !slices.Contains(command, "ORIGINAL_SCOPE") || slices.Contains(command, "CHANGED_SCOPE") {
				t.Errorf("wrong executable or scope: %q", command)
			}
		}
		if !slices.Contains(commands[1], "--resume") {
			t.Errorf("lead not revived: %q", commands[1])
		}
		if got := r.hc.sent("t2"); len(got) != 1 {
			t.Errorf("continue messages: %q", got)
		}
	})
	t.Run("named restart of a completed run and a new run use their own settings", func(t *testing.T) {
		r := newResumeCLI(t, releases)
		r.hc.expect(turnEnds("t1", "done").label("verdict", "done"), turnEnds("t2", "done").label("verdict", "done"))
		if out, err := r.run(); err != nil {
			t.Fatalf("initial run: %s %v", out, err)
		}
		r.upgrade()
		r.extra = []string{addedSubIssue}
		r.hc.expect(turnEnds("t3", "done").label("verdict", "done"))
		out, err := r.run("--resume", "review")
		if err != nil || !strings.Contains(out, "v1.0.0") || !strings.Contains(out, "lead=opus:low") {
			t.Fatalf("named restart: %s %v", out, err)
		}
		if out, err := r.run(); !exitCode(err, 1) || !strings.Contains(out, "sxf spec 7") {
			t.Fatalf("fresh run after relationship change: %s %v", out, err)
		}
		r.extra = nil
		r.hc.expect(turnEnds("t4", "done").label("verdict", "done"), turnEnds("t5", "done").label("verdict", "done"))
		if out, err := r.run(); err != nil {
			t.Fatalf("new run: %s %v", out, err)
		}
		commands := r.hc.runCommands()
		if len(commands) != 5 {
			t.Fatalf("launches: %q", commands)
		}
		if commands[2][0] != r.older || !slices.Contains(commands[2], "ORIGINAL_SCOPE") || slices.Contains(commands[2], "CHANGED_SCOPE") {
			t.Errorf("restart: %q", commands[2])
		}
		for _, command := range commands[3:] {
			if command[0] != r.newer || !slices.Contains(command, "CHANGED_SCOPE") || slices.Contains(command, "ORIGINAL_SCOPE") {
				t.Errorf("new run: %q", command)
			}
		}
	})
	for _, tc := range []struct {
		name                string
		revive              bool
		lead, first, second string
	}{
		{"delegation retains folders after edits", false, "t1", "t2", "t3"},
		{"delegation retains folders after revival", true, "t2", "t3", "t4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newResumeCLI(t, releases)
			shared, local, changed := realTempDir(t), realTempDir(t), realTempDir(t)
			access := filepath.Join(r.root, ".sxf/config/access")
			put(t, access, "[variables]\nORIGINAL_SCOPE\n[folders]\n"+shared+"\n", 0o644)
			put(t, access+".local", "[folders]\n"+local+"\n", 0o644)
			if out, err := r.run(); err == nil {
				t.Fatalf("expected unfinished phase: %s", out)
			}
			put(t, access, "[folders]\n"+changed+"\n", 0o644)
			put(t, access+".local", "", 0o644)
			if tc.revive {
				r.hc.stopHerdr("stopped_by_restart")
				r.hc.expect(startsIdle("t2"))
				r.hc.breaks("hc send", errors.New("send unavailable"))
				if out, err := r.run("--resume"); err == nil {
					t.Fatalf("expected interrupted delivery: %s", out)
				}
				r.hc.breaks("hc send", nil)
			}
			put(t, filepath.Join(r.bin, "codex"), `#!/bin/sh
printf '%s\n' "$ORIGINAL_SCOPE" "$@"
`, 0o755)
			ticket := filepath.Join(filepath.Dir(r.worktree), "ticket")
			gitTest(t, r.root, "worktree", "add", "--detach", ticket)
			for i, parent := range []string{tc.lead, tc.first} {
				r.hc.expect(startsIdle([]string{tc.first, tc.second}[i]))
				cmd := exec.Command(r.older, "agent", "start", "--role", "reviewer", "--cwd", ticket, "review changes")
				cmd.Dir = r.worktree
				cmd.Env = append(os.Environ(), "HOME="+r.home, "XDG_DATA_HOME="+filepath.Join(r.home, "data"), "PATH="+r.bin+":"+os.Getenv("PATH"), "HC_TERMINAL_ID="+parent, "SXF_TEST_HC_SOCKET="+r.socket)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("delegate from %s: %s %v", parent, out, err)
				}
				commands := r.hc.runCommands()
				sub := commands[len(commands)-1]
				launch := exec.Command(sub[0], sub[1:]...)
				launch.Dir = ticket
				launch.Env = []string{"PATH=" + r.bin + ":" + os.Getenv("PATH"), "ORIGINAL_SCOPE=" + parent}
				out, err := launch.CombinedOutput()
				if err != nil || !strings.HasPrefix(string(out), parent+"\n") || !strings.Contains(string(out), shared) || !strings.Contains(string(out), local) || strings.Contains(string(out), changed) {
					t.Fatalf("Codex launched by %s: %s %v", parent, out, err)
				}
			}
		})
	}
	t.Run("revived lead discovers its recorded roles from another directory", func(t *testing.T) {
		r := newResumeCLI(t, releases)
		if out, err := r.run(); err == nil {
			t.Fatalf("expected unfinished phase: %s", out)
		}
		r.upgrade()
		r.hc.stopHerdr("stopped_by_restart")
		r.hc.expect(startsIdle("t2"))
		r.hc.breaks("hc send", errors.New("send unavailable"))
		if out, err := r.run("--resume"); err == nil {
			t.Fatalf("expected recovery guidance: %s", out)
		}
		r.hc.breaks("hc send", nil)
		cmd := exec.Command(r.older, "agent", "--help")
		cmd.Dir = r.home
		cmd.Env = append(os.Environ(), "HOME="+r.home, "XDG_DATA_HOME="+filepath.Join(r.home, "data"), "PATH="+r.bin+":"+os.Getenv("PATH"), "HC_TERMINAL_ID=t2", "SXF_TEST_HC_SOCKET="+r.socket)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "reviewer") {
			t.Fatalf("revived lead help: %s %v", out, err)
		}
		put(t, filepath.Join(r.worktree, ".sxf/version"), "v2.0.0\n", 0o644)
		put(t, filepath.Join(r.bin, "codex"), "#!/bin/sh\nprintf '%s\n' \"$ORIGINAL_SCOPE\" \"${CHANGED_SCOPE-unset}\" \"$@\"\n", 0o755)
		r.hc.expect(startsIdle("t3"))
		cmd = exec.Command(r.older, "agent", "start", "--role", "reviewer", "review changes")
		cmd.Dir = r.home
		cmd.Env = append(os.Environ(), "HOME="+r.home, "XDG_DATA_HOME="+filepath.Join(r.home, "data"), "PATH="+r.bin+":"+os.Getenv("PATH"), "HC_TERMINAL_ID=t2", "SXF_TEST_HC_SOCKET="+r.socket)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("delegate unused role: %s %v", out, err)
		}
		commands := r.hc.runCommands()
		sub := commands[len(commands)-1]
		if sub[0] != r.older || !slices.Contains(sub, "ORIGINAL_SCOPE") || slices.Contains(sub, "CHANGED_SCOPE") {
			t.Fatalf("delegation executable or scope: %q", sub)
		}
		launch := exec.Command(sub[0], sub[1:]...)
		launch.Dir = r.worktree
		launch.Env = append(os.Environ(), "HOME="+r.home, "PATH="+r.bin+":"+os.Getenv("PATH"), "HC_TERMINAL_ID=", "ORIGINAL_SCOPE=new-value", "CHANGED_SCOPE=secret")
		if got, err := launch.CombinedOutput(); err != nil || !strings.Contains(string(got), "new-value\nunset\n") || !strings.Contains(string(got), "gpt-old") || !strings.Contains(string(got), "model_reasoning_effort=high") {
			t.Fatalf("unused role after upgrade: %s %v", got, err)
		}
		report := exec.Command(r.older, "agent", "done", "reviewed")
		report.Dir = r.worktree
		report.Env = append(os.Environ(), "HOME="+r.home, "PATH="+r.bin+":"+os.Getenv("PATH"), "HC_TERMINAL_ID=t3", "SXF_TEST_HC_SOCKET="+r.socket)
		if out, err := report.CombinedOutput(); err != nil {
			t.Fatalf("report: %s %v", out, err)
		}
		put(t, filepath.Join(r.worktree, ".sxf/version"), "v1.0.0\n", 0o644)
		r.hc.expect(turnEnds("t2", "done").label("verdict", "done"), turnEnds("t4", "done").label("verdict", "done"))
		if out, err := r.run("--resume"); err != nil {
			t.Fatalf("continue after recovery: %s %v", out, err)
		}
	})
	t.Run("failed restart cannot select the old lead", func(t *testing.T) {
		r := newResumeCLI(t, releases)
		if out, err := r.run(); err == nil {
			t.Fatalf("expected unfinished phase: %s", out)
		}
		r.upgrade()
		r.hc.breaks("hc run", errors.New("launch failed"))
		if out, err := r.run("--resume", "implement"); err == nil {
			t.Fatalf("expected failed launch: %s", out)
		}
		r.hc.breaks("hc run", nil)
		out, err := r.run("--resume")
		if err == nil || !strings.Contains(out, "--resume <phase>") {
			t.Fatalf("unsafe resume: %s %v", out, err)
		}
		if got := r.hc.sent("t1"); len(got) != 0 {
			t.Fatalf("sent to stale lead: %q", got)
		}
		r.hc.expect(turnEnds("t2", "done").label("verdict", "done"), turnEnds("t3", "done").label("verdict", "done"))
		if out, err := r.run("--resume", "implement"); err != nil {
			t.Fatalf("recovery: %s %v", out, err)
		}
	})
	t.Run("ordinary resume advances a completed phase after its checks", func(t *testing.T) {
		r := newResumeCLI(t, releases)
		r.hc.expect(turnEnds("t1", "done").label("verdict", "done"))
		r.hc.onCall(func(call string) {
			if strings.HasPrefix(call, "hc wait t1 ") {
				r.hc.breaks("hc ls", errors.New("list unavailable"))
			}
		})
		if out, err := r.run(); err == nil {
			t.Fatalf("expected failure before next phase: %s", out)
		}
		r.hc.onCall(nil)
		r.hc.breaks("hc ls", nil)
		r.upgrade()
		r.hc.expect(turnEnds("t2", "done").label("verdict", "done"))
		if out, err := r.run("--resume"); err != nil {
			t.Fatalf("advance: %s %v", out, err)
		}
		if got := r.hc.sent("t1"); len(got) != 0 {
			t.Fatalf("completed lead got a continue message: %q", got)
		}
		commands := r.hc.runCommands()
		if len(commands) != 2 || commands[1][0] != r.older || !strings.Contains(commands[1][len(commands[1])-1], "/sxf-review") || !slices.Contains(commands[1], "ORIGINAL_SCOPE") {
			t.Fatalf("next phase: %q", commands)
		}
	})
	t.Run("removed recorded phase explains recovery", func(t *testing.T) {
		r := newResumeCLI(t, releases)
		if out, err := r.run(); err == nil {
			t.Fatalf("expected unfinished phase: %s", out)
		}
		r.upgrade()
		put(t, filepath.Join(r.root, ".sxf/config/ticket.md"), "## review\nskill: sxf-review\nlead: opus:low\n", 0o644)
		out, err := r.run("--resume")
		if err == nil || !strings.Contains(out, "implement") || !strings.Contains(out, "--resume <phase>") {
			t.Fatalf("missing phase recovery: %s %v", out, err)
		}
	})
	t.Run("another checkout must choose a phase and adopt pushed work", func(t *testing.T) {
		r := newResumeCLI(t, releases)
		commit := gitTest(t, r.root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "work on issue")
		gitTest(t, r.root, "push", "origin", commit+":refs/heads/issue-7")
		other := filepath.Join(filepath.Dir(r.root), "other")
		gitTest(t, filepath.Dir(r.root), "clone", filepath.Join(filepath.Dir(r.root), "origin"), "other")
		r.root, r.worktree = other, other+"-worktrees/7/issue-7"
		r.upgrade()
		if out, err := r.run("--resume"); err == nil || !strings.Contains(out, "record") {
			t.Fatalf("ordinary resume without record: %s %v", out, err)
		}
		if out, err := r.run("--resume", "review"); err == nil || !strings.Contains(out, "--adopt") {
			t.Fatalf("adoption check: %s %v", out, err)
		}
		r.hc.expect(turnEnds("t1", "done").label("verdict", "done"))
		if out, err := r.run("--adopt", "--resume", "review"); err != nil {
			t.Fatalf("adopted restart: %s %v", out, err)
		}
		commands := r.hc.runCommands()
		if len(commands) != 1 || commands[0][0] != r.newer || !slices.Contains(commands[0], "CHANGED_SCOPE") || !strings.Contains(commands[0][len(commands[0])-1], "/sxf-review") {
			t.Fatalf("adopted phase: %q", commands)
		}
	})
	t.Run("broken or missing state does not launch another lead", func(t *testing.T) {
		r := newResumeCLI(t, releases)
		if out, err := r.run(); err == nil {
			t.Fatalf("expected unfinished phase: %s", out)
		}
		r.upgrade()
		record := filepath.Join(r.root, ".sxf/runs/ticket-7.json")
		original, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		put(t, record, "{broken", 0o600)
		for _, args := range [][]string{{"--resume"}, {"--resume", "implement"}} {
			out, err := r.run(args...)
			if err == nil || !strings.Contains(out, "record") {
				t.Fatalf("corrupt record: %s %v", out, err)
			}
		}
		after, err := os.ReadFile(record)
		if err != nil || string(after) != "{broken" {
			t.Fatalf("corrupt record changed: %s %v", after, err)
		}
		put(t, record, string(original), 0o600)
		if err := os.Remove(record); err != nil {
			t.Fatal(err)
		}
		r.hc.stopHerdr("server_stop")
		for _, args := range [][]string{{"--resume"}, {"--resume", "implement"}} {
			out, err := r.run(args...)
			if err == nil || !strings.Contains(out, "record") {
				t.Fatalf("missing record: %s %v", out, err)
			}
		}
		if len(r.hc.runCommands()) != 1 {
			t.Fatalf("started another lead: %q", r.hc.runCommands())
		}
	})
	t.Run("revives a lost lead and sub-agent with their original scope", func(t *testing.T) {
		r := newResumeCLI(t, releases)
		if out, err := r.run(); err == nil {
			t.Fatalf("expected unfinished phase: %s", out)
		}
		r.hc.add(fakeTerm{
			address: "t2", name: "run7-helper", parent: "t1", cwd: r.worktree,
			argv:   []string{r.older, "agent-env", "ORIGINAL_SCOPE", "--writable", filepath.Join(r.root, ".git"), "--", "claude", "--session-id", "22222222-2222-4222-8222-222222222222", "--permission-mode", "auto", "--model", "claude-opus", "--effort", "high"},
			labels: map[string]string{"interrupted": "ready", "transcript": subTranscript},
		})
		r.upgrade()
		r.hc.stopHerdr("stopped_by_restart")
		r.hc.expect(startsIdle("t3"), startsIdle("t4"), turnEnds("t3", "done").label("verdict", "done"), turnEnds("t5", "done").label("verdict", "done"))
		if out, err := r.run("--resume"); err != nil {
			t.Fatalf("resume: %s %v", out, err)
		}
		commands := r.hc.runCommands()
		if len(commands) != 4 {
			t.Fatalf("launches: %q", commands)
		}
		for _, command := range commands {
			if command[0] != r.older || !slices.Contains(command, "ORIGINAL_SCOPE") || slices.Contains(command, "CHANGED_SCOPE") {
				t.Errorf("scope or release: %q", command)
			}
		}
		if len(r.hc.sent("t3")) != 1 || len(r.hc.sent("t4")) != 1 {
			t.Errorf("continue messages: lead %q, sub-agent %q", r.hc.sent("t3"), r.hc.sent("t4"))
		}
	})
	t.Run("restores a missing recorded release only after checksum verification", func(t *testing.T) {
		r := newResumeCLI(t, releases)
		if out, err := r.run(); err == nil {
			t.Fatalf("expected unfinished phase: %s", out)
		}
		r.upgrade()
		binary, err := os.ReadFile(r.older)
		if err != nil {
			t.Fatal(err)
		}
		archive := filepath.Join(r.home, "download")
		put(t, archive, string(binary), 0o755)
		checksum := filepath.Join(r.home, "checksums")
		sum := sha256.Sum256(binary)
		put(t, checksum, fmt.Sprintf("%x  %s\n", sum, filepath.Base(r.older)), 0o644)
		put(t, filepath.Join(r.bin, "gh"), `#!/bin/sh
[ "$1 $2" = 'release download' ] || exit 1
while [ "$#" -gt 0 ]; do
  case "$1" in -D) dir=$2; shift ;; esac
  shift
done
cp "$SXF_RELEASE_ARCHIVE" "$dir/$SXF_RELEASE_NAME"
cp "$SXF_RELEASE_CHECKSUM" "$dir/checksums.txt"
`, 0o755)
		r.extra = []string{"SXF_RELEASE_ARCHIVE=" + archive, "SXF_RELEASE_NAME=" + filepath.Base(r.older), "SXF_RELEASE_CHECKSUM=" + checksum}
		if err := os.Remove(r.older); err != nil {
			t.Fatal(err)
		}
		put(t, checksum, strings.Repeat("0", 64)+"  "+filepath.Base(r.older)+"\n", 0o644)
		out, err := r.run("--resume")
		if err == nil || !strings.Contains(out, "checksum") {
			t.Fatalf("bad checksum: %s %v", out, err)
		}
		if _, err := os.Stat(r.older); !os.IsNotExist(err) {
			t.Fatalf("unverified release installed: %v", err)
		}
		put(t, checksum, fmt.Sprintf("%x  %s\n", sum, filepath.Base(r.older)), 0o644)
		put(t, filepath.Join(r.root, ".sxf/config/ticket.md"), "## broken\nlead: invalid\n", 0o644)
		out, err = r.run("--resume")
		if err == nil || !strings.Contains(out, "ticket.md") {
			t.Fatalf("verified restoration: %s %v", out, err)
		}
		restored, err := os.ReadFile(r.older)
		if err != nil || sha256.Sum256(restored) != sum {
			t.Fatalf("restored release: %v", err)
		}
	})
}
