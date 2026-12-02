package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type githubRepo struct{ Dir, Remote string }

func (r githubRepo) gh(ctx context.Context, args ...string) (string, error) {
	return command(ctx, r.Dir, "gh", append(args, "-R", r.Remote)...)
}

func (r githubRepo) branch(ctx context.Context, issue, issueID string) (string, error) {
	out, err := r.gh(ctx, "pr", "list", "--state", "open", "--limit", "1000", "--json", "headRefName,isCrossRepository,closingIssuesReferences")
	if err != nil {
		return "", err
	}
	var pulls []struct {
		HeadRefName             string
		IsCrossRepository       bool
		ClosingIssuesReferences []struct{ ID string }
	}
	if err := json.Unmarshal([]byte(out), &pulls); err != nil {
		return "", err
	}
	for _, pr := range pulls {
		if pr.IsCrossRepository {
			continue
		}
		for _, ref := range pr.ClosingIssuesReferences {
			if ref.ID == issueID {
				return pr.HeadRefName, nil
			}
		}
	}
	linked := func() (string, error) {
		output, err := r.gh(ctx, "issue", "develop", "--list", issue)
		first, _, _ := strings.Cut(output, "\n")
		name, _, _ := strings.Cut(first, "\t")
		return name, err
	}
	head, err := linked()
	if head != "" || err != nil {
		return head, err
	}
	if _, err = r.gh(ctx, "issue", "develop", issue); err != nil {
		return "", fmt.Errorf("a branch from an earlier run probably exists. Check and delete it before trying again: %w", err)
	}
	head, err = linked()
	if head == "" && err == nil {
		err = fmt.Errorf("no branch for issue #%s after branch creation", issue)
	}
	return head, err
}

func prepareRun(ctx context.Context, root, issue string) (runInfo, error) {
	var run runInfo
	if err := checkRoot(ctx, root); err != nil {
		return run, err
	}
	remote, err := originURL(ctx, root)
	if err != nil {
		return run, err
	}
	repo := githubRepo{root, remote}
	out, err := repo.gh(ctx, "issue", "view", issue, "--json", "id,state")
	if err != nil {
		return run, err
	}
	var item struct{ ID, State string }
	if err := json.Unmarshal([]byte(out), &item); err != nil {
		return run, err
	}
	if item.ID == "" {
		return run, fmt.Errorf("GitHub returned no ID for issue #%s", issue)
	}
	if item.State != "OPEN" {
		return run, fmt.Errorf("issue #%s is %s", issue, strings.ToLower(item.State))
	}
	base, err := command(ctx, root, "gh", "repo", "view", remote, "--json", "defaultBranchRef", "-q", ".defaultBranchRef.name")
	if err != nil {
		return run, err
	}
	if err := checkPushed(ctx, root, base); err != nil {
		return run, err
	}
	branch, err := repo.branch(ctx, issue, item.ID)
	if err != nil {
		return run, err
	}
	if !filepath.IsLocal(branch) {
		return run, fmt.Errorf("invalid run branch %q", branch)
	}
	if _, err := command(ctx, root, "git", "check-ref-format", "--branch", branch); err != nil {
		return run, err
	}
	if _, err := command(ctx, root, "git", "fetch", "-q", "origin"); err != nil {
		return run, err
	}
	if _, err := command(ctx, root, "git", "fetch", "-q", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch); err != nil {
		return run, err
	}
	folder := root + "-worktrees"
	worktree := filepath.Join(folder, branch)
	if _, err := os.Stat(worktree); errors.Is(err, os.ErrNotExist) {
		_, err := command(ctx, root, "git", "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
		switch {
		case err == nil:
			_, err = command(ctx, root, "git", "worktree", "add", "-q", worktree, branch)
		case exitCode(err, 1):
			_, err = command(ctx, root, "git", "worktree", "add", "-q", "--no-track", "-b", branch, worktree, "origin/"+branch)
			if err == nil {
				_, err = command(ctx, root, "git", "config", "branch."+branch+".remote", "origin")
			}
			if err == nil {
				_, err = command(ctx, root, "git", "config", "branch."+branch+".merge", "refs/heads/"+branch)
			}
		}
		if err != nil {
			return run, err
		}
	} else if err != nil {
		return run, err
	}
	gitDir, err := command(ctx, root, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return run, err
	}
	info, err := command(ctx, worktree, "git", "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-toplevel", "--symbolic-full-name", "HEAD")
	if err != nil {
		return run, err
	}
	if info != strings.Join([]string{gitDir, worktree, "refs/heads/" + branch}, "\n") {
		return run, fmt.Errorf("%s is not the worktree of branch %s", worktree, branch)
	}
	override, err := command(ctx, root, "git", "config", "--get", "branch."+branch+".gh-merge-base")
	if err == nil {
		base = override
	} else if !exitCode(err, 1) {
		return run, err
	}
	ref, err := command(ctx, worktree, "git", "merge-base", "HEAD", "origin/"+base)
	return runInfo{Issue: issue, Branch: branch, BaseRef: ref, Worktree: worktree, Worktrees: folder, GitDir: gitDir, Repo: repo}, err
}

func exitCode(err error, code int) bool {
	var result *exec.ExitError
	return errors.As(err, &result) && result.ExitCode() == code
}

func checkPushed(ctx context.Context, root, base string) error {
	if _, err := command(ctx, root, "git", "fetch", "-q", "origin", base); err != nil {
		return err
	}
	if _, err := command(ctx, root, "git", "show-ref", "--verify", "--quiet", "refs/heads/"+base); err != nil {
		if exitCode(err, 1) {
			return nil
		}
		return err
	}
	count, err := command(ctx, root, "git", "rev-list", "--count", "origin/"+base+"..refs/heads/"+base)
	if err == nil && count != "0" {
		return fmt.Errorf("local %s has %s unpushed commits. Push them first: git push origin %s", base, count, base)
	}
	return err
}

func checkSkills(worktree string, phases []phase) error {
	var missing []string
	for _, p := range phases {
		tool := ".claude"
		if codexModel.MatchString(p.Lead.Name) {
			tool = ".agents"
		}
		path := filepath.Join(tool, "skills", p.Skill, "SKILL.md")
		info, err := os.Stat(filepath.Join(worktree, path))
		if filepath.Base(p.Skill) != p.Skill || p.Skill == ".." || err != nil || !info.Mode().IsRegular() {
			missing = append(missing, fmt.Sprintf("phase %s: %s", p.Name, path))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing skills in %s:\n%s\nCommit and push the installed files, or update a run branch that predates the install", worktree, strings.Join(missing, "\n"))
	}
	return nil
}
