package main

import (
	"cmp"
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
	const sshOrigin = "git@worktree.example.test:owner/repo.git"
	for _, tc := range []struct {
		name, gh, origin, blockedBy string
		allowToken, noGitHub        bool
	}{
		{name: "GitHub CLI rejection", gh: ghUnauthorized, blockedBy: "GitHub CLI authentication failed for enterprise.example.test/owner/repo"},
		{name: "missing login", gh: ghMissingLogin, blockedBy: "gh auth login --hostname enterprise.example.test"},
		{name: "SSH key may need a passphrase", gh: ghSuccess},
		{name: "explicit SSH URL", gh: ghSuccess, origin: "ssh://git@worktree.example.test/owner/repo.git"},
		{name: "filtered token", gh: "if [ -z \"$PRIVATE_CREDENTIAL\" ]; then \n" + ghUnauthorized + "fi\n", blockedBy: "GitHub CLI authentication failed"},
		{name: "allowed token", gh: "if [ -z \"$PRIVATE_CREDENTIAL\" ]; then \n" + ghUnauthorized + "fi\n", allowToken: true},
		{name: "inconclusive", gh: "echo 'received HTTP 401 while connecting to proxy' >&2\nexit 1\n"},
		{name: "unrelated launch", gh: ghUnauthorized, noGitHub: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sshCalled := filepath.Join(t.TempDir(), "ssh-called")
			put(t, filepath.Join(dir, "ssh"), "#!/bin/sh\ntouch "+quoteArg(sshCalled)+"\necho 'git@worktree.example.test: Permission denied (publickey).' >&2\nexit 255\n", 0o755)
			gitTest(t, worktree, "config", "remote.origin.url", cmp.Or(tc.origin, sshOrigin))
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
			if _, err := os.Stat(sshCalled); !os.IsNotExist(err) {
				t.Fatal("startup attempted SSH without an interactive terminal")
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
				if err != nil || string(out) != "MODEL_STARTED\n" {
					t.Fatalf("launch = %q, %v, want model startup", out, err)
				}
			} else if err == nil || !strings.Contains(string(out), "git authentication failed for origin ("+strings.TrimPrefix(server.URL, "http://")+"/owner/repo.git)") || strings.Contains(string(out), "MODEL_STARTED") || strings.Contains(string(out), "fixture-secret") {
				t.Fatalf("launch = %q, %v, want sanitized Git authentication failure before model startup", out, err)
			}
		})
	}
}
