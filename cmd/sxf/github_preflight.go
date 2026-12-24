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

type authenticationResult struct {
	warning error
	failure error
}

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

func (p githubPreflight) checkAuthentication(env []string, binDir string) authenticationResult {
	target := githubRepositoryTarget(p.repo)
	if target == "" {
		return authenticationResult{}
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
			return authenticationResult{failure: fmt.Errorf("GitHub CLI authentication failed for %s. Sign in with gh auth login --hostname %s or correct the agent's credentials", target, host)}
		}
	}
	result := p.checkGit(ctx, env, binDir)
	if err != nil && result.failure == nil {
		result.warning = errors.Join(errors.New("warning: GitHub CLI access is unconfirmed"), result.warning)
	}
	return result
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

const sshHost = `(?:git@)?[a-zA-Z0-9][a-zA-Z0-9.-]*`

var sshOrigin = regexp.MustCompile(`^(?:ssh://` + sshHost + `(?::[0-9]+)?/|` + sshHost + `:/?)[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`)

type gitProbe struct {
	dir, binDir string
	env         []string
}

func (p gitProbe) git(ctx context.Context, args ...string) ([]byte, error) {
	cmd := preflightCommand(ctx, p.env, p.binDir, "git", append([]string{"-c", "credential.interactive=false"}, args...)...)
	cmd.Dir = p.dir
	return cmd.Output()
}

func (p githubPreflight) checkGit(ctx context.Context, env []string, binDir string) authenticationResult {
	unconfirmed := authenticationResult{warning: errors.New("warning: Git access to origin is unconfirmed")}
	if p.worktree == "" || gitConfigOverridden(env) {
		return unconfirmed
	}
	worktreeConfig := func(option, key string) ([]byte, error) {
		cmd := preflightCommand(ctx, env, binDir, "git", "-c", "credential.interactive=false", "config", "--null", option, key)
		cmd.Dir = p.worktree
		return cmd.Output()
	}
	remote, err := worktreeConfig("--get-all", "remote.origin.url")
	if err != nil {
		return unconfirmed
	}
	remoteURL := strings.TrimSuffix(string(remote), "\x00")
	origin := httpProject(remoteURL)
	ssh := sshOrigin.MatchString(remoteURL)
	if !ssh && (origin == nil || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "") {
		return unconfirmed
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) || strings.ContainsRune(home, filepath.ListSeparator) {
		return unconfirmed
	}
	dir, err := emptyFolderWithOnlyUserConfigAbove(home)
	if err != nil {
		return unconfirmed
	}
	defer func() { _ = os.RemoveAll(dir) }()
	probe := gitProbe{dir: dir, binDir: binDir, env: append(slices.Clip(env), "GIT_CEILING_DIRECTORIES="+home)}
	protocolSettings := `credential\.|http\.|core\.askpass$|remote\.origin\.(proxy|proxyauthmethod)$`
	if ssh {
		protocolSettings = `ssh\.|core\.sshcommand$`
	}
	transportSettings := `^(url\..*\.insteadof$|remote\.origin\.(uploadpack|vcs)$|` + protocolSettings + `)`
	settings, err := worktreeConfig("--get-regexp", transportSettings)
	if err != nil && !exitCode(err, 1) {
		return unconfirmed
	}
	isolatedSettings, err := probe.git(ctx, "config", "--null", "--get-regexp", transportSettings)
	if (err != nil && !exitCode(err, 1)) || !bytes.Equal(isolatedSettings, settings) {
		return unconfirmed
	}
	resolved, err := probe.git(ctx, "ls-remote", "--get-url", "--", remoteURL)
	if err != nil || string(resolved) != remoteURL+"\n" {
		return unconfirmed
	}
	if ssh {
		return probe.checkSSH(ctx, remoteURL)
	}
	return probe.checkHTTP(ctx, remoteURL, origin.Host+origin.Path)
}

func (p gitProbe) checkHTTP(ctx context.Context, remoteURL, target string) authenticationResult {
	_, err := p.git(ctx, "-c", "credential.helper=", "-c", "credential.helper="+probeGitCredentials,
		"ls-remote", "--exit-code", "--", remoteURL, "HEAD")
	if err == nil {
		return authenticationResult{}
	}
	if _, err := os.Stat(filepath.Join(p.dir, rejectedCredential)); err == nil && ctx.Err() == nil {
		return authenticationResult{failure: fmt.Errorf("git authentication failed for origin (%s). Correct the Git credentials used by the agent", target)}
	}
	return authenticationResult{warning: errors.New("warning: Git access to origin is unconfirmed")}
}

func (p gitProbe) checkSSH(ctx context.Context, remote string) authenticationResult {
	unconfirmed := authenticationResult{warning: errors.New("warning: SSH access to origin is unconfirmed. Check the connection and your SSH keys")}
	for _, entry := range p.env {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "GIT_SSH", "GIT_SSH_COMMAND", "GIT_SSH_VARIANT":
			return unconfirmed
		}
	}
	if _, err := p.git(ctx, "config", "--name-only", "--get-regexp", `^(core\.sshcommand|ssh\.variant)$`); !exitCode(err, 1) {
		return unconfirmed
	}
	askpass := filepath.Join(p.dir, "askpass")
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\n: > \"$0.requested\"\nexit 1\n"), 0o700); err != nil {
		return unconfirmed
	}
	p.env = append(p.env, "SSH_ASKPASS="+askpass, "SSH_ASKPASS_REQUIRE=force",
		"GIT_SSH_COMMAND=ssh -o StrictHostKeyChecking=yes -o UpdateHostKeys=no -o AddKeysToAgent=no")
	if _, err := p.git(ctx, "ls-remote", "--exit-code", "--", remote, "HEAD"); err == nil {
		return authenticationResult{}
	}
	if _, err := os.Stat(askpass + ".requested"); err == nil {
		return authenticationResult{warning: errors.New("warning: SSH requested interaction. Git access to origin is unconfirmed. Check whether your SSH key needs a passphrase")}
	}
	return unconfirmed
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
