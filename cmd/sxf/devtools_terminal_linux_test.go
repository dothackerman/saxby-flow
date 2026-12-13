package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestInstallTerminalEnterAddsProposedFolder(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	put(t, filepath.Join(repo, "nested/uv.lock"), "", 0o644)
	gitTest(t, repo, "add", "nested/uv.lock")
	for _, tool := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, tool), "#!/bin/sh\nexit 0\n", 0o755)
	}
	put(t, filepath.Join(tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	leader, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = leader.Close() }()
	follower := openPTYFollower(t, leader)
	defer func() { _ = follower.Close() }()
	cmd := exec.Command(program, "install")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"))
	cmd.Stdin = strings.NewReader("not an answer\n")
	cmd.Stdout, cmd.Stderr = follower, follower
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 1}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() {
		var b strings.Builder
		buf := make([]byte, 1024)
		answered := false
		for {
			n, e := leader.Read(buf)
			b.Write(buf[:n])
			if !answered && strings.Contains(b.String(), "[all/choose/none]") {
				_, _ = io.WriteString(leader, "\n")
				answered = true
			}
			if e != nil {
				break
			}
		}
		done <- b.String()
	}()
	err = cmd.Wait()
	_ = follower.Close()
	output := <-done
	if err != nil {
		t.Fatalf("%s: %v", output, err)
	}
	data, err := os.ReadFile(filepath.Join(repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "[folders]\n~/.cache/uv\n") {
		t.Fatalf("output %s; access %q: %v", output, data, err)
	}
	if !strings.Contains(output, "nested/uv.lock") || !strings.Contains(output, "will create") {
		t.Fatal(output)
	}
	if _, err := os.Stat(filepath.Join(home, ".cache/uv")); err != nil {
		t.Fatal(err)
	}
}

func TestInstallTerminalChoicesAndUpgrades(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	for _, tool := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, tool), "#!/bin/sh\nexit 0\n", 0o755)
	}
	put(t, filepath.Join(tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	run := func(answer string, args ...string) string {
		t.Helper()
		leader, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = leader.Close() }()
		follower := openPTYFollower(t, leader)
		cmd := exec.Command(program, append([]string{"install"}, args...)...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"))
		cmd.Stdin = strings.NewReader("unused\n")
		cmd.Stdout, cmd.Stderr = follower, follower
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 1}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan string, 1)
		go func() {
			var b strings.Builder
			buf := make([]byte, 1024)
			sent := false
			for {
				n, e := leader.Read(buf)
				b.Write(buf[:n])
				if !sent && strings.Contains(b.String(), "[all/choose/none]") {
					_, _ = io.WriteString(leader, answer)
					sent = true
				}
				if e != nil {
					break
				}
			}
			done <- b.String()
		}()
		err = cmd.Wait()
		_ = follower.Close()
		out := <-done
		if err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		return out
	}
	if out := run("", "--upgrade"); strings.Contains(out, "[all/choose/none]") {
		t.Fatal(out)
	}
	put(t, filepath.Join(repo, "uv.lock"), "", 0o644)
	gitTest(t, repo, "add", "uv.lock")
	local := filepath.Join(repo, ".sxf/config/access.local")
	if out := run("", "--no-input"); strings.Contains(out, "[all/choose/none]") || !strings.Contains(out, "sxf install --yes") {
		t.Fatal(out)
	}
	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Fatalf("unexpected access.local: %v", err)
	}
	for _, answer := range []string{"none\n", "choose\nn\n"} {
		out := run(answer, "--upgrade")
		data, err := os.ReadFile(local)
		if err != nil || !strings.Contains(string(data), "[declined]\nuv\n") || !strings.Contains(out, "edit this file") {
			t.Fatalf("%s %q %v", out, data, err)
		}
		if out = run("", "--upgrade"); strings.Contains(out, "[all/choose/none]") {
			t.Fatal(out)
		}
		if err := os.Remove(local); err != nil {
			t.Fatal(err)
		}
	}
	out := run("choose\ny\n", "--upgrade")
	data, err := os.ReadFile(local)
	if err != nil || !strings.Contains(string(data), "[folders]\n~/.cache/uv\n") {
		t.Fatalf("%s %q %v", out, data, err)
	}
	if out = run("", "--upgrade"); strings.Contains(out, "[all/choose/none]") {
		t.Fatal(out)
	}
}

func TestPipedInstallerReadsTerminalChoice(t *testing.T) {
	home, repo, tools := t.TempDir(), t.TempDir(), t.TempDir()
	gitTest(t, repo, "init", "-q")
	gitTest(t, repo, "remote", "add", "origin", "https://github.com/example/project")
	put(t, filepath.Join(repo, "nested/uv.lock"), "", 0o644)
	gitTest(t, repo, "add", "nested/uv.lock")
	for _, tool := range []string{"gh", "hc", "claude", "codex"} {
		put(t, filepath.Join(tools, tool), "#!/bin/sh\nif [ \"$1 $2\" = \"release view\" ]; then echo v1; fi\nexit 0\n", 0o755)
	}
	put(t, filepath.Join(tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)
	program := filepath.Join(releaseData(home), "sxf/releases/v1/sxf_"+runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	leader, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = leader.Close() }()
	follower := openPTYFollower(t, leader)
	defer func() { _ = follower.Close() }()
	cmd := exec.Command("sh", "-s", "--", "--upgrade", "--no-modify-path")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_DATA_HOME="+filepath.Join(home, "data"), "PATH="+tools+":"+os.Getenv("PATH"))
	script, err := os.Open("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = script.Close() }()
	cmd.Stdin = script
	cmd.Stdout, cmd.Stderr = follower, follower
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 1}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() {
		var b strings.Builder
		buf := make([]byte, 1024)
		answered := false
		for {
			n, e := leader.Read(buf)
			b.Write(buf[:n])
			if !answered && strings.Contains(b.String(), "[all/choose/none]") {
				_, _ = io.WriteString(leader, "\n")
				answered = true
			}
			if e != nil {
				break
			}
		}
		done <- b.String()
	}()
	err = cmd.Wait()
	_ = follower.Close()
	output := <-done
	if err != nil {
		t.Fatalf("%s: %v", output, err)
	}
	data, err := os.ReadFile(filepath.Join(repo, ".sxf/config/access.local"))
	if err != nil || !strings.Contains(string(data), "[folders]\n~/.cache/uv\n") {
		t.Fatalf("output %s; access %q: %v", output, data, err)
	}
	if !strings.Contains(output, "nested/uv.lock") || !strings.Contains(output, "will create") {
		t.Fatal(output)
	}
	if _, err := os.Stat(filepath.Join(home, ".cache/uv")); err != nil {
		t.Fatal(err)
	}
}
