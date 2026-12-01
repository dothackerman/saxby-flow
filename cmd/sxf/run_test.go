package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunThroughCLI(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "repo")
	gitTest(t, tmp, "init", "--bare", "-b", "main", "origin")
	gitTest(t, tmp, "clone", "origin", "repo")
	for _, p := range []string{".claude/skills/sxf-implement/SKILL.md", ".agents/skills/sxf-code-review/SKILL.md"} {
		put(t, filepath.Join(root, p), "skill", 0o644)
	}
	put(t, filepath.Join(root, ".sxf/config/ticket.md"), "## implement\nskill: sxf-implement\nlead: opus:high\n## review\nskill: sxf-code-review\nlead: gpt-test:low\n", 0o644)
	gitTest(t, root, "add", ".")
	gitTest(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-m", "install")
	gitTest(t, root, "push", "origin", "main", "HEAD:refs/heads/issue-7")
	put(t, filepath.Join(tmp, "gh"), `#!/bin/sh
case "$1 $2" in
 'issue view') echo OPEN ;;
 'repo view') echo main ;;
 'pr list') echo issue-7 ;;
 'pr view') echo https://example.test/pull/7 ;;
 *) exit 1 ;;
esac
`, 0o755)
	put(t, filepath.Join(tmp, "hc"), `#!/bin/sh
case "$1" in
 ls) echo '{"terminals":[]}' ;;
 run) printf '%s\n' "$@" >> "$CALLS"; echo '{"address":"t1"}' ;;
 wait) echo '{"reason":"status","turn":1,"status":"done"}' ;;
 get) echo '{"labels":{"verdict":"done"}}' ;;
 keep|label) ;;
 *) exit 1 ;;
esac
`, 0o755)
	put(t, filepath.Join(tmp, "herdr-app"), "#!/bin/sh\necho '{\"pane\":1}'\n", 0o755)
	t.Setenv("PATH", tmp+":"+os.Getenv("PATH"))
	calls := filepath.Join(tmp, "calls")
	t.Setenv("CALLS", calls)
	t.Chdir(root)
	if err := dispatch(t.Context(), []string{"ticket", "7"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(calls)
	got := string(b)
	if err != nil || !strings.Contains(got, "run7-implement") || !strings.Contains(got, "run7-review") || strings.Index(got, "run7-implement") > strings.Index(got, "run7-review") || strings.Count(got, "lead=true") != 2 {
		t.Fatalf("launches: %s, %v", got, err)
	}
}

func TestBadRunInput(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"spec", "bad"}, {"ticket", "0"}, {"ticket", "7", "--from", "pr"}, {"spec", "7", "--resume", "pr", "extra"}} {
		if err := dispatch(t.Context(), args); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	put(t, ".sxf/config/spec.md", "## review\nlead: bad\n", 0o644)
	if err := dispatch(t.Context(), []string{"spec", "7"}); err == nil || !strings.Contains(err.Error(), "line 2:") {
		t.Fatal(err)
	}
}
