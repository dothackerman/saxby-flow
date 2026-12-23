package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentLaunchStopsOnGitHubAuthenticationFailure(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	put(t, filepath.Join(dir, "gh"), "#!/bin/sh\necho 'HTTP 401: Bad credentials' >&2\nexit 1\n", 0o755)
	put(t, filepath.Join(dir, "model"), "#!/bin/sh\necho MODEL_STARTED\n", 0o755)
	cmd := exec.CommandContext(t.Context(), binary, "agent-env", "--github", "https://github.com/owner/repo", "--", "model")
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "GitHub CLI") || !strings.Contains(string(out), "github.com/owner/repo") || strings.Contains(string(out), "MODEL_STARTED") {
		t.Fatalf("launch = %q, %v", out, err)
	}
}

func TestAgentLaunchStopsOnGitAuthenticationFailure(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	put(t, filepath.Join(dir, "gh"), "#!/bin/sh\nexit 0\n", 0o755)
	put(t, filepath.Join(dir, "git"), "#!/bin/sh\necho 'fatal: Authentication failed for remote' >&2\nexit 128\n", 0o755)
	put(t, filepath.Join(dir, "model"), "#!/bin/sh\necho MODEL_STARTED\n", 0o755)
	cmd := exec.CommandContext(t.Context(), binary, "agent-env", "--github", "https://github.com/owner/repo", "--", "model")
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "git authentication") || strings.Contains(string(out), "MODEL_STARTED") {
		t.Fatalf("launch = %q, %v", out, err)
	}
}

func TestAgentLaunchUsesFilteredEnvironmentForGitHub(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	put(t, filepath.Join(dir, "gh"), "#!/bin/sh\nif [ \"${PRIVATE_CREDENTIAL-unset}\" = unset ]; then echo 'HTTP 401' >&2; exit 1; fi\n", 0o755)
	put(t, filepath.Join(dir, "git"), "#!/bin/sh\nexit 0\n", 0o755)
	put(t, filepath.Join(dir, "model"), "#!/bin/sh\necho MODEL_STARTED\n", 0o755)
	for _, tc := range []struct {
		name    string
		args    []string
		started bool
	}{
		{"filtered", nil, false}, {"allowed", []string{"PRIVATE_CREDENTIAL"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"agent-env"}, tc.args...)
			args = append(args, "--github", "https://github.com/owner/repo", "--", "model")
			cmd := exec.CommandContext(t.Context(), binary, args...)
			cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "PRIVATE_CREDENTIAL=secret"}
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.started || strings.Contains(string(out), "MODEL_STARTED") != tc.started || strings.Contains(string(out), "secret") {
				t.Fatalf("launch = %q, %v", out, err)
			}
		})
	}
}

func TestAgentLaunchContinuesWhenChecksAreInconclusive(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	put(t, filepath.Join(dir, "gh"), "#!/bin/sh\necho 'network unavailable' >&2\nexit 1\n", 0o755)
	put(t, filepath.Join(dir, "git"), "#!/bin/sh\necho 'connection refused' >&2\nexit 1\n", 0o755)
	put(t, filepath.Join(dir, "model"), "#!/bin/sh\necho MODEL_STARTED\n", 0o755)
	cmd := exec.CommandContext(t.Context(), binary, "agent-env", "--github", "https://github.com/owner/repo", "--", "model")
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "MODEL_STARTED") {
		t.Fatalf("launch = %q, %v", out, err)
	}
}

func TestAgentAuthenticationFailureReachesSupervisor(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", labels: map[string]string{labelLead: "true"}})
	socket := hc.serveCLI(t, dir)
	put(t, filepath.Join(dir, "gh"), "#!/bin/sh\necho 'HTTP 401' >&2\nexit 1\n", 0o755)
	put(t, filepath.Join(dir, "model"), "#!/bin/sh\necho MODEL_STARTED\n", 0o755)
	cmd := exec.CommandContext(t.Context(), binary, "agent-env", "--github", "https://github.com/owner/repo", "--", "model")
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "SXF_TEST_HC_SOCKET=" + socket, "HC_TERMINAL_ID=lead"}
	out, err := cmd.CombinedOutput()
	if err == nil || strings.Contains(string(out), "MODEL_STARTED") {
		t.Fatalf("launch = %q, %v", out, err)
	}
	lead, err := hc.client().get(t.Context(), "lead")
	if err != nil {
		t.Fatal(err)
	}
	stop := reportedVerdict(lead)
	if stop == nil {
		t.Fatal("supervisor did not receive a verdict")
	}
	report := stop.report(runInfo{Kind: "ticket", Issue: "7"}, "implement", "lead").Error()
	if !strings.Contains(report, "GitHub CLI authentication failed for github.com/owner/repo") || !strings.Contains(report, "gh auth login") {
		t.Fatalf("supervisor report = %q", report)
	}
}

func TestAgentChecksRunRemoteFromAnotherDirectory(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	put(t, filepath.Join(dir, "gh"), "#!/bin/sh\nexit 0\n", 0o755)
	put(t, filepath.Join(dir, "git"), "#!/bin/sh\nif [ \"$1\" = --git-dir ] && [ \"$2\" = /run/git ]; then exit 0; fi\necho 'authentication failed' >&2\nexit 1\n", 0o755)
	put(t, filepath.Join(dir, "model"), "#!/bin/sh\necho MODEL_STARTED\n", 0o755)
	cmd := exec.CommandContext(t.Context(), binary, "agent-env", "--github", "https://github.com/owner/repo", "--github-git-dir", "/run/git", "--", "model")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "MODEL_STARTED") {
		t.Fatalf("launch = %q, %v", out, err)
	}
}
