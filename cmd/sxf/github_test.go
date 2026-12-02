package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	s, err := command(t.Context(), dir, "git", args...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPrepareRun(t *testing.T) {
	temp := t.TempDir()
	root := filepath.Join(temp, "repo")
	gitTest(t, temp, "init", "--bare", "-b", "main", "remote")
	gitTest(t, temp, "clone", "remote", "repo")
	gitTest(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "base")
	base := gitTest(t, root, "rev-parse", "HEAD")
	gitTest(t, root, "push", "origin", "main", "HEAD:refs/heads/feature/42")
	put(t, filepath.Join(temp, "gh"), `#!/bin/sh
case "$1 $2" in
 'issue view') printf '{"id":"I_target","state":"%s"}\n' "${ISSUE_STATE:-OPEN}" ;;
 'repo view') echo main ;;
 'pr list') case " $* " in *' --limit 1000 '*) echo '[{"headRefName":"fork-branch","isCrossRepository":true,"closingIssuesReferences":[{"id":"I_target","number":42}]},{"headRefName":"wrong-repo","closingIssuesReferences":[{"id":"I_elsewhere","number":42}]},{"headRefName":"feature/42","closingIssuesReferences":[{"id":"I_target","number":42}]}]' ;; *) exit 1;; esac ;;
 *) exit 1 ;;
esac
`, 0o755)
	t.Setenv("PATH", temp+":"+os.Getenv("PATH"))
	run, err := prepareRun(t.Context(), root, "42")
	if err != nil {
		t.Fatal(err)
	}
	if run.Branch != "feature/42" || run.BaseRef != base || run.Worktree != root+"-worktrees/feature/42" {
		t.Fatalf("%+v", run)
	}
	phases := []phase{{Name: "build", Skill: "impl", Lead: model{"opus", "high"}}, {Name: "review", Skill: "review", Lead: model{"gpt-x", "low"}}}
	err = checkSkills(run.Worktree, phases)
	if err == nil || !strings.Contains(err.Error(), ".claude/skills/impl") || !strings.Contains(err.Error(), ".agents/skills/review") {
		t.Fatal(err)
	}
	for _, path := range []string{".claude/skills/impl/SKILL.md", ".agents/skills/review/SKILL.md"} {
		put(t, filepath.Join(run.Worktree, path), "skill", 0o644)
	}
	if err := checkSkills(run.Worktree, phases); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareRun(t.Context(), root, "42"); err != nil {
		t.Fatalf("reuse worktree: %v", err)
	}
	gitTest(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "local")
	if _, err := prepareRun(t.Context(), root, "42"); err == nil || !strings.Contains(err.Error(), "git push origin main") {
		t.Fatal(err)
	}
	t.Setenv("ISSUE_STATE", "CLOSED")
	if _, err := prepareRun(t.Context(), root, "42"); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatal(err)
	}
}

func TestPrepareRunSingleBranchClone(t *testing.T) {
	temp := t.TempDir()
	root := filepath.Join(temp, "repo")
	gitTest(t, temp, "init", "--bare", "-b", "main", "remote")
	gitTest(t, temp, "clone", "remote", "seed")
	seed := filepath.Join(temp, "seed")
	gitTest(t, seed, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "base")
	base := gitTest(t, seed, "rev-parse", "HEAD")
	gitTest(t, seed, "push", "origin", "main", "HEAD:refs/heads/feature/42")
	gitTest(t, temp, "clone", "-q", "--single-branch", "--branch", "main", "file://"+filepath.Join(temp, "remote"), "repo")
	put(t, filepath.Join(temp, "gh"), `#!/bin/sh
case "$1 $2" in
 'issue view') echo '{"id":"I_target","state":"OPEN"}' ;;
 'repo view') echo main ;;
 'pr list') echo '[{"headRefName":"feature/42","closingIssuesReferences":[{"id":"I_target","number":42}]}]' ;;
 *) exit 1 ;;
esac
`, 0o755)
	t.Setenv("PATH", temp+":"+os.Getenv("PATH"))
	run, err := prepareRun(t.Context(), root, "42")
	if err != nil {
		t.Fatal(err)
	}
	if run.Branch != "feature/42" || run.BaseRef != base {
		t.Fatalf("%+v", run)
	}
	if _, err := prepareRun(t.Context(), root, "42"); err != nil {
		t.Fatalf("reuse worktree: %v", err)
	}
}

func TestRunBranchFallback(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "gh"), `#!/bin/sh
case "$1 $2 $3" in
 "pr list --state") echo '[]' ;;
 "issue develop --list") [ ! -f created ] || printf 'issue-42\tlink\nother\tlink\n' ;;
 "issue develop 42") [ -z "$FAIL_CREATE" ] && touch created ;;
 *) exit 1 ;;
esac
`, 0o755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	repo := githubRepo{Dir: dir, Remote: "owner/repo"}
	t.Setenv("FAIL_CREATE", "1")
	if _, err := repo.branch(t.Context(), "42", "I_target"); err == nil || !strings.Contains(err.Error(), "delete") {
		t.Fatal(err)
	}
	t.Setenv("FAIL_CREATE", "")
	got, err := repo.branch(t.Context(), "42", "I_target")
	if err != nil || got != "issue-42" {
		t.Fatal(got, err)
	}
	t.Setenv("FAIL_CREATE", "1")
	got, err = repo.branch(t.Context(), "42", "I_target")
	if err != nil || got != "issue-42" {
		t.Fatal(got, err)
	}
}
