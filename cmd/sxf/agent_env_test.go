package main

import (
	"encoding/json"
	"io"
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

func buildSxf(t *testing.T, binary string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build sxf: %v\n%s", err, out)
	}
}

func TestLauncherAcceptsWritableFolders(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	put(t, filepath.Join(dir, "codex"), "#!/bin/sh\nprintf '%s\\0' \"$@\"\n", 0o755)
	cmd := exec.CommandContext(t.Context(), binary, "agent-env", "ALLOWED", "--writable", `/folder with 'quotes'`, "--", "codex", "prompt")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "ALLOWED=yes"}
	out, err := cmd.CombinedOutput()
	want := "-c\x00sandbox_workspace_write.writable_roots=[\"/folder with 'quotes'\"]\x00prompt\x00"
	if err != nil || string(out) != want {
		t.Fatalf("launch = %q, %v, want %q", out, err, want)
	}
}

func TestClaudeReceivesFilteredEnvironmentOnLaunchAndRevival(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	put(t, filepath.Join(dir, "claude"), "#!/bin/sh\nprintf '%s\\0' \"$ALLOWED\" \"${SECRET-unset}\" \"$@\"\n", 0o755)
	initial := []string{binary, "agent-env", "ALLOWED", "--writable", "/path with 'quotes'", "--", "claude", "--model", "claude-test", "--disallowedTools", "Agent,Task,Workflow", "--session-id", "session", "prompt"}
	revived, err := resumeCommand(initial, "claude:session")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ argv, want []string }{
		{initial, []string{"value", "unset", "--model", "claude-test", "--disallowedTools", "Agent,Task,Workflow", "--session-id", "session", "prompt"}},
		{revived, []string{"value", "unset", "--resume", "session", "--model", "claude-test", "--disallowedTools", "Agent,Task,Workflow"}},
	} {
		cmd := exec.CommandContext(t.Context(), tc.argv[0], tc.argv[1:]...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "ALLOWED=value", "SECRET=hidden"}
		out, err := cmd.CombinedOutput()
		got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("Claude = %q, %v, want %q", got, err, tc.want)
		}
	}
}

func TestDelegationLaunchesRecordedCommands(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	dir := realTempDir(t)
	repo := filepath.Join(dir, "repo with 'quotes'")
	gitTest(t, dir, "init", "-q", repo)
	gitTest(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "base")
	run := runInfo{Issue: "7", GitDir: filepath.Join(repo, ".git"), Worktrees: filepath.Join(repo+"-worktrees", "7"), Executable: filepath.Join(dir, "sxf"), EnvNames: []string{"ALLOWED"}}
	run.Worktree = filepath.Join(run.Worktrees, "run")
	ticket := filepath.Join(run.Worktrees, "ticket")
	gitTest(t, repo, "worktree", "add", "--detach", run.Worktree)
	gitTest(t, repo, "worktree", "add", "--detach", ticket)
	buildSxf(t, run.Executable)
	put(t, filepath.Join(dir, "codex"), "#!/bin/sh\nprintf '%s\\0' \"$ALLOWED\" \"${SECRET-unset}\" \"$@\"\n", 0o755)
	hc := newFakeHC(t)
	hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	p := phase{Name: "implement", Skill: "sxf-implement", Lead: legacyModel("gpt-test", "high"), Roles: []role{{"helper", legacyModel("gpt-test", "high")}}}
	if err := hc.supervisor(discardOutput()).runPhase(t.Context(), run, p, ""); err != nil {
		t.Fatal(err)
	}
	lead := hc.runCommands()[0]
	prompt := lead[len(lead)-1]
	if err := os.MkdirAll(filepath.Join(repo, ".sxf", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	record := &runRecord{Schema: 1, Checkout: repo, Kind: "ticket", Issue: "7", Branch: "run-7", RunID: "0123456789abcdef0123456789abcdef", Version: "dev", EnvNames: []string{"ALLOWED"}, WritableFolders: []string{run.Worktrees}, Phase: p, Attempt: "fedcba9876543210fedcba9876543210"}
	if err := saveRunRecord(repo, invocation{Kind: "ticket", Issue: "7"}, record); err != nil {
		t.Fatal(err)
	}
	if err := hc.client().label(t.Context(), "t1", map[string]string{labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": repo, "sxf-kind": "ticket"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HC_TERMINAL_ID", "t1")
	hc.expect(startsIdle("t2"))
	if _, err := runAgentCommand([]string{"agent", "start", "--role", "helper", "--cwd", ticket, "inspect"}, hc.client(), discardOutput()); err != nil {
		t.Fatal(err)
	}
	sub := hc.runCommands()[1]
	sub[0] = run.Executable
	revived, err := resumeCommand(sub, codexSubTranscript)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		folder      string
		argv, roots []string
		resumed     bool
		prompt      string
	}{
		{run.Worktree, lead, []string{run.GitDir, run.Worktrees, filepath.Join(run.GitDir, "worktrees", "run")}, false, prompt},
		{ticket, sub, []string{run.GitDir, filepath.Join(run.GitDir, "worktrees", "ticket")}, false, ""},
		{ticket, revived, []string{run.GitDir, filepath.Join(run.GitDir, "worktrees", "ticket")}, true, ""},
	} {
		cmd := exec.CommandContext(t.Context(), tc.argv[0], tc.argv[1:]...)
		cmd.Dir = tc.folder
		cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "ALLOWED=value", "SECRET=hidden"}
		out, err := cmd.CombinedOutput()
		roots, _ := json.Marshal(tc.roots)
		args := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
		want := []string{"value", "unset"}
		if tc.resumed {
			want = append(want, "resume", strings.TrimPrefix(codexSubTranscript, "codex:"))
		}
		want = append(want, "-c", "sandbox_workspace_write.writable_roots="+string(roots), "--no-daemon", "--approve-for-me", "-m", "gpt-test", "-c", "model_reasoning_effort=high", "-c", "check_for_update_on_startup=false", "-c", "sandbox_workspace_write.network_access=true", "-c", "features.multi_agent=false", "-c", "features.multi_agent_v2=false", "-c", "agents.enabled=false")
		if tc.prompt != "" {
			want = append(want, tc.prompt)
		}
		if err != nil || !slices.Equal(args, want) {
			t.Errorf("launch in %s = %q, %v, want %q", tc.folder, args, err, want)
		}
	}
}

func TestAgentLaunchInLinkedWorktrees(t *testing.T) {
	dir := realTempDir(t)
	run := runInfo{Executable: filepath.Join(dir, "sxf")}
	buildSxf(t, run.Executable)
	for _, program := range []string{"codex", "claude"} {
		put(t, filepath.Join(dir, program), "#!/bin/sh\nprintf '%s\\0' \"$@\"\n", 0o755)
	}
	repo := filepath.Join(dir, `repo with "quotes"`)
	gitTest(t, dir, "init", "-q", repo)
	gitTest(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "base")
	run.GitDir = filepath.Join(repo, ".git")
	run.Worktrees = filepath.Join(repo+"-worktrees", "32")
	m := legacyModel("gpt-6.2-sol", "high")
	lead := run.leadCommand(m, "prompt", nil)
	revivedLead, err := resumeCommand(lead, codexLeadTranscript)
	if err != nil {
		t.Fatal(err)
	}
	role := run.roleCommand(m)
	revived, err := resumeCommand(role, codexSubTranscript)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"run", "ticket"} {
		gitTest(t, repo, "worktree", "add", "--detach", filepath.Join(run.Worktrees, name))
	}
	launch := func(folder string, argv []string) []string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), argv[0], argv[1:]...)
		cmd.Dir = folder
		inheritedGitDir := "GIT_DIR=" + run.GitDir
		cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), inheritedGitDir}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agent-env in %s: %v\n%s", folder, err, out)
		}
		return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	}
	other := filepath.Join(dir, "other")
	gitTest(t, dir, "init", "-q", other)
	put(t, filepath.Join(other, ".git", "commondir"), run.GitDir+"\n", 0o600)
	alias := run
	alias.GitDir = filepath.Join(dir, "alias")
	if err := os.Symlink(run.GitDir, alias.GitDir); err != nil {
		t.Fatal(err)
	}

	runDir := filepath.Join(run.Worktrees, "run")
	ticketDir := filepath.Join(run.Worktrees, "ticket")
	runGit := filepath.Join(run.GitDir, "worktrees", "run")
	ticketGit := filepath.Join(run.GitDir, "worktrees", "ticket")
	claude := launch(ticketDir, run.roleCommand(legacyModel("opus-5.5", "high")))
	if len(claude) < 2 || claude[0] != "--session-id" || !slices.Equal(claude[2:], []string{"--permission-mode", "auto", "--model", "claude-opus-5-5", "--effort", "high", "--disallowedTools", "Agent,Task,Workflow"}) {
		t.Fatalf("Claude role in ticket worktree: %q", claude)
	}
	for _, tc := range []struct {
		folder      string
		argv, roots []string
	}{
		{runDir, lead, []string{run.GitDir, run.Worktrees, runGit}},
		{runDir, revivedLead, []string{run.GitDir, run.Worktrees, runGit}},
		{runDir, role, []string{run.GitDir, runGit}},
		{ticketDir, role, []string{run.GitDir, ticketGit}},
		{ticketDir, revived, []string{run.GitDir, ticketGit}},
		{ticketDir, alias.roleCommand(m), []string{alias.GitDir, ticketGit}},
		{repo, role, []string{run.GitDir}},
		{dir, role, []string{run.GitDir}},
		{other, role, []string{run.GitDir}},
	} {
		args := launch(tc.folder, tc.argv)
		roots, _ := json.Marshal(tc.roots)
		want := "sandbox_workspace_write.writable_roots=" + string(roots)
		if !slices.Contains(args, "--approve-for-me") || !slices.Contains(args, want) {
			t.Errorf("codex args in %s = %q, want Auto-review and %q", tc.folder, args, want)
		}
	}
}

func TestAgentEnvExec(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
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
		{[]string{"probe"}, "usage: sxf agent-env [NAME | --writable FOLDER]… -- program [args…]\n"},
		{[]string{"EMPTY", "--"}, "usage: sxf agent-env [NAME | --writable FOLDER]… -- program [args…]\n"},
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

func TestLauncherStartsClaudeSubAgentWithTranscriptAndName(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t2", name: "run7-reviewer"})
	var warnings strings.Builder
	got := launchCommand(t.Context(), hc.client(), newOutput(io.Discard, &warnings, time.Now), "t2",
		[]string{"claude", "--model", "claude-opus-5-5"}, nil)
	label := hc.term("t2").labels["transcript"]
	id, claude := strings.CutPrefix(label, "claude:")
	if !claude || !claudeTranscript.MatchString(label) {
		t.Fatalf("transcript label = %q", label)
	}
	want := []string{"claude", "--session-id", id, "-n", "run7-reviewer", "--model", "claude-opus-5-5"}
	if !slices.Equal(got, want) || warnings.String() != "" {
		t.Errorf("command = %q, warnings %q, want %q", got, warnings.String(), want)
	}
}

func TestLauncherKeepsTheTranscriptTheTerminalAlreadyNames(t *testing.T) {
	hc := newFakeHC(t)
	const label = "claude:0b9e2c1a-3f4d-4e5a-9b6c-7d8e9f0a1b2c"
	hc.add(fakeTerm{address: "t1", name: "run7-implement", labels: map[string]string{"transcript": label}})
	got := launchCommand(t.Context(), hc.client(), discardOutput(), "t1", []string{"claude", "/sxf-implement #7"}, nil)
	want := []string{"claude", "--session-id", "0b9e2c1a-3f4d-4e5a-9b6c-7d8e9f0a1b2c", "-n", "run7-implement", "/sxf-implement #7"}
	if !slices.Equal(got, want) {
		t.Errorf("command = %q, want %q", got, want)
	}
	if calls := hc.calls(); !slices.Equal(calls, []string{"hc get t1 --json"}) {
		t.Errorf("calls = %q, want no label write", calls)
	}
}

func TestLauncherLeavesAResumedTranscriptAlone(t *testing.T) {
	for _, resume := range [][]string{{"--resume", "abc"}, {"--resume=abc"}, {"-r", "abc"}, {"--continue"}, {"-c"}} {
		hc := newFakeHC(t)
		hc.add(fakeTerm{address: "t2", name: "run7-reviewer"})
		command := append([]string{"claude"}, resume...)
		got := launchCommand(t.Context(), hc.client(), discardOutput(), "t2", command, nil)
		want := append([]string{"claude", "-n", "run7-reviewer"}, resume...)
		if !slices.Equal(got, want) {
			t.Errorf("command = %q, want %q", got, want)
		}
		if label := hc.term("t2").labels["transcript"]; label != "" {
			t.Errorf("%q: wrote transcript label %q", resume, label)
		}
	}
}

func sessionLauncher(t *testing.T, program string) func(string, []string) ([]string, string) {
	t.Helper()
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	put(t, filepath.Join(dir, program), "#!/bin/sh\nprintf '%s\\0' \"$@\"\n", 0o755)
	return func(existing string, args []string) ([]string, string) {
		t.Helper()
		hc := newFakeHC(t)
		hc.add(fakeTerm{address: "t2", name: "run7-reviewer", labels: map[string]string{"transcript": existing}})
		bin := t.TempDir()
		socket := hc.serveCLI(t, bin)
		cmd := exec.CommandContext(t.Context(), binary, append([]string{"agent-env", "--", program}, args...)...)
		cmd.Env = []string{"PATH=" + dir + ":" + bin + ":" + os.Getenv("PATH"), "HC_TERMINAL_ID=t2", "SXF_TEST_HC_SOCKET=" + socket, "GORACE=atexit_sleep_ms=0"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("launch Pi: %v, %s", err, out)
		}
		return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), hc.term("t2").labels["transcript"]
	}
}

func TestLauncherPreservesEmptyClaudeTranscript(t *testing.T) {
	launch := sessionLauncher(t, "claude")
	got, label := launch("claude:", []string{"prompt"})
	if label != "claude:" || !slices.Equal(got, []string{"-n", "run7-reviewer", "prompt"}) {
		t.Errorf("Claude command = %q, transcript = %q", got, label)
	}
}

func TestLauncherStartsPiWithTranscriptAndName(t *testing.T) {
	launch := sessionLauncher(t, "pi")
	for _, existing := range []string{"", "pi:0b9e2c1a-3f4d-4e5a-9b6c-7d8e9f0a1b2c"} {
		command := []string{"--model", "qwen3:32b"}
		name := []string{"-n", "run7-reviewer"}
		if existing != "" {
			command = append(command, "--name=Custom")
			name = nil
		}
		got, label := launch(existing, command)
		id, labelled := strings.CutPrefix(label, "pi:")
		if !labelled || id == "" || (existing != "" && label != existing) {
			t.Fatalf("transcript label = %q, existing label = %q", label, existing)
		}
		want := slices.Concat([]string{"--session-id", id}, name, command)
		if !slices.Equal(got, want) {
			t.Errorf("command = %q, want %q", got, want)
		}
	}
}

func TestLauncherLeavesExplicitPiSessionsAlone(t *testing.T) {
	launch := sessionLauncher(t, "pi")
	for _, selection := range [][]string{
		{"--session-id", "abc"},
		{"--session=abc"},
		{"--continue"},
		{"-c"},
		{"--resume"},
		{"-r"},
		{"--fork", "abc"},
		{"--no-session"},
	} {
		got, label := launch("", selection)
		if !slices.Equal(got, selection) || label != "" {
			t.Errorf("explicit session %q: command = %q, transcript = %q", selection, got, label)
		}
	}
}

func TestLauncherRetriesTheTranscriptLabelOnce(t *testing.T) {
	for _, tc := range []struct {
		name         string
		secondFails  bool
		wantWarnings int
	}{
		{name: "second write succeeds"},
		{name: "both writes fail", secondFails: true, wantWarnings: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc := newFakeHC(t)
			hc.add(fakeTerm{address: "t2", name: "run7-reviewer"})
			hc.breaks("hc label", hc.exitErr(3))
			writes := 0
			hc.onCall(func(call string) {
				if strings.HasPrefix(call, "hc label ") {
					writes++
					if writes == 1 && !tc.secondFails {
						hc.breaks("hc label", nil)
					}
				}
			})
			var warnings strings.Builder
			got := launchCommand(t.Context(), hc.client(), newOutput(io.Discard, &warnings, time.Now), "t2", []string{"claude"}, nil)
			if len(got) != 5 || got[1] != "--session-id" || writes != 2 {
				t.Fatalf("command = %q after %d label writes", got, writes)
			}
			if lines := strings.Count(warnings.String(), "\n"); lines != tc.wantWarnings {
				t.Fatalf("warnings = %q", warnings.String())
			}
			if tc.secondFails {
				if want := "warning: could not write the label transcript=claude:" + got[2]; !strings.HasPrefix(warnings.String(), want) {
					t.Errorf("warnings = %q, want %q", warnings.String(), want)
				}
			} else if label := hc.term("t2").labels["transcript"]; label != "claude:"+got[2] {
				t.Errorf("transcript label = %q for command %q", label, got)
			}
		})
	}
}

func TestLauncherOutsideHerdrCallsNoHC(t *testing.T) {
	hc := newFakeHC(t)
	got := launchCommand(t.Context(), hc.client(), discardOutput(), "", []string{"claude"}, nil)
	if len(got) != 3 || got[1] != "--session-id" {
		t.Errorf("command outside herdr = %q", got)
	}
	if calls := hc.calls(); len(calls) != 0 {
		t.Errorf("calls = %q", calls)
	}
}

func TestAgentEnvStartsClaudeWhenHCIsUnavailable(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	buildSxf(t, binary)
	put(t, filepath.Join(dir, "claude"), "#!/bin/sh\nprintf '%s\\n' \"$@\"\n", 0o755)
	command := exec.CommandContext(t.Context(), binary, "agent-env", "--", "claude", "--effort", "high")
	command.Env = []string{"PATH=" + dir, "HC_TERMINAL_ID=t2"}
	var stdout, stderr strings.Builder
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("agent-env: %v\n%s", err, &stderr)
	}
	args := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if len(args) != 4 || args[0] != "--session-id" || !claudeTranscript.MatchString("claude:"+args[1]) || !slices.Equal(args[2:], []string{"--effort", "high"}) {
		t.Errorf("claude arguments = %q", args)
	}
	for _, want := range []string{"warning: could not read terminal t2", "warning: could not write the label transcript=claude:"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("warnings = %q, want %q", &stderr, want)
		}
	}
}
