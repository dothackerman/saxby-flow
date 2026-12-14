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
			shell := exec.Command("sh", "-s", "--", "--no-modify-path")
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
	if out := run("", "--no-input"); strings.Contains(out, "[all/choose/none]") || !strings.Contains(out, "sxf configure --yes") {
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

func TestConfigureRevisitsDeclinesWithTheSetupPrompts(t *testing.T) {
	f := newDevToolInstall(t)
	marker := func(name string) {
		t.Helper()
		put(t, filepath.Join(f.repo, name), "", 0o644)
		gitTest(t, f.repo, "add", name)
	}
	marker("nested/uv.lock")
	put(t, filepath.Join(f.tools, "uv"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/.cache/uv\"\n", 0o755)
	first := terminalInstall(t, f.command(), "choose\nn\n")
	local := filepath.Join(f.repo, ".sxf/config/access.local")
	put(t, local, "# keep\n[declined]\n# reason\nuv\n[variables]\nMY_TOOL\n", 0o600)
	if out := terminalInstall(t, f.command("--upgrade"), ""); strings.Contains(out, "nested/uv.lock") {
		t.Fatalf("upgrade should skip declined uv: %s", out)
	}
	marker("web/package-lock.json")
	put(t, filepath.Join(f.tools, "npm"), "#!/bin/sh\nprintf '%s\\n' \"$HOME/npm-cache\"\n", 0o755)
	upgrade := terminalInstall(t, f.command("--upgrade"), "choose\ny\n")
	if !strings.Contains(upgrade, "npm (web/package-lock.json): ~/npm-cache/_cacache (will create)") || strings.Contains(upgrade, "nested/uv.lock") {
		t.Fatalf("expected only the new npm proposal: %s", upgrade)
	}
	skill := filepath.Join(f.repo, ".agents/skills/sxf-tdd/SKILL.md")
	put(t, skill, "local shipped skill edit\n", 0o644)
	configure := func(answer string) string {
		t.Helper()
		return terminalInstall(t, f.cli("configure"), answer)
	}
	if out := configure("none\n"); !strings.Contains(out, "Declined uv") {
		t.Fatalf("expected a saved uv decline: %s", out)
	}
	if data, err := os.ReadFile(local); err != nil || strings.Count(string(data), "\nuv\n") != 1 {
		t.Fatalf("expected one declined entry for uv, got %q, %v", data, err)
	}
	revisit := configure("choose\ny\n")
	for _, want := range []string{"uv (nested/uv.lock): ~/.cache/uv (will create)", "Add dev-tool folders? [all/choose/none] (default: all):", "Add folders for uv? [y/n]:"} {
		if !strings.Contains(first, want) || !strings.Contains(revisit, want) {
			t.Fatalf("expected identical %q in first setup and configuration:\n%s\n%s", want, first, revisit)
		}
	}
	if out := configure(""); strings.Contains(out, "Add dev-tool folders?") {
		t.Fatalf("expected no prompt with all choices saved: %s", out)
	}
	want := "# keep\n[declined]\n# reason\n[variables]\nMY_TOOL\n[folders]\n~/npm-cache/_cacache\n~/npm-cache/_logs\n~/.cache/uv\n"
	if data, err := os.ReadFile(local); err != nil || string(data) != want {
		t.Fatalf("access.local = %q, %v; want %q", data, err, want)
	}
	if data, err := os.ReadFile(skill); err != nil || string(data) != "local shipped skill edit\n" {
		t.Fatalf("shipped skill = %q, %v", data, err)
	}
}
