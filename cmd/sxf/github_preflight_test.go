package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestAgentLaunchGitHubAuthentication(t *testing.T) {
	dir := realTempDir(t)
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	amb, worktree := filepath.Join(dir, "bin"), filepath.Join(dir, "worktree")
	const target = "https://enterprise.example.test/owner/repo"
	const modelMarker = "MODEL_STARTED"
	const ghUnauthorized = "printf 'HTTP/2 401 Unauthorized\\r\\n'\necho 'gh: Bad credentials (HTTP 401)' >&2\nexit 1\n"
	const ghSuccess = "printf 'HTTP/2 200 OK\\r\\n'\n"
	const ghMissingLogin = "echo 'To get started with GitHub CLI, please run:  gh auth login' >&2\nexit 4\n"
	put(t, filepath.Join(worktree, "model"), "#!/bin/sh\necho "+modelMarker+"\n", 0o755)
	put(t, filepath.Join(amb, "gh"), "#!/bin/sh\n"+ghSuccess, 0o755)
	gitTest(t, worktree, "init", "-q")
	put(t, filepath.Join(dir, "ssh"), "#!/bin/sh\nexit 255\n", 0o755)
	gitTest(t, worktree, "config", "remote.origin.url", "git@worktree.example.test:owner/repo.git")
	for _, tc := range []struct {
		name, gh, blockedBy, warning string
		allowToken, noGitHub         bool
	}{
		{name: "GitHub CLI rejection", gh: ghUnauthorized, blockedBy: "GitHub CLI authentication failed for enterprise.example.test/owner/repo"},
		{name: "missing login", gh: ghMissingLogin, blockedBy: "gh auth login --hostname enterprise.example.test"},
		{name: "saved login", gh: ghSuccess},
		{name: "filtered token", gh: "if [ -z \"$PRIVATE_CREDENTIAL\" ]; then \n" + ghUnauthorized + "fi\n", blockedBy: "GitHub CLI authentication failed"},
		{name: "allowed token", gh: "if [ -z \"$PRIVATE_CREDENTIAL\" ]; then \n" + ghUnauthorized + "fi\n", allowToken: true},
		{name: "inconclusive", gh: "echo 'received HTTP 401 while connecting to proxy' >&2\nexit 1\n", warning: "GitHub CLI access is unconfirmed"},
		{name: "unrelated launch", gh: ghUnauthorized, noGitHub: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			put(t, filepath.Join(dir, "gh"), `#!/bin/sh
test "$*" = 'api --hostname enterprise.example.test --include repos/owner/repo' || exit 1
test "$GH_PROMPT_DISABLED" = 1 || exit 1
`+tc.gh, 0o755)
			args := []string{"agent-env"}
			if tc.allowToken {
				args = append(args, "PRIVATE_CREDENTIAL")
			}
			if !tc.noGitHub {
				args = append(args, "--github", target, "--github-worktree", worktree)
			}
			cmd := exec.CommandContext(t.Context(), binary, append(args, "--", filepath.Join(worktree, "model"))...)
			cmd.Dir = amb
			cmd.Env = []string{"PATH=" + amb + ":/usr/bin:/bin", "HOME=" + dir, "PRIVATE_CREDENTIAL=fixture-secret"}
			out, err := cmd.CombinedOutput()
			if tc.blockedBy != "" {
				if err == nil || !strings.Contains(string(out), tc.blockedBy) || strings.Contains(string(out), modelMarker) {
					t.Fatalf("launch = %q, %v, want failure %q before model starts", out, err, tc.blockedBy)
				}
			} else if err != nil || !strings.Contains(string(out), modelMarker) {
				t.Fatalf("launch = %q, %v, want model startup", out, err)
			}
			if strings.Contains(string(out), "fixture-secret") {
				t.Fatal("startup output contained the credential")
			}
			if !strings.Contains(string(out), tc.warning) || (tc.noGitHub && string(out) != modelMarker+"\n") {
				t.Fatalf("launch = %q, want warning %q", out, tc.warning)
			}
		})
	}
}

func TestAgentSSHPreflight(t *testing.T) {
	dir := realTempDir(t)
	binary := filepath.Join(dir, "bin", "sxf")
	buildSxf(t, binary)
	put(t, filepath.Join(dir, "bin", "gh"), "#!/bin/sh\nexit 0\n", 0o755)
	worktree := filepath.Join(dir, "worktree")
	gitTest(t, dir, "init", "-q", worktree)
	gitTest(t, worktree, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "base")
	gitTest(t, worktree, "config", "http.extraHeader", "X-Fixture: HTTP-only")
	model := filepath.Join(dir, "model")
	put(t, model, `#!/bin/sh
test -z "$SSH_ASKPASS$SSH_ASKPASS_REQUIRE$GIT_SSH_COMMAND" || exit 1
echo MODEL_STARTED
`, 0o755)
	const remote = "git@worktree.example.test:owner/repo.git"
	success := "exec git upload-pack " + quoteArg(worktree)
	for _, tc := range []struct {
		name, remote, ssh, warning string
		customCommand              string
	}{
		{name: "passphrase", remote: remote, ssh: `
test "$SSH_ASKPASS_REQUIRE" = force || exit 1
reply=$("$SSH_ASKPASS" "Enter passphrase for fixture-secret") && exit 1
test -z "$reply" || exit 1
echo "Permission denied (publickey)." >&2
exit 255
`, warning: "SSH requested interaction"},
		{name: "ready key", remote: "ssh://git@worktree.example.test:2222/owner/repo.git", ssh: success},
		{name: "publickey denial without a prompt", remote: remote, ssh: "echo 'fixture-secret: Permission denied (publickey).' >&2\nexit 255", warning: "SSH access to origin is unconfirmed"},
		{name: "unreachable host", remote: remote, ssh: "exit 255", warning: "SSH access to origin is unconfirmed"},
		{name: "local SSH command", remote: remote, customCommand: "local", warning: "Git access to origin is unconfirmed"},
		{name: "custom client", remote: remote, customCommand: "global", warning: "SSH access to origin is unconfirmed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gitTest(t, worktree, "config", "remote.origin.url", tc.remote)
			home := t.TempDir()
			called := filepath.Join(home, "ssh-called")
			switch tc.customCommand {
			case "local":
				gitTest(t, worktree, "config", "core.sshCommand", "touch "+quoteArg(called))
				defer gitTest(t, worktree, "config", "--unset", "core.sshCommand")
			case "global":
				gitTest(t, dir, "config", "--file", filepath.Join(home, ".gitconfig"), "core.sshCommand", "touch "+quoteArg(called))
			}
			put(t, filepath.Join(dir, "bin", "ssh"), `#!/bin/sh
git rev-parse --git-dir >/dev/null 2>&1 && exit 1
case "$*" in
  *git@worktree.example.test*owner/repo.git*) touch `+quoteArg(called)+` ;;
  *) exit 1 ;;
esac
`+tc.ssh, 0o755)
			cmd := exec.CommandContext(t.Context(), binary, "agent-env", "--github", "https://github.com/owner/repo", "--github-worktree", worktree, "--", model)
			cmd.Dir = dir
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home}
			out, err := cmd.CombinedOutput()
			if _, statErr := os.Stat(called); tc.customCommand == "" && statErr != nil {
				t.Fatalf("SSH read missing: %v, launch = %q, %v", statErr, out, err)
			} else if tc.customCommand != "" && !os.IsNotExist(statErr) {
				t.Fatal("the probe ran a custom SSH command")
			}
			if err != nil || !strings.HasSuffix(string(out), "MODEL_STARTED\n") || strings.Contains(string(out), "fixture-secret") {
				t.Fatalf("launch = %q, %v, want sanitized output and model startup", out, err)
			}
			if !strings.Contains(string(out), tc.warning) || (tc.warning == "" && string(out) != "MODEL_STARTED\n") {
				t.Fatalf("launch = %q, want warning %q", out, tc.warning)
			}
			if probes, _ := filepath.Glob(filepath.Join(home, ".sxf-probe-*")); len(probes) > 0 {
				t.Fatal("probe folder left after startup")
			}
		})
	}
}

func TestAgentAuthenticationFailureReachesSupervisor(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	run := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	started := filepath.Join(run.bin, "model-started")
	put(t, filepath.Join(run.bin, "claude"), "#!/bin/sh\ntouch "+quoteArg(started)+"\n", 0o755)
	put(t, filepath.Join(run.bin, "agent-tools", "gh"), "#!/bin/sh\nprintf 'HTTP/2 401 Unauthorized\\r\\n'\nexit 1\n", 0o755)
	put(t, filepath.Join(run.bin, "agent-tools", "git"), "#!/bin/sh\nexit 1\n", 0o755)
	var launch sync.Once
	var agentOutput []byte
	var agentErr error
	run.hc.onCall(func(call string) {
		if !strings.HasPrefix(call, "hc wait t1 ") {
			return
		}
		launch.Do(func() {
			args := run.hc.runCommands()[0]
			cmd := run.command(run.worktree, args[0], args[1:]...)
			cmd.Env = append(cmd.Env, "HC_TERMINAL_ID=t1", "PATH="+filepath.Join(run.bin, "agent-tools")+":"+run.bin+":/usr/bin:/bin")
			agentOutput, agentErr = cmd.CombinedOutput()
			run.hc.finish("t1")
		})
	})
	out, err := run.run()
	launch.Do(func() { t.Error("the supervisor never watched the agent terminal") })
	for _, want := range []string{"lead agent stopped before model startup", "GitHub CLI authentication failed for github.com/owner/repo", "gh auth login --hostname github.com", "sxf ticket 7 --resume implement"} {
		if err == nil || !strings.Contains(out, want) {
			t.Errorf("run output = %q, %v, want failure containing %q", out, err, want)
		}
	}
	if _, err := os.Stat(started); !os.IsNotExist(err) || agentErr == nil {
		t.Fatalf("agent launch = %q, %v, with model marker error %v, want failure before model starts", agentOutput, agentErr, err)
	}
	if verdict := run.hc.term("t1").labels[labelVerdict]; verdict != "" {
		t.Errorf("lead verdict = %q, want no verdict because the model did not start", verdict)
	}
}

func TestAgentGitPreflight(t *testing.T) {
	dir := realTempDir(t)
	binary := filepath.Join(dir, "bin", "sxf")
	put(t, filepath.Join(dir, "bin", "gh"), "#!/bin/sh\nexit 0\n", 0o755)
	buildSxf(t, binary)
	checkout, worktree := filepath.Join(dir, "checkout"), filepath.Join(dir, "worktree")
	gitTest(t, dir, "init", "-q", checkout)
	gitTest(t, checkout, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "base")
	gitTest(t, checkout, "worktree", "add", "--detach", worktree)
	gitTest(t, checkout, "config", "core.sshCommand", "ssh -o IdentitiesOnly=yes")
	model := filepath.Join(dir, "model")
	put(t, model, "#!/bin/sh\necho MODEL_STARTED\n", 0o755)
	for _, tc := range []struct {
		name, source                                     string
		accept, wantLookup, wantCredentials, wantFailure bool
	}{
		{name: "shared repository helper", source: "repository"},
		{name: "agent configuration override", source: "override"},
		{name: "user credentials rejected", wantLookup: true, wantCredentials: true, wantFailure: true},
		{name: "user credentials accepted", accept: true, wantLookup: true, wantCredentials: true},
		{name: "user helper needs a prompt", source: "interactive", wantLookup: true},
		{name: "rewritten destination", source: "rewrite"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var receivedCredentials atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if user, password, ok := r.BasicAuth(); ok && user == "fixture-user" && password == "fixture-secret" {
					receivedCredentials.Store(true)
					if tc.accept {
						w.Header().Set("Content-Type", "text/plain")
						if strings.HasSuffix(r.URL.Path, "/HEAD") {
							_, _ = w.Write([]byte("ref: refs/heads/main\n"))
						} else {
							_, _ = w.Write([]byte("0123456789012345678901234567890123456789\trefs/heads/main\n"))
						}
						return
					}
				}
				w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer server.Close()
			gitTest(t, checkout, "config", "--local", "remote.origin.url", server.URL+"/owner/repo.git")
			home := t.TempDir()
			gitTest(t, home, "init", "-q")
			operations := filepath.Join(home, "credential-operations")
			helper := filepath.Join(home, "credential-helper")
			cmd := exec.CommandContext(t.Context(), binary, "agent-env", "GIT_CONFIG_GLOBAL", "--github", "https://github.com/owner/repo", "--github-worktree", worktree, "--", model)
			cmd.Dir = dir
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "XDG_CONFIG_HOME=" + home}
			config := filepath.Join(home, ".gitconfig")
			var prompt string
			switch tc.source {
			case "interactive":
				prompt = `if test "$GIT_TERMINAL_PROMPT" = 0; then
  echo "fatal: Authentication failed for 'helper login'" >&2
  exit 1
fi`
			case "repository":
				cmd.Dir = worktree
				config = filepath.Join(checkout, ".git", "config")
			case "override":
				config = filepath.Join(worktree, "config")
				cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL="+config)
			case "rewrite":
				gitTest(t, dir, "config", "--file", config, "url."+server.URL+"/other/.insteadOf", server.URL+"/owner/")
			}
			put(t, helper, `#!/bin/sh
printf '%s\n' "$1" >> `+quoteArg(operations)+`
git rev-parse --git-dir >/dev/null 2>&1 && exit 1
test "$GIT_ASKPASS $GIT_TERMINAL_PROMPT $SSH_ASKPASS_REQUIRE" = 'false 0 never' || exit 1
`+prompt+`
printf 'username=fixture-user\npassword=fixture-secret\n'
`, 0o755)
			gitTest(t, dir, "config", "--file", config, "credential.helper", "!"+quoteArg(helper))
			defer gitTest(t, dir, "config", "--file", config, "--unset", "credential.helper")
			out, err := cmd.CombinedOutput()
			got, readErr := os.ReadFile(operations)
			if tc.wantLookup {
				if readErr != nil || string(got) != "get\n" {
					t.Fatalf("credential helper operations = %q, %v, want only get", got, readErr)
				}
			} else if !os.IsNotExist(readErr) {
				t.Fatalf("credential helper operations = %q, %v, want no lookup", got, readErr)
			}
			if receivedCredentials.Load() != tc.wantCredentials {
				t.Fatalf("server received credentials = %v, want %v", receivedCredentials.Load(), tc.wantCredentials)
			}
			if !tc.wantFailure {
				warned := strings.Contains(string(out), "warning: Git access to origin is unconfirmed")
				wantWarning := !tc.accept
				if err != nil || !strings.HasSuffix(string(out), "MODEL_STARTED\n") || warned != wantWarning || strings.Contains(string(out), "fixture-secret") {
					t.Fatalf("launch = %q, %v, want model startup with warning = %t", out, err, wantWarning)
				}
			} else if err == nil || !strings.Contains(string(out), "git authentication failed for origin ("+strings.TrimPrefix(server.URL, "http://")+"/owner/repo.git)") || strings.Contains(string(out), "MODEL_STARTED") || strings.Contains(string(out), "fixture-secret") {
				t.Fatalf("launch = %q, %v, want sanitized Git authentication failure before model startup", out, err)
			}
		})
	}
}
