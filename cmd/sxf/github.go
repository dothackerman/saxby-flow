package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type githubRepo struct{ Dir, Remote, URL string }

type runBranch struct{ Name, Source string }

func (r githubRepo) gh(ctx context.Context, args ...string) (string, error) {
	return command(ctx, r.Dir, "gh", append(args, "-R", r.Remote)...)
}

func (r githubRepo) branch(ctx context.Context, issue, issueID string) (runBranch, error) {
	out, err := r.gh(ctx, "pr", "list", "--state", "open", "--limit", "1000", "--json", "number,author,headRefName,isCrossRepository,closingIssuesReferences")
	if err != nil {
		return runBranch{}, err
	}
	var pulls []struct {
		Number                  int
		Author                  struct{ Login string }
		HeadRefName             string
		IsCrossRepository       bool
		ClosingIssuesReferences []struct{ ID string }
	}
	if err := json.Unmarshal([]byte(out), &pulls); err != nil {
		return runBranch{}, err
	}
	for _, pr := range pulls {
		if pr.IsCrossRepository {
			continue
		}
		for _, ref := range pr.ClosingIssuesReferences {
			if ref.ID == issueID {
				return runBranch{pr.HeadRefName, fmt.Sprintf("the branch of pull request #%d by %s", pr.Number, pr.Author.Login)}, nil
			}
		}
	}
	linked := func() (runBranch, error) {
		output, err := r.gh(ctx, "issue", "develop", "--list", issue)
		for line := range strings.SplitSeq(output, "\n") {
			if name, url, _ := strings.Cut(line, "\t"); name != "" && url == r.URL+"/tree/"+name {
				return runBranch{name, "a branch linked to issue #" + issue}, err
			}
		}
		return runBranch{}, err
	}
	head, err := linked()
	if head.Name != "" || err != nil {
		return head, err
	}
	if _, err = r.gh(ctx, "issue", "develop", issue); err != nil {
		return runBranch{}, fmt.Errorf("a branch from an earlier run probably exists. Check and delete it before trying again: %w", err)
	}
	head, err = linked()
	if head.Name == "" && err == nil {
		err = fmt.Errorf("no branch for issue #%s after branch creation", issue)
	}
	return head, err
}

func (r githubRepo) checkWorkflow(ctx context.Context, inv invocation, issueID string, out *terminalOutput) error {
	const query = `query($issueID: ID!) {
		node(id: $issueID) {
			... on Issue {
				parent { number url }
				subIssues(first: 1) { totalCount }
			}
		}
	}`
	project, err := url.Parse(r.URL)
	if err != nil || project.Hostname() == "" {
		return fmt.Errorf("cannot look up GitHub relationships for issue #%s: invalid repository URL %q", inv.Issue, r.URL)
	}
	result, err := command(ctx, r.Dir, "gh", "api", "graphql", "--hostname", project.Hostname(), "-f", "query="+query, "-f", "issueID="+issueID)
	if err != nil {
		return fmt.Errorf("cannot look up GitHub relationships for issue #%s: %w", inv.Issue, err)
	}
	var relationships struct {
		Data struct {
			Node struct {
				Parent    json.RawMessage
				SubIssues struct{ TotalCount *int }
			}
		}
	}
	if err := json.Unmarshal([]byte(result), &relationships); err != nil {
		return fmt.Errorf("cannot read GitHub relationships for issue #%s: %w", inv.Issue, err)
	}
	issue := relationships.Data.Node
	if len(issue.Parent) == 0 || issue.SubIssues.TotalCount == nil || *issue.SubIssues.TotalCount < 0 {
		return fmt.Errorf("GitHub returned incomplete relationships for issue #%s", inv.Issue)
	}
	var parent *struct {
		Number int
		URL    string
	}
	if err := json.Unmarshal(issue.Parent, &parent); err != nil {
		return fmt.Errorf("cannot read GitHub parent for issue #%s: %w", inv.Issue, err)
	}
	if parent != nil && (parent.Number <= 0 || parent.URL == "") {
		return fmt.Errorf("GitHub returned an incomplete parent for issue #%s", inv.Issue)
	}
	hasSubIssues := *issue.SubIssues.TotalCount > 0
	switch {
	case inv.Kind == "ticket" && hasSubIssues:
		return fmt.Errorf("issue #%s has sub-issues. Use sxf spec %s", inv.Issue, inv.Issue)
	case inv.Kind == "spec" && !hasSubIssues:
		return fmt.Errorf("issue #%s has no sub-issues. Use sxf ticket %s", inv.Issue, inv.Issue)
	case inv.Kind == "ticket" && parent != nil:
		out.plainError(fmt.Errorf("WARNING: issue #%s has parent issue #%d (%s). This ticket will run individually", inv.Issue, parent.Number, parent.URL))
	}
	return nil
}

func prepareRun(ctx context.Context, root string, inv invocation, recordedResume bool, out *terminalOutput) (runInfo, error) {
	var run runInfo
	issue := inv.Issue
	out.say("run #%s: reading %s #%s and the repo on GitHub", issue, inv.Kind, issue)
	if err := checkRoot(ctx, root); err != nil {
		return run, err
	}
	remote, err := originURL(ctx, root)
	if err != nil {
		return run, err
	}
	repo := githubRepo{Dir: root, Remote: remote}
	response, err := repo.gh(ctx, "issue", "view", issue, "--json", "id,state")
	if err != nil {
		return run, err
	}
	var item struct{ ID, State string }
	if err := json.Unmarshal([]byte(response), &item); err != nil {
		return run, err
	}
	if item.ID == "" {
		return run, fmt.Errorf("GitHub returned no ID for issue #%s", issue)
	}
	if item.State != "OPEN" {
		return run, fmt.Errorf("issue #%s is %s", issue, strings.ToLower(item.State))
	}
	response, err = command(ctx, root, "gh", "repo", "view", remote, "--json", "defaultBranchRef,url")
	if err != nil {
		return run, err
	}
	var project struct {
		URL              string
		DefaultBranchRef struct{ Name string }
	}
	if err := json.Unmarshal([]byte(response), &project); err != nil {
		return run, err
	}
	base := project.DefaultBranchRef.Name
	if base == "" {
		return run, fmt.Errorf("%s has no default branch on GitHub. Push a first commit to it, then start the run again", remote)
	}
	repo.URL = project.URL
	if !recordedResume {
		if err := repo.checkWorkflow(ctx, inv, item.ID, out); err != nil {
			return run, err
		}
	}
	out.say("run #%s: checking that %s is pushed", issue, base)
	if err := checkPushed(ctx, root, base); err != nil {
		return run, err
	}
	out.say("run #%s: finding or creating the run branch on GitHub", issue)
	found, err := repo.branch(ctx, issue, item.ID)
	if err != nil {
		return run, err
	}
	out.say("run #%s: fetching and preparing the run worktree", issue)
	branch := found.Name
	if !filepath.IsLocal(branch) {
		return run, fmt.Errorf("invalid run branch %q", branch)
	}
	if _, err := command(ctx, root, "git", "check-ref-format", "--branch", branch); err != nil {
		return run, err
	}
	if _, err := command(ctx, root, "git", "fetch", "-q", "origin"); err != nil {
		return run, err
	}
	if err := fetchBranch(ctx, root, branch); err != nil {
		return run, err
	}
	folder := filepath.Join(root+"-worktrees", issue)
	worktree := filepath.Join(folder, branch)
	if _, err := os.Stat(worktree); errors.Is(err, os.ErrNotExist) {
		_, err := command(ctx, root, "git", "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
		switch {
		case err == nil:
			_, err = command(ctx, root, "git", "worktree", "add", "-q", worktree, branch)
		case exitCode(err, 1):
			err = checkAdopt(ctx, root, base, found, inv)
			if err == nil {
				_, err = command(ctx, root, "git", "worktree", "add", "-q", "--no-track", "-b", branch, worktree, "origin/"+branch)
			}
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
		_, err = command(ctx, root, "git", "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+base)
		if exitCode(err, 1) {
			err = fetchBranch(ctx, root, base)
		}
		if err != nil {
			return run, err
		}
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

func fetchBranch(ctx context.Context, root, branch string) error {
	_, err := command(ctx, root, "git", "fetch", "-q", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch)
	return err
}

func checkAdopt(ctx context.Context, root, base string, branch runBranch, inv invocation) error {
	commits := "origin/" + base + "..origin/" + branch.Name
	count, err := command(ctx, root, "git", "rev-list", "--count", commits)
	if err != nil || count == "0" || inv.Adopt {
		return err
	}
	return fmt.Errorf("run branch %s is %s. It has work that is not in %s (commits: %s), and sxf has not used it on this computer.\n"+
		"Agents follow the instructions in a run branch. Read the commits first: git log %s\n"+
		"Then start the run with --adopt: sxf %s %s --adopt",
		branch.Name, branch.Source, base, count, quoteArg(commits), inv.Kind, inv.Issue)
}

func checkPushed(ctx context.Context, root, base string) error {
	if err := fetchBranch(ctx, root, base); err != nil {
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
