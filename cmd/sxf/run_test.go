package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func leadLaunches(calls []string) []string {
	var launches []string
	for _, call := range calls {
		if strings.HasPrefix(call, "hc run ") {
			launches = append(launches, call)
		}
	}
	return launches
}

func TestRunThroughCLI(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "")
	t.Setenv("HC_SOCKET", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	tmp := realTempDir(t)
	selected := filepath.Join(tmp, "releases", "vtest", "sxf")
	root := filepath.Join(tmp, "repo")
	gitTest(t, tmp, "init", "--bare", "-b", "main", "origin")
	gitTest(t, tmp, "clone", "origin", "repo")
	for _, p := range []string{".claude/skills/sxf-implement/SKILL.md", ".agents/skills/sxf-code-review/SKILL.md"} {
		put(t, filepath.Join(root, p), "skill", 0o644)
	}
	put(t, filepath.Join(root, ".sxf/config/ticket.md"), "## implement\nskill: sxf-implement\nlead: opus:high\n## review\nskill: sxf-code-review\nlead: gpt-test:low\n", 0o644)
	gitTest(t, root, "add", ".")
	gitTest(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-m", "install")
	gitTest(t, root, "push", "origin", "main", "HEAD:refs/heads/issue-7")
	put(t, filepath.Join(tmp, "gh"), `#!/bin/sh
case "$1 $2" in
 'issue view') echo '{"id":"I_7","state":"OPEN"}'  ;;
 'api graphql') echo '`+standaloneTicketResponse+`' ;;
 'repo view') echo '{"defaultBranchRef":{"name":"main"},"url":"https://github.com/owner/repo"}' ;;
  'pr list') echo '[{"headRefName":"issue-7","closingIssuesReferences":[{"id":"I_7"}]}]'  ;;
 'pr view') echo https://example.test/pull/7 ;;
 *) exit 1 ;;
esac
`, 0o755)
	t.Setenv("PATH", tmp+":"+os.Getenv("PATH"))
	t.Chdir(root)
	worktree := root + "-worktrees/7/issue-7"
	runTicketTo := func(out *terminalOutput, hc *fakeHC, args ...string) error {
		t.Helper()
		inv, err := parseArgs(append([]string{"ticket", "7"}, args...))
		if err != nil {
			t.Fatal(err)
		}
		return runCommand(t.Context(), inv, hc.client(), out, hc.pause, selected)
	}
	runTicket := func(hc *fakeHC, args ...string) error {
		t.Helper()
		return runTicketTo(discardOutput(), hc, args...)
	}
	finishes := func(address string) step {
		return turnEnds(address, "done").label("verdict", "done")
	}
	t.Run("a Pi lead runs alongside a Codex phase", func(t *testing.T) {
		config := filepath.Join(root, ".sxf/config/ticket.md")
		original, err := os.ReadFile(config)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			put(t, config, string(original), 0o644)
			_ = os.Remove(filepath.Join(root, ".sxf/runs/ticket-7.json"))
		})
		put(t, config, strings.Replace(string(original), "skill: sxf-implement\nlead: opus:high", "skill: sxf-code-review\nlead: pi:ollama:qwen3:32b:max", 1), 0o644)
		hc := newFakeHC(t)
		hc.expect(finishes("t1"), finishes("t2"))
		var output bytes.Buffer
		if err := runTicketTo(newOutput(&output, io.Discard, time.Now), hc); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(output.String(), "phase implement: skill=sxf-code-review, lead=pi:ollama:qwen3:32b:max") {
			t.Errorf("phase settings = %s", &output)
		}
		commands := hc.runCommands()
		if len(commands) != 2 {
			t.Fatalf("launches = %q", commands)
		}
		id, labelled := strings.CutPrefix(hc.term("t1").labels["transcript"], "pi:")
		if !labelled || id == "" {
			t.Fatalf("transcript label = %q", hc.term("t1").labels["transcript"])
		}
		first := commands[0][slices.Index(commands[0], "--")+1:]
		want := []string{"pi", "--provider", "ollama", "--model", "qwen3:32b", "--thinking", "max", "--approve", "--session-id", id}
		if len(first) != len(want)+1 || !slices.Equal(first[:len(want)], want) {
			t.Fatalf("Pi command = %q, want %q followed by the lead prompt", first, want)
		}
		for _, part := range []string{"/skill:sxf-code-review \n\n", "sxf agent start", "sxf agent done", "sxf agent blocked"} {
			if !strings.Contains(first[len(want)], part) {
				t.Errorf("lead prompt is missing %q", part)
			}
		}
		second := commands[1][slices.Index(commands[1], "--")+1:]
		if len(second) == 0 || second[0] != "codex" {
			t.Errorf("second phase command = %q", second)
		}
	})
	t.Run("a second supervisor cannot start the same work item", func(t *testing.T) {
		hc := newFakeHC(t)
		hc.expect(finishes("t1"), finishes("t2"))
		var secondErr error
		attempted := false
		hc.onCall(func(call string) {
			if !attempted && strings.HasPrefix(call, "hc wait t1 ") {
				attempted = true
				secondErr = runTicket(newFakeHC(t))
			}
		})
		if err := runTicket(hc); err != nil {
			t.Fatal(err)
		}
		if !attempted || secondErr == nil || !strings.Contains(secondErr.Error(), "supervisor") {
			t.Fatalf("second supervisor: attempted %v, error %v", attempted, secondErr)
		}
	})
	t.Run("a crashed supervisor releases its lock but keeps the run", func(t *testing.T) {
		dir := t.TempDir()
		data := filepath.Join(dir, "data")
		if runtime.GOOS == "darwin" {
			data = filepath.Join(dir, "Library", "Application Support")
		}
		program := filepath.Join(data, "sxf", "releases", "vtest", "sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
		if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
			t.Fatal(err)
		}
		_, source, _, _ := runtime.Caller(0)
		build := exec.Command("go", "build", "-buildvcs=false", "-ldflags=-X main.version=vtest", "-o", program, ".")
		build.Dir = filepath.Dir(source)
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build: %v: %s", err, out)
		}
		ready := filepath.Join(dir, "ready")
		pin := filepath.Join(root, ".sxf/version")
		put(t, pin, "vtest\n", 0o644)
		testProgram, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		child := exec.Command(testProgram, "-test.run=^TestRunLockChild$")
		child.Dir = root
		child.Env = append(os.Environ(), "SXF_LOCK_READY="+ready, "HOME="+dir, "XDG_DATA_HOME="+data)
		var output bytes.Buffer
		child.Stdout, child.Stderr = &output, &output
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("supervisor did not start: %s", output.String())
			}
			time.Sleep(10 * time.Millisecond)
		}
		second := exec.Command(program, "ticket", "7")
		second.Dir, second.Env = root, child.Env
		result, err := second.CombinedOutput()
		if err == nil || !strings.Contains(string(result), "locked") {
			t.Fatalf("competing supervisor: %s, %v", result, err)
		}
		other := filepath.Join(tmp, "process-other")
		gitTest(t, tmp, "clone", "origin", "process-other")
		otherReady := filepath.Join(dir, "other-ready")
		otherChild := exec.Command(testProgram, "-test.run=^TestRunLockChild$")
		otherChild.Dir = other
		otherChild.Env = append(os.Environ(), "SXF_LOCK_READY="+otherReady)
		if err := otherChild.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = otherChild.Process.Kill(); _ = otherChild.Wait() })
		deadline = time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(otherReady); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("supervisor in second checkout did not start")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := otherChild.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = otherChild.Wait()
		if err := child.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = child.Wait()
		second = exec.Command(program, "ticket", "7")
		second.Dir, second.Env = root, child.Env
		result, err = second.CombinedOutput()
		if err == nil || !strings.Contains(string(result), "unfinished") {
			t.Fatalf("start after crash: %s, %v", result, err)
		}
		if err := os.Remove(filepath.Join(root, ".sxf/runs/ticket-7.json")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(pin); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("an unfinished run requires an explicit recovery choice", func(t *testing.T) {
		first := newFakeHC(t)
		if err := runTicket(first); err == nil {
			t.Fatal("expected the first run to stop without a verdict")
		}
		second := newFakeHC(t)
		err := runTicket(second)
		if err == nil || !strings.Contains(err.Error(), "--resume") || !strings.Contains(err.Error(), "--resume <phase>") {
			t.Fatalf("duplicate start: %v", err)
		}
		if launches := leadLaunches(second.calls()); len(launches) != 0 {
			t.Fatalf("duplicate started agents: %v", launches)
		}
		if err := os.Remove(filepath.Join(root, ".sxf/runs/ticket-7.json")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a failed phase restart never resumes an earlier lead", func(t *testing.T) {
		hc := newFakeHC(t)
		if err := runTicket(hc); err == nil {
			t.Fatal("expected an unfinished first attempt")
		}
		hc.breaks("hc run", errors.New("launch failed"))
		if err := runTicket(hc, "--resume", "implement"); err == nil {
			t.Fatal("expected restart launch to fail")
		}
		hc.breaks("hc run", nil)
		if err := runTicket(hc, "--resume"); err == nil {
			t.Fatal("expected resume to refuse the earlier lead")
		}
		if sent := hc.sent("t1"); len(sent) != 0 {
			t.Fatalf("sent to an earlier lead: %v", sent)
		}
		if err := os.Remove(filepath.Join(root, ".sxf/runs/ticket-7.json")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("continuing a run keeps its environment scope", func(t *testing.T) {
		env := filepath.Join(root, ".sxf/config/env.md")
		put(t, env, "ORIGINAL_NAME\n", 0o644)
		hc := newFakeHC(t)
		if err := runTicket(hc); err == nil {
			t.Fatal("expected an unfinished run")
		}
		put(t, env, "CHANGED_NAME=secret\n", 0o644)
		hc.expect(finishes("t1"), finishes("t2"))
		if err := runTicket(hc, "--resume"); err != nil {
			t.Fatal(err)
		}
		commands := hc.runCommands()
		if len(commands) != 2 || !slices.Contains(commands[1], "ORIGINAL_NAME") || slices.Contains(commands[1], "CHANGED_NAME") {
			t.Fatalf("next phase command did not retain original scope: %q", commands)
		}
		if err := os.Remove(env); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, ".sxf/runs/ticket-7.json")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a corrupt record is never replaced", func(t *testing.T) {
		path := filepath.Join(root, ".sxf/runs/ticket-7.json")
		put(t, path, "{broken", 0o600)
		hc := newFakeHC(t)
		if err := runTicket(hc); err == nil || !strings.Contains(err.Error(), "record") {
			t.Fatalf("corrupt record: %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != "{broken" {
			t.Fatalf("record was replaced: %q, %v", got, err)
		}
		if len(leadLaunches(hc.calls())) != 0 {
			t.Fatal("started a lead with a corrupt record")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("incomplete saved phase settings are rejected", func(t *testing.T) {
		if err := runTicket(newFakeHC(t)); err == nil {
			t.Fatal("expected unfinished run")
		}
		path := filepath.Join(root, ".sxf/runs/ticket-7.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		damaged := strings.Replace(string(data), `"Skill": "sxf-implement"`, `"Skill": ""`, 1)
		if damaged == string(data) {
			t.Fatal("record lacks the phase skill")
		}
		put(t, path, damaged, 0o600)
		if err := runTicket(newFakeHC(t), "--resume"); err == nil || !strings.Contains(err.Error(), "record") {
			t.Fatalf("damaged record: %v", err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a record without completion state is rejected", func(t *testing.T) {
		if err := runTicket(newFakeHC(t)); err == nil {
			t.Fatal("expected unfinished run")
		}
		path := filepath.Join(root, ".sxf/runs/ticket-7.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		damaged := strings.Replace(string(data), ",\n  \"completed\": false", "", 1)
		if damaged == string(data) {
			t.Fatal("record lacks completion state")
		}
		put(t, path, damaged, 0o600)
		if err := runTicket(newFakeHC(t)); err == nil || !strings.Contains(err.Error(), "record") {
			t.Fatalf("incomplete record: %v", err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a record without role settings is rejected", func(t *testing.T) {
		if err := runTicket(newFakeHC(t)); err == nil {
			t.Fatal("expected unfinished run")
		}
		path := filepath.Join(root, ".sxf/runs/ticket-7.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		damaged := strings.Replace(string(data), ",\n    \"Roles\": null", "", 1)
		if damaged == string(data) {
			t.Fatal("record lacks role settings")
		}
		put(t, path, damaged, 0o600)
		if err := runTicket(newFakeHC(t), "--resume"); err == nil || !strings.Contains(err.Error(), "record") {
			t.Fatalf("incomplete record: %v", err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a record with duplicate completion fields is rejected", func(t *testing.T) {
		if err := runTicket(newFakeHC(t)); err == nil {
			t.Fatal("expected unfinished run")
		}
		path := filepath.Join(root, ".sxf/runs/ticket-7.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		damaged := strings.Replace(string(data), `"completed": false`, `"completed": false, "completed": true`, 1)
		if damaged == string(data) {
			t.Fatal("record lacks completion state")
		}
		put(t, path, damaged, 0o600)
		if err := runTicket(newFakeHC(t)); err == nil || !strings.Contains(err.Error(), "record") {
			t.Fatalf("duplicate fields: %v", err)
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != damaged {
			t.Fatal("duplicate record was replaced")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a record with an invalid version is rejected", func(t *testing.T) {
		if err := runTicket(newFakeHC(t)); err == nil {
			t.Fatal("expected unfinished run")
		}
		path := filepath.Join(root, ".sxf/runs/ticket-7.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		damaged := strings.Replace(string(data), `"version": "dev"`, `"version": "../other"`, 1)
		if damaged == string(data) {
			t.Fatal("record lacks version")
		}
		put(t, path, damaged, 0o600)
		if err := runTicket(newFakeHC(t)); err == nil || !strings.Contains(err.Error(), "record") {
			t.Fatalf("invalid version: %v", err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("missing local record with remaining agents blocks a named restart", func(t *testing.T) {
		hc := newFakeHC(t)
		if err := runTicket(hc); err == nil {
			t.Fatal("expected unfinished run")
		}
		path := filepath.Join(root, ".sxf/runs/ticket-7.json")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := runTicket(hc, "--resume", "implement"); err == nil || !strings.Contains(err.Error(), "record") {
			t.Fatalf("missing record: %v", err)
		}
		if got := len(leadLaunches(hc.calls())); got != 1 {
			t.Fatalf("started %d leads", got)
		}
	})
	t.Run("a remaining agent in a ticket worktree blocks adoption without a record", func(t *testing.T) {
		hc := newFakeHC(t)
		hc.add(fakeTerm{address: "child", cwd: filepath.Join(tmp, "ticket"), labels: map[string]string{labelIssue: "7", "sxf-checkout": root, "sxf-kind": "ticket"}})
		if err := runTicket(hc, "--resume", "implement"); err == nil || !strings.Contains(err.Error(), "record") {
			t.Fatalf("missing record: %v", err)
		}
		if len(leadLaunches(hc.calls())) != 0 {
			t.Fatal("started another lead")
		}
	})
	t.Run("failed preparation preserves the completed record", func(t *testing.T) {
		hc := newFakeHC(t)
		hc.expect(finishes("t1"), finishes("t2"))
		if err := runTicket(hc); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, ".sxf/runs/ticket-7.json")
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		config := filepath.Join(root, ".sxf/config/ticket.md")
		original, err := os.ReadFile(config)
		if err != nil {
			t.Fatal(err)
		}
		put(t, config, strings.Replace(string(original), "sxf-implement", "missing-skill", 1), 0o644)
		if err := runTicket(newFakeHC(t), "--resume", "implement"); err == nil {
			t.Fatal("expected missing skill")
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("record changed after failed preparation: %v", err)
		}
		put(t, config, string(original), 0o644)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("two checkouts can supervise the same issue independently", func(t *testing.T) {
		hc := newFakeHC(t)
		if err := runTicket(hc); err == nil {
			t.Fatal("expected first run to stop")
		}
		other := filepath.Join(tmp, "other")
		gitTest(t, tmp, "clone", "origin", "other")
		t.Chdir(other)
		if err := runTicket(hc); err == nil {
			t.Fatal("expected second run to stop")
		}
		if got := len(leadLaunches(hc.calls())); got != 2 {
			t.Fatalf("expected a lead in each checkout, got %d", got)
		}
		if err := os.Remove(filepath.Join(root, ".sxf/runs/ticket-7.json")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("continuing a phase retains an unused role", func(t *testing.T) {
		config := filepath.Join(root, ".sxf/config/ticket.md")
		original, err := os.ReadFile(config)
		if err != nil {
			t.Fatal(err)
		}
		put(t, config, strings.Replace(string(original), "lead: opus:high\n", "lead: opus:high\nreviewer: gpt-old:high\n", 1), 0o644)
		hc := newFakeHC(t)
		if err := runTicket(hc); err == nil {
			t.Fatal("expected unfinished phase")
		}
		put(t, config, strings.Replace(string(original), "lead: opus:high\n", "lead: opus:high\nreviewer: gpt-new:low\n", 1), 0o644)
		hc.expect(finishes("t1"), finishes("t2"))
		var output bytes.Buffer
		if err := runTicketTo(newOutput(&output, io.Discard, time.Now), hc, "--resume"); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(output.String(), "reviewer=gpt-old:high") || strings.Contains(output.String(), "reviewer=gpt-new:low") {
			t.Fatalf("saved phase settings: %s", output.String())
		}
		put(t, config, string(original), 0o644)
		if err := os.Remove(filepath.Join(root, ".sxf/runs/ticket-7.json")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("access files supply a union of variable names", func(t *testing.T) {
		access := filepath.Join(root, ".sxf/config/access")
		local := access + ".local"
		shared := filepath.Join(t.TempDir(), "shared")
		private := filepath.Join(t.TempDir(), "private")
		if err := os.MkdirAll(shared, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(private, 0o755); err != nil {
			t.Fatal(err)
		}
		put(t, access, "# shared\n[folders]\n"+shared+"\n[variables]\nSHARED\nBOTH\n", 0o644)
		put(t, local, "[folders]\n"+private+"\n[declined]\ngo\n[variables]\nBOTH\nLOCAL\n", 0o644)
		t.Cleanup(func() {
			_ = os.Remove(access)
			_ = os.Remove(local)
			_ = os.Remove(filepath.Join(root, ".sxf/runs/ticket-7.json"))
		})
		hc := newFakeHC(t)
		newShared, newPrivate := t.TempDir(), t.TempDir()
		hc.onCall(func(call string) {
			if strings.HasPrefix(call, "hc wait t1 ") {
				put(t, access, "[folders]\n"+newShared+"\n[variables]\nNEW_NAME\n", 0o644)
				put(t, local, "[folders]\n"+newPrivate+"\n[variables]\nOTHER_NAME\n", 0o644)
			}
		})
		hc.expect(finishes("t1"), finishes("t2"))
		if err := runTicket(hc); err != nil {
			t.Fatal(err)
		}
		for _, command := range hc.runCommands() {
			for _, name := range []string{"SHARED", "BOTH", "LOCAL"} {
				if !slices.Contains(command, name) {
					t.Fatalf("missing %s in %q", name, command)
				}
			}
			if strings.Count(" "+strings.Join(command, " ")+" ", " BOTH ") != 1 {
				t.Fatalf("duplicate name: %q", command)
			}
		}
		if command := hc.runCommands()[1]; !slices.Contains(command, shared) || !slices.Contains(command, private) {
			t.Fatalf("missing folders in Codex command: %q", command)
		}
		hc.expect(finishes("t3"))
		if err := runTicket(hc, "--resume", "review"); err != nil {
			t.Fatal(err)
		}
		resumed := hc.runCommands()[2]
		if !slices.Contains(resumed, "SHARED") || !slices.Contains(resumed, "LOCAL") || slices.Contains(resumed, "NEW_NAME") || !slices.Contains(resumed, shared) || !slices.Contains(resumed, private) {
			t.Fatalf("resumed scope: %q", resumed)
		}
		hc.expect(finishes("t4"), finishes("t5"))
		if err := runTicket(hc); err != nil {
			t.Fatal(err)
		}
		fresh := hc.runCommands()[4]
		if !slices.Contains(fresh, newShared) || !slices.Contains(fresh, newPrivate) || slices.Contains(fresh, shared) || slices.Contains(fresh, private) {
			t.Fatalf("fresh folders: %q", fresh)
		}
		if !slices.Contains(fresh, "NEW_NAME") || !slices.Contains(fresh, "OTHER_NAME") || slices.Contains(fresh, "SHARED") {
			t.Fatalf("new scope: %q", fresh)
		}
	})
	t.Run("invalid access files stop a run", func(t *testing.T) {
		for _, tc := range []struct{ file, contents, want string }{
			{"access", "NAME\n", "line 1: entry before first section"},
			{"access", "[declined]\ngo\n", "line 1: unknown section"},
			{"access.local", "[variables]\nBAD=value\n", "line 2: expected a name"},
			{"access", "[folders]\nrelative\n", "line 2:"},
			{"access.local", "[folders]\n/tmp/../cache\n", "line 2:"},
			{"access", "[folders]\n/\n", "line 2:"},
			{"access.local", "[folders]\n~/\n", "line 2:"},
		} {
			path := filepath.Join(root, ".sxf/config", tc.file)
			put(t, path, tc.contents, 0o644)
			err := runTicket(newFakeHC(t))
			if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: %v", tc.file, err)
			}
			_ = os.Remove(path)
		}
	})
	t.Run("folders expand home and skip missing and executable directories", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		cache, bin := filepath.Join(home, "cache"), filepath.Join(home, "tools", "bin")
		if err := os.MkdirAll(cache, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
		release, err := releasePath("v1")
		if err != nil {
			t.Fatal(err)
		}
		put(t, release, "binary", 0o755)
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		access := filepath.Join(root, ".sxf/config/access")
		put(t, access, "[folders]\n~/cache\n~/missing\n~/tools\n"+filepath.Dir(release)+"\n", 0o644)
		t.Cleanup(func() { _ = os.Remove(access); _ = os.Remove(filepath.Join(root, ".sxf/runs/ticket-7.json")) })
		hc := newFakeHC(t)
		hc.expect(finishes("t1"), finishes("t2"))
		var output, warnings bytes.Buffer
		if err := runTicketTo(newOutput(&output, &warnings, time.Now), hc); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(hc.runCommands()[1], cache) || !strings.Contains(output.String(), cache) {
			t.Fatalf("folder missing from launch or summary: %s", output.String())
		}
		if !strings.Contains(warnings.String(), "~/missing") || !strings.Contains(warnings.String(), "~/tools") || !strings.Contains(warnings.String(), filepath.Dir(release)) || !strings.Contains(warnings.String(), "WARNING") {
			t.Fatalf("warnings: %s", warnings.String())
		}
		if _, err := os.Stat(filepath.Join(home, "missing")); !os.IsNotExist(err) {
			t.Fatalf("missing folder was created: %v", err)
		}
	})
	t.Run("access takes precedence over legacy env with a warning", func(t *testing.T) {
		access := filepath.Join(root, ".sxf/config/access")
		legacy := filepath.Join(root, ".sxf/config/env.md")
		put(t, access, "[variables]\nACCESS_NAME\n", 0o644)
		put(t, legacy, "LEGACY_NAME\n", 0o644)
		t.Cleanup(func() {
			_ = os.Remove(access)
			_ = os.Remove(legacy)
			_ = os.Remove(filepath.Join(root, ".sxf/runs/ticket-7.json"))
		})
		hc := newFakeHC(t)
		hc.expect(finishes("t1"), finishes("t2"))
		var warnings bytes.Buffer
		if err := runTicketTo(newOutput(io.Discard, &warnings, time.Now), hc); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(warnings.String(), "env.md is not read") || !slices.Contains(hc.runCommands()[0], "ACCESS_NAME") || slices.Contains(hc.runCommands()[0], "LEGACY_NAME") {
			t.Fatalf("warning %q, command %q", warnings.String(), hc.runCommands()[0])
		}
	})
	t.Run("completed runs allow a phase restart and a fresh new run", func(t *testing.T) {
		env := filepath.Join(root, ".sxf/config/env.md")
		put(t, env, "OLD_SCOPE\n", 0o644)
		hc := newFakeHC(t)
		hc.expect(finishes("t1"), finishes("t2"))
		if err := runTicket(hc); err != nil {
			t.Fatal(err)
		}
		put(t, env, "NEW_SCOPE\n", 0o644)
		hc.expect(finishes("t3"))
		if err := runTicket(hc, "--resume", "review"); err != nil {
			t.Fatal(err)
		}
		hc.expect(finishes("t4"), finishes("t5"))
		if err := runTicket(hc); err != nil {
			t.Fatal(err)
		}
		commands := hc.runCommands()
		if len(commands) != 5 || !slices.Contains(commands[2], "OLD_SCOPE") || !slices.Contains(commands[3], "NEW_SCOPE") {
			t.Fatalf("phase restart and new run scopes: %q", commands)
		}
		if err := os.Remove(env); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, ".sxf/runs/ticket-7.json")); err != nil {
			t.Fatal(err)
		}
	})

	envPath := filepath.Join(root, ".sxf/config/env.md")
	for _, tc := range []struct {
		name, source string
		names        []string
	}{
		{name: "missing"},
		{name: "no names", source: "# Environment\n    Example: FOO"},
		{
			name: "names from starting checkout", source: "JAVA_HOME\nGOPRIVATE\nHOME\nJAVA_HOME\nLC_ALL\n",
			names: []string{"JAVA_HOME", "GOPRIVATE", "HOME", "LC_ALL"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.source != "" {
				put(t, envPath, tc.source, 0o644)
			}
			hc := newFakeHC(t)
			hc.expect(finishes("t1"), finishes("t2"))
			if len(tc.names) > 0 {
				put(t, filepath.Join(worktree, ".sxf/config/env.md"), "BRANCH_ONLY\n", 0o644)
				gitTest(t, worktree, "add", ".sxf/config/env.md")
				gitTest(t, worktree, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-m", "change run branch environment")
				hc.onCall(func(call string) {
					if strings.HasPrefix(call, "hc wait t1 ") {
						put(t, envPath, "CHANGED_DURING_PHASE\n", 0o644)
					}
				})
			}
			var output bytes.Buffer
			if err := runTicketTo(newOutput(&output, io.Discard, time.Now), hc); err != nil {
				t.Fatal(err)
			}
			if len(tc.names) > 0 {
				changed, err := os.ReadFile(envPath)
				if err != nil || string(changed) != "CHANGED_DURING_PHASE\n" {
					t.Fatalf("env.md after first phase: %q, %v", changed, err)
				}
			}
			launches := leadLaunches(hc.calls())
			if len(launches) != 2 || !strings.Contains(launches[0], "run7-implement") || !strings.Contains(launches[1], "run7-review") || strings.Count(strings.Join(launches, " "), "lead=true") != 2 {
				t.Fatalf("launches: %q", launches)
			}
			for i, program := range []string{"claude", "codex"} {
				want := slices.Concat([]string{selected, "agent-env"}, tc.names, []string{"--writable", filepath.Join(root, ".git"), "--writable", root + "-worktrees/7", "--", program})
				got := hc.runCommands()[i]
				if len(got) < len(want) || !slices.Equal(got[:len(want)], want) || !filepath.IsAbs(got[0]) {
					t.Fatalf("lead argv: %q, want prefix %q", got, want)
				}
			}
			checkEnvSummary(t, output.String(), tc.names)
		})
	}
}

func TestRunLockChild(t *testing.T) {
	ready := os.Getenv("SXF_LOCK_READY")
	if ready == "" {
		return
	}
	t.Setenv("HC_SOCKET", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	hc := newFakeHC(t)
	hc.onCall(func(call string) {
		if strings.HasPrefix(call, "hc wait t1 ") {
			if err := os.WriteFile(ready, []byte("ready"), 0o600); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Hour)
		}
	})
	inv, err := parseArgs([]string{"ticket", "7"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runCommand(t.Context(), inv, hc.client(), discardOutput(), hc.pause, filepath.Join(t.TempDir(), "sxf")); err != nil {
		t.Fatal(err)
	}
}

func checkEnvSummary(t *testing.T, output string, names []string) {
	t.Helper()
	var messages []string
	for line := range strings.SplitSeq(output, "\n") {
		_, message, _ := strings.Cut(line, " ")
		messages = append(messages, message)
	}
	summary := slices.IndexFunc(messages, func(message string) bool { return strings.HasPrefix(message, "run #7: branch ") })
	if summary < 0 || summary+2 >= len(messages) {
		t.Fatalf("missing run summary in %q", output)
	}
	next := summary + 1
	if len(names) > 0 {
		if want := "run #7: environment passes " + strings.Join(names, ", "); messages[next] != want {
			t.Fatalf("after run summary got %q, want %q", messages[next], want)
		}
		next++
	} else if strings.Contains(output, "environment passes") {
		t.Fatalf("unexpected env.md summary in %q", output)
	}
	if !strings.HasPrefix(messages[next], "run #7: writable folders ") {
		t.Fatalf("folder summary missing in %q", output)
	}
	next++
	if !strings.HasPrefix(messages[next], "phase implement: skill=") {
		t.Fatalf("first phase missing after run summary in %q", output)
	}
}

func TestRunPreparationProgress(t *testing.T) {
	tmp := realTempDir(t)
	seed := filepath.Join(tmp, "seed")
	gitTest(t, tmp, "init", "--bare", "-b", "trunk", "origin")
	gitTest(t, tmp, "clone", "origin", "seed")
	put(t, filepath.Join(seed, ".claude/skills/sxf-implement/SKILL.md"), "skill", 0o644)
	const config = "## implement\nskill: sxf-implement\nlead: opus:high\n"
	put(t, filepath.Join(seed, ".sxf/config/ticket.md"), config, 0o644)
	put(t, filepath.Join(seed, ".sxf/config/spec.md"), config, 0o644)
	gitTest(t, seed, "add", ".")
	gitTest(t, seed, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "-m", "install")
	base := gitTest(t, seed, "rev-parse", "HEAD")
	head := gitTest(t, seed, "-c", "user.name=Test", "-c", "user.email=test@example.org",
		"commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "work on issue")
	gitTest(t, seed, "push", "origin", "trunk", head+":refs/heads/issue-7")

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(tmp, "git"), `#!/bin/sh
printf 'git %s\n' "$*" >> "$EVENTS"
[ "git $*" != "$FAIL_COMMAND" ] || exit 1
exec "$REAL_GIT" "$@"
`, 0o755)
	put(t, filepath.Join(tmp, "gh"), `#!/bin/sh
printf 'gh %s %s\n' "$1" "$2" >> "$EVENTS"
[ "gh $1 $2" != "$FAIL_COMMAND" ] || exit 1
case "$1 $2" in
 'issue view') echo '{"id":"I_7","state":"OPEN"}' ;;
 'api graphql') printf '{"data":{"node":{"parent":null,"subIssues":{"totalCount":%s}}}}\n' "$SUB_ISSUE_COUNT" ;;
 'repo view') echo '{"defaultBranchRef":{"name":"trunk"},"url":"https://github.com/owner/repo"}' ;;
 'pr list') echo '[{"headRefName":"issue-7","closingIssuesReferences":[{"id":"I_7"}]}]' ;;
 'pr view') echo https://example.test/pull/7 ;;
 *) exit 1 ;;
esac
`, 0o755)
	t.Setenv("REAL_GIT", realGit)
	t.Setenv("HC_TERMINAL_ID", "")
	t.Setenv("HC_SOCKET", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	for _, tc := range []struct {
		name, kind    string
		args          []string
		fail, wantErr string
		lines         int
		existing      bool
	}{
		{name: "issue lookup fails", kind: "ticket", fail: "gh issue view", wantErr: "gh issue:", lines: 1},
		{name: "repo lookup fails", kind: "ticket", fail: "gh repo view", wantErr: "gh repo:", lines: 1},
		{name: "unpushed default branch", kind: "ticket", wantErr: "unpushed commits", lines: 2},
		{name: "default branch fetch fails", kind: "spec", fail: "git fetch -q origin +refs/heads/trunk:refs/remotes/origin/trunk", wantErr: "git fetch:", lines: 2},
		{name: "branch lookup fails", kind: "ticket", fail: "gh pr list", wantErr: "gh pr:", lines: 3},
		{name: "worktree fetch fails", kind: "ticket", fail: "git fetch -q origin", wantErr: "git fetch:", lines: 4},
		{name: "adopt required", kind: "ticket", wantErr: "Then start the run with --adopt", lines: 4},
		{name: "new worktree", kind: "ticket", args: []string{"--adopt"}, lines: 4},
		{name: "existing worktree", kind: "spec", lines: 4, existing: true},
		{name: "resume named phase", kind: "ticket", args: []string{"--resume", "implement"}, lines: 4, existing: true},
		{name: "unknown phase", kind: "ticket", args: []string{"--resume", "unknown"}, wantErr: "no phase", lines: 1},
		{name: "missing skill", kind: "spec", wantErr: "missing skills", lines: 4, existing: true},
		{name: "bad config", kind: "spec", wantErr: "line 2:"},
		{name: "bad env", kind: "ticket", wantErr: "env.md:\nline 2: expected a name\nline 3: expected a name"},
		{name: "bad env before unknown phase", kind: "ticket", args: []string{"--resume", "unknown"}, wantErr: "env.md:\nline 2: expected a name\nline 3: expected a name"},
		{name: "env directory", kind: "ticket", wantErr: "env.md: is a directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := realTempDir(t)
			root := filepath.Join(dir, "repo")
			gitTest(t, dir, "clone", filepath.Join(tmp, "origin"), "repo")
			worktree := root + "-worktrees/7/issue-7"
			if tc.existing {
				gitTest(t, root, "worktree", "add", "-b", "issue-7", worktree, "origin/issue-7")
			}
			switch tc.name {
			case "missing skill":
				if err := os.Remove(filepath.Join(worktree, ".claude/skills/sxf-implement/SKILL.md")); err != nil {
					t.Fatal(err)
				}
			case "unpushed default branch":
				gitTest(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org",
					"commit", "--allow-empty", "-m", "local only")
			case "bad config":
				put(t, filepath.Join(root, ".sxf/config/spec.md"), "## implement\nlead: bad\n", 0o644)
				put(t, filepath.Join(root, ".sxf/config/env.md"), "FOO=secret", 0o600)
			case "bad env", "bad env before unknown phase":
				put(t, filepath.Join(root, ".sxf/config/env.md"), "# Environment\nFOO=secret\nexport BAR\n", 0o600)
			case "env directory":
				if err := os.Mkdir(filepath.Join(root, ".sxf/config/env.md"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(root)
			t.Setenv("PATH", tmp+":"+os.Getenv("PATH"))
			t.Setenv("FAIL_COMMAND", tc.fail)
			subIssueCount := "0"
			if tc.kind == "spec" {
				subIssueCount = "1"
			}
			t.Setenv("SUB_ISSUE_COUNT", subIssueCount)
			inv, err := parseArgs(append([]string{tc.kind, "7"}, tc.args...))
			if err != nil {
				t.Fatal(err)
			}
			wantErr := tc.wantErr
			if strings.HasPrefix(wantErr, "env.md:") {
				wantErr = filepath.Join(root, ".sxf/config", wantErr)
			}
			events := recordRunEvents(t, inv, worktree, wantErr)
			want := []string{
				"run #7: reading " + tc.kind + " #7 and the repo on GitHub",
				"run #7: checking that trunk is pushed",
				"run #7: finding or creating the run branch on GitHub",
				"run #7: fetching and preparing the run worktree",
			}
			programs := []string{
				"git rev-parse --show-toplevel",
				"git fetch -q origin +refs/heads/trunk:refs/remotes/origin/trunk",
				"gh pr list",
				"git check-ref-format --branch issue-7",
			}
			checkPreparationEvents(t, events, want[:tc.lines], programs[:tc.lines],
				tc.wantErr, "run #7: branch issue-7, worktree "+worktree+", base ref "+base)
		})
	}
}

func recordRunEvents(t *testing.T, inv invocation, worktree, wantErr string) []string {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(t.TempDir(), "events"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	t.Setenv("EVENTS", file.Name())

	hc := newFakeHC(t)
	hc.onCall(func(call string) {
		if _, err := fmt.Fprintln(file, call); err != nil {
			t.Error(err)
		}
	})
	if inv.Resume && inv.Phase == "" {
		hc.add(fakeTerm{
			address: "t1", cwd: worktree, status: "done",
			labels: map[string]string{"issue": "7", "lead": "true", "phase": "implement", "verdict": "done"},
		})
	} else if wantErr == "" {
		hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	}
	err = runCommand(t.Context(), inv, hc.client(), newOutput(file, io.Discard, time.Now), hc.pause, filepath.Join(t.TempDir(), "sxf"))
	if wantErr == "" {
		if err != nil {
			t.Fatal(err)
		}
	} else if err == nil || !strings.Contains(err.Error(), wantErr) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("run error = %v, want %q", err, wantErr)
	}
	data, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func checkPreparationEvents(t *testing.T, events, want, programs []string, wantErr, summary string) {
	t.Helper()
	if len(want) == 0 {
		if len(events) != 0 {
			t.Fatalf("events before validation error: %q", events)
		}
		return
	}
	if len(events) > 0 && strings.HasPrefix(events[0], "hc ls --all --json ") {
		events = events[1:]
	}
	n := 0
	for i, event := range events {
		stamp, message, _ := strings.Cut(event, " ")
		switch stamp {
		case "git", "gh":
			continue
		case "hc":
			if strings.HasPrefix(event, "hc ls --all --json ") {
				continue
			}
			t.Fatalf("hc called before summary: %q", events)
		}
		if _, err := time.Parse("15:04:05", stamp); err != nil {
			t.Fatal(event, err)
		}
		if wantErr == "" && message == summary && n == len(want) {
			return
		}
		if n >= len(want) || message != want[n] || n == 0 && i != 0 || i+1 >= len(events) || events[i+1] != programs[n] {
			t.Fatalf("unexpected progress or command order: %q", events)
		}
		n++
	}
	if wantErr == "" || n != len(want) {
		t.Fatalf("incomplete preparation output: %q", events)
	}
}

func TestBadRunInput(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"spec", "bad"}, {"ticket", "0"}, {"ticket", "7", "--from", "pr"}, {"spec", "7", "--resume", "pr", "extra"}} {
		if err := dispatch(t.Context(), args, discardOutput(), ""); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	put(t, ".sxf/config/spec.md", "## review\nlead: bad\n", 0o644)
	if err := dispatch(t.Context(), []string{"spec", "7"}, discardOutput(), ""); err == nil || !strings.Contains(err.Error(), "line 2:") {
		t.Fatal(err)
	}
}

func TestStoppedBeforeAgents(t *testing.T) {
	failure := errors.New("git fetch: signal: interrupt")
	ctx, cancel := context.WithCancel(t.Context())
	if got := stoppedBeforeAgents(ctx, "7", failure); got != failure {
		t.Fatal(got)
	}
	cancel()
	got := stoppedBeforeAgents(ctx, "7", failure)
	if got == nil || got.Error() != "run #7: stopped before an agent started" {
		t.Fatal(got)
	}
}

func TestRunStoppedBeforeAnyAgent(t *testing.T) {
	bin := t.TempDir()
	put(t, filepath.Join(bin, "git"), "#!/bin/sh\nkill -INT $$\n", 0o755)
	t.Setenv("SXF_TEST_HC_SOCKET", newFakeHC(t).serveCLI(t, bin))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	root := t.TempDir()
	put(t, filepath.Join(root, ".sxf/config/ticket.md"), "## implement\nskill: sxf-implement\nlead: opus:high\n", 0o644)
	t.Chdir(root)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	time.AfterFunc(100*time.Millisecond, cancel)
	err := dispatch(ctx, []string{"ticket", "7"}, discardOutput(), "")
	if err == nil || err.Error() != "run #7: stopped before an agent started" {
		t.Fatal(err)
	}
}

func TestBuiltCLIChecksIssueRelationships(t *testing.T) {
	releases := t.TempDir()
	const release = "v1.0.0"
	buildCLIRelease(t, releases, release)
	const (
		parent   = `{"number":19,"url":"https://github.com/other/repo/issues/19"}`
		leaf     = `"subIssues":{"totalCount":0}`
		children = `"subIssues":{"totalCount":1,"nodes":[{"state":"CLOSED"}]}`
	)
	newStart := func(t *testing.T, parent, subIssues, reply, state string) *resumeCLI {
		t.Helper()
		r := newResumeCLIWithReleases(t, releases, release, release)
		put(t, filepath.Join(r.root, ".sxf/config/spec.md"), strings.Replace(originalWorkflow, "## review", "## verify", 1), 0o644)
		if reply == "" {
			reply = `{"data":{"node":{"parent":` + parent + "," + subIssues + "}}}"
		}
		r.extra = []string{"SXF_TEST_RELATIONSHIPS=" + reply, "SXF_TEST_ISSUE_STATE=" + state}
		return r
	}
	for _, tc := range []struct {
		name, kind, parent, subIssues string
		warn                          bool
	}{
		{name: "standalone ticket", kind: "ticket", parent: "null", subIssues: leaf},
		{name: "ticket command on a ticket with a parent", kind: "ticket", parent: parent, subIssues: leaf, warn: true},
		{name: "custom spec workflow with a closed sub-issue", kind: "spec", parent: "null", subIssues: children},
		{name: "nested spec", kind: "spec", parent: parent, subIssues: children},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newStart(t, tc.parent, tc.subIssues, "", "")
			r.hc.expect(turnEnds("t1", "done").label("verdict", "done"), turnEnds("t2", "done").label("verdict", "done"))
			out, err := r.invoke(r.root, r.newer, tc.kind, "7")
			if err != nil || !strings.Contains(out, "run #7: done") {
				t.Fatalf("run did not complete: %v\n%s", err, out)
			}
			if strings.Contains(out, "WARNING") != tc.warn {
				t.Errorf("expected warning=%t: %s", tc.warn, out)
			}
			if tc.warn && (!strings.Contains(out, "https://github.com/other/repo/issues/19") || !strings.Contains(out, "individually")) {
				t.Errorf("missing parent or individual run explanation: %s", out)
			}
		})
	}
	for _, tc := range []struct {
		name, kind, parent, subIssues string
		state, reply, wantErr         string
		args                          []string
	}{
		{name: "spec command on a ticket", kind: "spec", parent: "null", subIssues: leaf, wantErr: "sxf ticket 7"},
		{name: "spec command on a ticket with a parent", kind: "spec", parent: parent, subIssues: leaf, wantErr: "sxf ticket 7"},
		{name: "ticket command on a spec with a closed sub-issue", kind: "ticket", parent: "null", subIssues: children, wantErr: "sxf spec 7"},
		{name: "ticket command on a nested spec", kind: "ticket", parent: parent, subIssues: children, wantErr: "sxf spec 7"},
		{name: "adopting a branch with the wrong workflow", kind: "ticket", parent: "null", subIssues: children, args: []string{"--adopt"}, wantErr: "sxf spec 7 --adopt"},
		{name: "named start without a record", kind: "spec", parent: parent, subIssues: leaf, args: []string{"--resume", "implement"}, wantErr: "sxf ticket 7 --resume implement"},
		{name: "phase only in the correct workflow", kind: "spec", parent: "null", subIssues: leaf, args: []string{"--adopt", "--resume", "review"}, wantErr: "sxf ticket 7 --adopt --resume review"},
		{name: "closed issue", kind: "ticket", state: "CLOSED", reply: "fail", wantErr: "issue #7 is closed"},
		{name: "relationship lookup fails", kind: "ticket", reply: "fail", wantErr: "GitHub relationships for issue #7"},
		{name: "incomplete relationships", kind: "spec", reply: `{"data":{"node":{"subIssues":{"totalCount":0}}}}`, wantErr: "incomplete relationships for issue #7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newStart(t, tc.parent, tc.subIssues, tc.reply, tc.state)
			if slices.Contains(tc.args, "--adopt") {
				head := gitTest(t, r.root, "-c", "user.name=Test", "-c", "user.email=test@example.org",
					"commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "work on linked branch")
				r.git(r.root, "push", "origin", head+":refs/heads/issue-7")
			}
			branchLookup := filepath.Join(t.TempDir(), "branch-lookup")
			r.extra = append(r.extra, "SXF_TEST_BRANCH_LOOKUP="+branchLookup)
			out, err := r.invoke(r.root, r.newer, append([]string{tc.kind, "7"}, tc.args...)...)
			if !exitCode(err, 1) || !strings.Contains(out, tc.wantErr) {
				t.Errorf("wanted failure with %q: %v\n%s", tc.wantErr, err, out)
			}
			if strings.Contains(out, "WARNING") {
				t.Errorf("unexpected warning on rejection: %s", out)
			}
			if !strings.HasPrefix(tc.wantErr, "sxf ") && (strings.Contains(out, "sxf ticket 7") || strings.Contains(out, "sxf spec 7")) {
				t.Errorf("suggested a workflow after failing to verify the issue: %s", out)
			}
			for _, path := range []string{branchLookup, r.worktree} {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("created %s after rejection: %v", path, err)
				}
			}
			if branch := gitTest(t, r.root, "branch", "--list", "issue-7"); branch != "" {
				t.Errorf("local run branch exists after rejection: %s", branch)
			}
			if got := r.hc.runCommands(); len(got) != 0 {
				t.Errorf("agent launches after rejection: %q", got)
			}
		})
	}
}
