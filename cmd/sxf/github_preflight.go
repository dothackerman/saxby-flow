package main

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
)

func checkGitHubAuthentication(ctx context.Context, env []string, repo, gitDir string) error {
	u, err := url.Parse(repo)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	cmd := exec.CommandContext(ctx, "gh", "api", "--hostname", u.Hostname(), "repos"+u.EscapedPath())
	cmd.Env = append(env, "GH_PROMPT_DISABLED=1", "GIT_TERMINAL_PROMPT=0", "SSH_ASKPASS_REQUIRE=never")
	output, err := cmd.CombinedOutput()
	if err != nil && (strings.Contains(string(output), "HTTP 401") || strings.Contains(string(output), "To get started with GitHub CLI, please run:  gh auth login")) {
		return fmt.Errorf("GitHub CLI authentication failed for %s; sign in with gh auth login or correct the agent's credentials", u.Hostname()+u.Path)
	}
	args := []string{}
	if gitDir != "" {
		args = append(args, "--git-dir", gitDir)
	}
	args = append(args, "ls-remote", "--exit-code", "origin", "HEAD")
	git := exec.CommandContext(ctx, "git", args...)
	git.Env = append(env, "GIT_TERMINAL_PROMPT=0", "SSH_ASKPASS_REQUIRE=never")
	output, err = git.CombinedOutput()
	if err != nil {
		message := strings.ToLower(string(output))
		if strings.Contains(message, "authentication failed") || strings.Contains(message, "permission denied (publickey)") || strings.Contains(message, "could not read username") {
			return fmt.Errorf("git authentication failed for origin (%s); correct the Git credentials or SSH login used by the agent", u.Hostname()+u.Path)
		}
	}
	return nil
}
