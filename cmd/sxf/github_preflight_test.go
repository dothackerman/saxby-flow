package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const acceptedGitRemote = `
test "$1 $2" = '-c credential.interactive=false' || exit 1
shift 2
if [ "$1 $2 $3" = 'remote get-url origin' ]; then
  echo git@worktree.example.test:owner/repo.git
  exit 0
fi
test "$*" = 'ls-remote --exit-code origin HEAD' || exit 1
`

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
	const gitRejection = "echo 'git@worktree.example.test: Permission denied (publickey).' >&2\nexit 128\n"
	put(t, filepath.Join(worktree, "model"), "#!/bin/sh\necho "+modelMarker+"\n", 0o755)
	put(t, filepath.Join(amb, "gh"), "#!/bin/sh\n"+ghSuccess, 0o755)
	for _, tc := range []struct {
		name, gh, git, blockedBy string
		allowToken, noGitHub     bool
	}{
		{name: "GitHub CLI rejection", gh: ghUnauthorized, blockedBy: "GitHub CLI authentication failed for enterprise.example.test/owner/repo"},
		{name: "missing login", gh: ghMissingLogin, blockedBy: "gh auth login --hostname enterprise.example.test"},
		{name: "Git rejection", gh: ghSuccess, git: gitRejection, blockedBy: "git authentication failed for origin (worktree.example.test/owner/repo.git)"},
		{name: "saved login", gh: ghSuccess},
		{name: "filtered token", gh: "if [ -z \"$PRIVATE_CREDENTIAL\" ]; then \n" + ghUnauthorized + "fi\n", blockedBy: "GitHub CLI authentication failed"},
		{name: "allowed token", gh: "if [ -z \"$PRIVATE_CREDENTIAL\" ]; then \n" + ghUnauthorized + "fi\n", allowToken: true},
		{name: "inconclusive", gh: "echo 'received HTTP 401 while connecting to proxy' >&2\nexit 1\n", git: "echo 'connection refused' >&2\nexit 128\n"},
		{name: "unrelated launch", gh: ghUnauthorized, git: gitRejection, noGitHub: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			put(t, filepath.Join(dir, "gh"), `#!/bin/sh
test "$*" = 'api --hostname enterprise.example.test --include repos/owner/repo' || exit 1
test "$GH_PROMPT_DISABLED" = 1 || exit 1
`+tc.gh, 0o755)
			put(t, filepath.Join(dir, "git"), `#!/bin/sh
test "$GIT_ASKPASS $GIT_TERMINAL_PROMPT $SSH_ASKPASS_REQUIRE" = 'false 0 never' || exit 1
test "$PWD" = `+quoteArg(worktree)+` || exit 1
`+acceptedGitRemote+tc.git, 0o755)
			args := []string{"agent-env"}
			if tc.allowToken {
				args = append(args, "PRIVATE_CREDENTIAL")
			}
			if !tc.noGitHub {
				args = append(args, "--github", target, "--github-worktree", worktree)
			}
			cmd := exec.CommandContext(t.Context(), binary, append(args, "--", filepath.Join(worktree, "model"))...)
			cmd.Dir = amb
			cmd.Env = []string{"PATH=" + amb + ":/usr/bin:/bin", "PRIVATE_CREDENTIAL=fixture-secret"}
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

func TestAgentGitPreflightOnlyLooksUpSavedCredentials(t *testing.T) {
	dir := realTempDir(t)
	binary := filepath.Join(dir, "bin", "sxf")
	put(t, filepath.Join(dir, "bin", "gh"), "#!/bin/sh\nexit 0\n", 0o755)
	buildSxf(t, binary)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	gitTest(t, dir, "init", "-q")
	gitTest(t, dir, "remote", "add", "origin", server.URL+"/owner/repo.git")
	operations := filepath.Join(dir, "credential-operations")
	helper := filepath.Join(dir, "credential-helper")
	put(t, helper, "#!/bin/sh\nprintf '%s\\n' \"$1\" >> "+quoteArg(operations)+"\nprintf 'username=fixture-user\\npassword=fixture-secret\\n'\n", 0o755)
	gitTest(t, dir, "config", "--local", "credential.helper", "!"+quoteArg(helper))
	model := filepath.Join(dir, "model")
	put(t, model, "#!/bin/sh\necho MODEL_STARTED\n", 0o755)
	cmd := exec.CommandContext(t.Context(), binary, "agent-env", "--github", "https://github.com/owner/repo", "--github-worktree", dir, "--", model)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "git authentication failed for origin") || strings.Contains(string(out), "MODEL_STARTED") || strings.Contains(string(out), "fixture-secret") {
		t.Fatalf("launch = %q, %v, want sanitized Git authentication failure before model startup", out, err)
	}
	got, err := os.ReadFile(operations)
	if err != nil || string(got) != "get\n" {
		t.Fatalf("credential helper operations = %q, %v, want only get", got, err)
	}
}
