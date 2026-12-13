package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func terminalInstall(t *testing.T, cmd *exec.Cmd, answer string) string {
	t.Helper()
	leader, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = leader.Close() }()
	follower := openPTYFollower(t, leader)
	cmd.Stdout, cmd.Stderr = follower, follower
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 1}
	if err := cmd.Start(); err != nil {
		_ = follower.Close()
		t.Fatal(err)
	}
	_ = follower.Close()
	done := make(chan string, 1)
	go func() {
		var b strings.Builder
		buf := make([]byte, 1024)
		answered := false
		for {
			n, e := leader.Read(buf)
			b.Write(buf[:n])
			if !answered && strings.Contains(b.String(), "[all/choose/none]") {
				if answer == "" {
					answer = "none\n"
				}
				_, _ = io.WriteString(leader, answer)
				answered = true
			}
			if e != nil {
				break
			}
		}
		done <- b.String()
	}()
	err = cmd.Wait()
	output := <-done
	if err != nil {
		t.Fatalf("%s: %v", output, err)
	}
	return output
}

func TestInstallTerminalEnterAddsProposedFolder(t *testing.T) {
	for _, piped := range []bool{false, true} {
		f := newDevToolInstall(t)
		repo, home := f.repo, f.home
		put(t, filepath.Join(repo, "nested/uv.lock"), "", 0o644)
		gitTest(t, repo, "add", "nested/uv.lock")
		put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)

		cmd := f.command()
		cmd.Stdin = strings.NewReader("unused\n")
		if piped {
			put(t, filepath.Join(f.tools, "gh"), `#!/bin/sh
if [ "$1 $2" = "release view" ]; then echo v1; fi
`, 0o755)
			script, err := os.ReadFile("../../install.sh")
			if err != nil {
				t.Fatal(err)
			}
			shell := exec.Command("sh", "-s", "--", "--upgrade", "--no-modify-path")
			shell.Dir, shell.Env = cmd.Dir, cmd.Env
			shell.Stdin = strings.NewReader(string(script))
			cmd = shell
		}
		output := terminalInstall(t, cmd, "\n")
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
}

func TestInstallTerminalChoicesAndUpgrades(t *testing.T) {
	f := newDevToolInstall(t)
	repo := f.repo
	put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)
	run := func(answer string, args ...string) string {
		t.Helper()
		return terminalInstall(t, f.command(args...), answer)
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

	put(t, filepath.Join(repo, "package-lock.json"), "{}", 0o644)
	gitTest(t, repo, "add", "package-lock.json")
	put(t, filepath.Join(f.tools, "npm"), "#!/bin/sh\necho \"$HOME/npm-cache\"\n", 0o755)
	out = run("choose\nn\n", "--upgrade")
	data, err = os.ReadFile(local)
	if err != nil || string(data) != "[folders]\n~/.cache/uv\n[declined]\nnpm\n" || strings.Count(out, "Add folders for npm?") != 1 || strings.Contains(out, "uv.lock") {
		t.Fatalf("%s %q %v", out, data, err)
	}
}
