package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	s, err := command(t.Context(), dir, "git", args...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const standaloneTicketResponse = `{"data":{"node":{"parent":null,"subIssues":{"totalCount":0}}}}`

var ticket42 = invocation{Kind: "ticket", Issue: "42"}

func prepareFreshRun(t *testing.T, root string, inv invocation) (runInfo, error) {
	t.Helper()
	target, err := readRunTarget(t.Context(), root, inv, false, discardOutput())
	if err != nil {
		return runInfo{}, err
	}
	return target.prepareRun(t.Context(), inv, discardOutput())
}

func TestPrepareRun(t *testing.T) {
	temp := realTempDir(t)
	root := filepath.Join(temp, "repo")
	gitTest(t, temp, "init", "--bare", "-b", "main", "remote")
	gitTest(t, temp, "clone", "remote", "repo")
	gitTest(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "base")
	base := gitTest(t, root, "rev-parse", "HEAD")
	gitTest(t, root, "push", "origin", "main", "HEAD:refs/heads/feature/42")
	put(t, filepath.Join(temp, "gh"), `#!/bin/sh
case "$1 $2" in
 'issue view') printf '{"id":"I_target","state":"%s"}\n' "${ISSUE_STATE:-OPEN}" ;;
 'api graphql') echo '`+standaloneTicketResponse+`' ;;
 'repo view') echo '{"defaultBranchRef":{"name":"main"},"url":"https://github.com/owner/repo"}' ;;
 'pr list') case " $* " in *' --limit 1000 '*) echo '[{"headRefName":"fork-branch","isCrossRepository":true,"closingIssuesReferences":[{"id":"I_target","number":42}]},{"headRefName":"wrong-repo","closingIssuesReferences":[{"id":"I_elsewhere","number":42}]},{"headRefName":"feature/42","closingIssuesReferences":[{"id":"I_target","number":42}]}]' ;; *) exit 1;; esac ;;
 *) exit 1 ;;
esac
`, 0o755)
	t.Setenv("PATH", temp+":"+os.Getenv("PATH"))
	run, err := prepareFreshRun(t, root, ticket42)
	if err != nil {
		t.Fatal(err)
	}
	if run.Branch != "feature/42" || run.BaseRef != base || run.Worktrees != root+"-worktrees/42" || run.Worktree != root+"-worktrees/42/feature/42" {
		t.Fatalf("%+v", run)
	}
	phases := []phase{{Name: "build", Skill: "impl", Lead: legacyModel("opus", "high")}, {Name: "review", Skill: "review", Lead: legacyModel("gpt-x", "low")}, {Name: "verify", Skill: "verify", Lead: model{Harness: "pi", Provider: "ollama", Name: "qwen3", Effort: "low"}}}
	err = checkSkills(run.Worktree, phases)
	if err == nil || !strings.Contains(err.Error(), ".claude/skills/impl") || !strings.Contains(err.Error(), ".agents/skills/review") || !strings.Contains(err.Error(), ".pi/skills/verify") {
		t.Fatal(err)
	}
	for _, path := range []string{".claude/skills/impl/SKILL.md", ".agents/skills/review/SKILL.md", ".pi/skills/verify/SKILL.md"} {
		put(t, filepath.Join(run.Worktree, path), "skill", 0o644)
	}
	if err := checkSkills(run.Worktree, phases); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareFreshRun(t, root, ticket42); err != nil {
		t.Fatalf("reuse worktree: %v", err)
	}
	gitTest(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "local")
	if _, err := prepareFreshRun(t, root, ticket42); err == nil || !strings.Contains(err.Error(), "git push origin main") {
		t.Fatal(err)
	}
	t.Setenv("ISSUE_STATE", "CLOSED")
	if _, err := prepareFreshRun(t, root, ticket42); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatal(err)
	}
}

func TestPrepareRunSingleBranchClone(t *testing.T) {
	for _, tc := range []struct{ name, cloned, mergeBase string }{
		{"default branch", "main", ""},
		{"other branch", "other", ""},
		{"other merge base", "other", "stack"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			temp := realTempDir(t)
			root := filepath.Join(temp, "repo")
			gitTest(t, temp, "init", "--bare", "-b", "main", "remote")
			gitTest(t, temp, "clone", "remote", "seed")
			seed := filepath.Join(temp, "seed")
			gitTest(t, seed, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "base")
			base := gitTest(t, seed, "rev-parse", "HEAD")
			gitTest(t, seed, "push", "origin", "main", "HEAD:refs/heads/other", "HEAD:refs/heads/feature/42")
			gitTest(t, seed, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "stack")
			gitTest(t, seed, "push", "origin", "HEAD:refs/heads/stack")
			gitTest(t, temp, "clone", "-q", "--single-branch", "--branch", tc.cloned, "file://"+filepath.Join(temp, "remote"), "repo")
			if tc.mergeBase != "" {
				gitTest(t, root, "config", "branch.feature/42.gh-merge-base", tc.mergeBase)
			}
			put(t, filepath.Join(temp, "gh"), `#!/bin/sh
case "$1 $2" in
 'issue view') echo '{"id":"I_target","state":"OPEN"}' ;;
 'api graphql') echo '`+standaloneTicketResponse+`' ;;
 'repo view') echo '{"defaultBranchRef":{"name":"main"},"url":"https://github.com/owner/repo"}' ;;
 'pr list') echo '[{"headRefName":"feature/42","closingIssuesReferences":[{"id":"I_target","number":42}]}]' ;;
 *) exit 1 ;;
esac
`, 0o755)
			t.Setenv("PATH", temp+":"+os.Getenv("PATH"))
			run, err := prepareFreshRun(t, root, ticket42)
			if err != nil {
				t.Fatal(err)
			}
			if run.Branch != "feature/42" || run.BaseRef != base {
				t.Fatalf("%+v", run)
			}
			if _, err := prepareFreshRun(t, root, ticket42); err != nil {
				t.Fatalf("reuse worktree: %v", err)
			}
		})
	}
}

func TestPrepareRunUsesOtherWorkOnlyWithAdopt(t *testing.T) {
	temp := realTempDir(t)
	root := filepath.Join(temp, "repo")
	commit := func(dir, message string) string {
		t.Helper()
		gitTest(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", message)
		return gitTest(t, dir, "rev-parse", "HEAD")
	}
	gitTest(t, temp, "init", "--bare", "-b", "main", "remote")
	gitTest(t, temp, "clone", "remote", "repo")
	commit(root, "base")
	gitTest(t, root, "push", "origin", "main")
	gitTest(t, temp, "clone", "-q", "remote", "peer")
	peer := filepath.Join(temp, "peer")
	theirs := commit(peer, "theirs")
	gitTest(t, peer, "push", "origin", "HEAD:refs/heads/feature/42")
	put(t, filepath.Join(temp, "gh"), `#!/bin/sh
case "$1 $2" in
 'issue view') echo '{"id":"I_target","state":"OPEN"}' ;;
 'api graphql') echo '`+standaloneTicketResponse+`' ;;
 'repo view') echo '{"defaultBranchRef":{"name":"main"},"url":"https://github.com/owner/repo"}' ;;
 'pr list') echo '[{"number":9,"author":{"login":"mallory"},"headRefName":"feature/42","closingIssuesReferences":[{"id":"I_target"}]}]' ;;
 *) exit 1 ;;
esac
`, 0o755)
	t.Setenv("PATH", temp+":"+os.Getenv("PATH"))
	worktree := root + "-worktrees/42/feature/42"

	_, err := prepareFreshRun(t, root, ticket42)
	for _, want := range []string{"the branch of pull request #9 by mallory", "(commits: 1)", "git log origin/main..origin/feature/42", "sxf ticket 42 --adopt"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q in: %v", want, err)
		}
	}
	if _, err := os.Stat(worktree); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("run worktree exists before --adopt: %v", err)
	}
	if out, err := command(t.Context(), root, "git", "branch", "--list", "feature/42"); err != nil || out != "" {
		t.Fatalf("local run branch exists before --adopt: %q, %v", out, err)
	}

	adopt := ticket42
	adopt.Adopt = true
	run, err := prepareFreshRun(t, root, adopt)
	if err != nil || run.Worktree != worktree || gitTest(t, worktree, "rev-parse", "HEAD") != theirs {
		t.Fatalf("%+v, %v", run, err)
	}

	commit(peer, "later")
	gitTest(t, peer, "push", "origin", "HEAD:refs/heads/feature/42")
	if _, err := prepareFreshRun(t, root, ticket42); err != nil {
		t.Fatalf("reuse the run worktree without --adopt: %v", err)
	}
	if got := gitTest(t, worktree, "rev-parse", "HEAD"); got != theirs {
		t.Fatalf("run worktree moved to %s, want %s", got, theirs)
	}
}

func TestRunBranchFallback(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "gh"), `#!/bin/sh
case "$1 $2 $3" in
 "pr list --state") echo '[]' ;;
 "issue develop --list") printf 'theirs\thttps://github.com/fork/repo/tree/theirs\n'; [ ! -f created ] || printf 'issue-42\thttps://github.com/owner/repo/tree/issue-42\nother\thttps://github.com/owner/repo/tree/other\n' ;;
 "issue develop 42") [ -z "$FAIL_CREATE" ] && touch created ;;
 *) exit 1 ;;
esac
`, 0o755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	repo := githubRepo{Dir: dir, Remote: "owner/repo", URL: "https://github.com/owner/repo"}
	t.Setenv("FAIL_CREATE", "1")
	if _, err := repo.branch(t.Context(), "42", "I_target"); err == nil || !strings.Contains(err.Error(), "delete") {
		t.Fatal(err)
	}
	t.Setenv("FAIL_CREATE", "")
	got, err := repo.branch(t.Context(), "42", "I_target")
	if err != nil || got.Name != "issue-42" {
		t.Fatal(got, err)
	}
	t.Setenv("FAIL_CREATE", "1")
	got, err = repo.branch(t.Context(), "42", "I_target")
	if err != nil || got.Name != "issue-42" {
		t.Fatal(got, err)
	}
}

func TestPrepareRunWithoutDefaultBranch(t *testing.T) {
	for _, reply := range []string{`{"defaultBranchRef":null,"url":"https://github.com/owner/repo"}`, `{"defaultBranchRef":{"name":""},"url":"https://github.com/owner/repo"}`} {
		temp := realTempDir(t)
		root := filepath.Join(temp, "repo")
		gitTest(t, temp, "init", "--bare", "-b", "main", "remote")
		gitTest(t, temp, "clone", "-q", "remote", "repo")
		realGit, err := command(t.Context(), temp, "sh", "-c", "command -v git")
		if err != nil {
			t.Fatal(err)
		}
		calls := filepath.Join(temp, "calls")
		put(t, filepath.Join(temp, "bin", "git"), "#!/bin/sh\necho \"git $*\" >> "+calls+"\nexec "+realGit+" \"$@\"\n", 0o755)
		put(t, filepath.Join(temp, "bin", "gh"), `#!/bin/sh
echo "gh $*" >> `+calls+`
case "$1 $2" in
 'issue view') echo '{"id":"I_target","state":"OPEN"}' ;;
 'repo view') echo '`+reply+`' ;;
 *) exit 1 ;;
esac
`, 0o755)
		t.Setenv("PATH", filepath.Join(temp, "bin")+":"+os.Getenv("PATH"))
		file, err := os.OpenFile(calls, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = readRunTarget(t.Context(), root, ticket42, false, newOutput(file, io.Discard, time.Now))
		if closeErr := file.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err == nil || !strings.Contains(err.Error(), "has no default branch on GitHub") {
			t.Fatalf("%s: %v", reply, err)
		}
		log, err := os.ReadFile(calls)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(log), "\n") {
			if strings.Contains(line, "  ") || strings.Contains(line, "refs/heads/:") || strings.Contains(line, "origin/ ") || strings.HasSuffix(line, "origin/") || strings.HasSuffix(line, "refs/heads/") {
				t.Fatalf("%s: call or progress line with an empty branch name: %s", reply, line)
			}
		}
	}
}

func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
