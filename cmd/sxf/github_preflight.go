package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

var githubProject = regexp.MustCompile(`^/[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`)

const rejectedCredential = "credential-rejected"

const probeGitCredentials = `!f() {
  case "$1" in
    get)
      unset GIT_CONFIG_PARAMETERS
      exec git -c credential.interactive=false credential fill
      ;;
    erase) : > ` + rejectedCredential + ` ;;
  esac
}; f`

type githubPreflight struct{ repo, worktree string }

func (p githubPreflight) args() []string {
	if target := githubRepositoryTarget(p.repo); target != "" {
		return []string{"--github", "https://" + target, "--github-worktree", p.worktree}
	}
	return nil
}

func httpProject(repo string) *url.URL {
	u, err := url.Parse(repo)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || !githubProject.MatchString(u.Path) {
		return nil
	}
	return u
}

func githubRepositoryTarget(repo string) string {
	u := httpProject(repo)
	if u == nil {
		return ""
	}
	return u.Hostname() + u.Path
}

func (p githubPreflight) checkAuthentication(env []string, binDir string) error {
	target := githubRepositoryTarget(p.repo)
	if target == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), launchTimeout)
	defer cancel()
	env = preflightEnvironment(env)
	host, project, _ := strings.Cut(target, "/")
	cmd := preflightCommand(ctx, env, binDir, "gh", "api", "--hostname", host, "--include", "repos/"+project)
	response, err := cmd.Output()
	if exit, failed := errors.AsType[*exec.ExitError](err); failed && ctx.Err() == nil {
		status, _, _ := strings.Cut(string(response), "\n")
		fields := strings.Fields(status)
		unauthorized := len(fields) > 1 && strings.HasPrefix(fields[0], "HTTP/") && fields[1] == "401"
		missingLogin := strings.HasPrefix(string(exit.Stderr), "To get started with GitHub CLI, please run:  gh auth login\n")
		if unauthorized || missingLogin {
			return fmt.Errorf("GitHub CLI authentication failed for %s. Sign in with gh auth login --hostname %s or correct the agent's credentials", target, host)
		}
	}
	return p.checkGitHTTP(ctx, env, binDir)
}

func gitConfigOverridden(env []string) bool {
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE",
			"GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM":
			return true
		}
	}
	return false
}

func (p githubPreflight) checkGitHTTP(ctx context.Context, env []string, binDir string) error {
	if p.worktree == "" || gitConfigOverridden(env) {
		return nil
	}
	worktreeConfig := func(option, key string) ([]byte, error) {
		cmd := preflightCommand(ctx, env, binDir, "git", "-c", "credential.interactive=false", "config", "--null", option, key)
		cmd.Dir = p.worktree
		return cmd.Output()
	}
	remote, err := worktreeConfig("--get-all", "remote.origin.url")
	if err != nil {
		return nil
	}
	remoteURL := strings.TrimSuffix(string(remote), "\x00")
	origin := httpProject(remoteURL)
	if origin == nil || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) || strings.ContainsRune(home, filepath.ListSeparator) {
		return nil
	}
	dir, err := emptyFolderWithOnlyUserConfigAbove(home)
	if err != nil {
		return nil
	}
	defer func() { _ = os.RemoveAll(dir) }()
	isolatedEnv := append(slices.Clip(env), "GIT_CEILING_DIRECTORIES="+home)
	isolatedGit := func(args ...string) ([]byte, error) {
		cmd := preflightCommand(ctx, isolatedEnv, binDir, "git", append([]string{"-c", "credential.interactive=false"}, args...)...)
		cmd.Dir = dir
		return cmd.Output()
	}
	const transportSettings = `^(credential\.|http\.|core\.askpass$|url\..*\.insteadof$|remote\.origin\.(proxy|proxyauthmethod|uploadpack|vcs)$)`
	settings, err := worktreeConfig("--get-regexp", transportSettings)
	if err != nil {
		return nil
	}
	isolatedSettings, err := isolatedGit("config", "--null", "--get-regexp", transportSettings)
	if err != nil || !bytes.Equal(isolatedSettings, settings) {
		return nil
	}
	resolved, err := isolatedGit("ls-remote", "--get-url", "--", remoteURL)
	if err != nil || string(resolved) != remoteURL+"\n" {
		return nil
	}
	_, err = isolatedGit("-c", "credential.helper=", "-c", "credential.helper="+probeGitCredentials,
		"ls-remote", "--exit-code", "--", remoteURL, "HEAD")
	if err == nil || ctx.Err() != nil {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, rejectedCredential)); err == nil {
		return fmt.Errorf("git authentication failed for origin (%s). Correct the Git credentials used by the agent", origin.Host+origin.Path)
	}
	return nil
}

func preflightEnvironment(env []string) []string {
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return strings.HasPrefix(name, "GIT_TRACE") || name == "GH_DEBUG" || name == "GH_REFRESH_LOG_PATH" || name == "GIT_CURL_VERBOSE"
	})
	return append(env, "LC_ALL=C", "NO_COLOR=1", "GH_PROMPT_DISABLED=1", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=false", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never",
		"GIT_TRACE2=0", "GIT_TRACE2_EVENT=0", "GIT_TRACE2_PERF=0")
}

func preflightCommand(ctx context.Context, env []string, binDir, name string, args ...string) *exec.Cmd {
	program, err := exec.LookPath(filepath.Join(binDir, name))
	if err != nil {
		program = name
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	return cmd
}
