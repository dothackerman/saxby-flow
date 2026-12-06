package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReadEnvConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "env.md")
	const good = "# Environment\r\n    ignored=value\r\n    \tignored too\n \t# comment\n\t \n\tJAVA_HOME \t\r\nGOPRIVATE\nJAVA_HOME\n HOME\nLC_TEST\nHOME\nHC_TEST\nXDG_TEST\n_name2"
	for _, tc := range []struct {
		name, source string
		want         []string
		wantError    string
	}{
		{name: "missing"},
		{name: "no names", source: "# heading\n    indented sample"},
		{name: "names", source: good, want: []string{"JAVA_HOME", "GOPRIVATE", "HOME", "LC_TEST", "HC_TEST", "XDG_TEST", "_name2"}},
		{
			name: "invalid", source: "\ufeff# heading\nFOO=secret\nexport FOO\nLC_*\n9FOO\nÉ\n\t    invalid text\nFOO\r\r",
			wantError: "\nline 1: expected a name\nline 2: expected a name\nline 3: expected a name\nline 4: expected a name\nline 5: expected a name\nline 6: expected a name\nline 7: expected a name\nline 8: expected a name",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.source != "" {
				put(t, path, tc.source, 0o600)
			}
			got, err := readEnvConfig(path)
			if tc.wantError != "" {
				if err == nil || err.Error() != path+":"+tc.wantError {
					t.Fatalf("readEnvConfig = %q, %v", got, err)
				}
			} else if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("readEnvConfig = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestAgentEnvExec(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build sxf: %v\n%s", err, out)
	}
	testBinary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(testBinary, filepath.Join(dir, "probe")); err != nil {
		t.Fatal(err)
	}
	wantEnv := []string{
		"HOME=/home/test", "USER=test", "LOGNAME=test", "SHELL=/bin/sh", "PATH=" + dir,
		"LANG=C", "LANGUAGE=en", "LC_ALL=C", "TZ=UTC", "TMPDIR=/tmp",
		"TERM=dumb", "COLORTERM=truecolor", "TERM_PROGRAM=terminal", "TERM_PROGRAM_VERSION=1",
		"XDG_CONFIG_HOME=/config", "SSH_AUTH_SOCK=/ssh", "DBUS_SESSION_BUS_ADDRESS=unix:path=/bus",
		"HC_TERMINAL_ID=t1", "GH_TOKEN=gh", "GH_HOST=github.com", "GH_ENTERPRISE_TOKEN=ghe",
		"GH_CONFIG_DIR=/gh", "GITHUB_TOKEN=github",
		"HTTP_PROXY=http://proxy", "HTTPS_PROXY=https://proxy", "NO_PROXY=localhost",
		"http_proxy=http://proxy", "https_proxy=https://proxy", "no_proxy=localhost",
		"SSL_CERT_FILE=/cert.pem", "SSL_CERT_DIR=/certs", "NODE_EXTRA_CA_CERTS=/extra.pem",
		"MULTILINE=first\nsecond=two", "EMPTY=",
	}
	environment := slices.Concat(wantEnv, []string{
		"CLAUDE_CODE_CHILD_SESSION=1", "CLAUDE_CODE_DISABLE_TERMINAL_TITLE=1", "CLAUDECODE=1",
		"ANTHROPIC_BASE_URL=https://example.test", "AI_AGENT=1", "GIT_EDITOR=false",
		"CODEX_ACCESS_TOKEN=token", "CODEX_HOME=/ignored", "XDG=ignored", "LC=ignored", "HC=ignored",
	})
	workdir := t.TempDir()
	args := []string{"space and 'quote", "--", ""}
	command := exec.CommandContext(t.Context(), binary, append([]string{"agent-env", "MULTILINE", "EMPTY", "UNSET", "--", "probe", "-test.run=^TestAgentEnvProbe$", "--"}, args...)...)
	command.Dir, command.Env = workdir, environment
	var output strings.Builder
	command.Stdout, command.Stderr = &output, &output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	pid := command.Process.Pid
	if err := command.Wait(); err != nil {
		t.Fatalf("agent-env: %v\n%s", err, &output)
	}
	var observed agentEnvObservation
	if err := json.Unmarshal([]byte(output.String()), &observed); err != nil {
		t.Fatal(err)
	}
	slices.Sort(wantEnv)
	slices.Sort(observed.Env)
	if observed.PID != pid || !slices.Equal(observed.Args, args) || !slices.Equal(observed.Env, wantEnv) {
		t.Fatalf("got PID %d, args %q and env %q, want PID %d, args %q and env %q", observed.PID, observed.Args, observed.Env, pid, args, wantEnv)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"EMPTY", "BAD=secret", "--", "probe"}, "agent-env: argument 2: expected a name\n"},
		{[]string{"probe"}, "usage: sxf agent-env [NAME…] -- program [args…]\n"},
		{[]string{"EMPTY", "--"}, "usage: sxf agent-env [NAME…] -- program [args…]\n"},
		{[]string{"--", "missing-agent"}, "exec: \"missing-agent\": executable file not found in $PATH\n"},
	} {
		command := exec.CommandContext(t.Context(), binary, append([]string{"agent-env"}, tc.args...)...)
		command.Dir, command.Env = workdir, environment
		if out, err := command.CombinedOutput(); err == nil || string(out) != tc.want {
			t.Errorf("agent-env %q = %q, %v, want %q", tc.args, out, err, tc.want)
		}
	}
}

type agentEnvObservation struct {
	PID       int
	Args, Env []string
}

func TestAgentEnvProbe(t *testing.T) {
	if os.Args[0] != "probe" {
		return
	}
	observation := agentEnvObservation{PID: os.Getpid(), Args: os.Args[3:], Env: os.Environ()}
	encoded, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	newTerminalOutput(time.Now).plain(string(encoded))
	os.Exit(0)
}
