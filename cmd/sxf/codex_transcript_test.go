package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	mainRollout     = "rollout-2026-12-08T15-29-16-01a2560f-0d80-7201-aac4-56188530b6b6.jsonl"
	reviewerRollout = "rollout-2026-12-08T15-29-28-01a2560f-3c43-7a13-84ce-ffd5ac960932.jsonl"
	oldRollout      = "rollout-2026-10-20T11-53-24-01a158ba-e1a7-7523-9717-6ad29e86fee5.jsonl"
)

func rolloutFixture(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("testdata", "codex", "sessions", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCodexTranscriptIsTheOneThatIsNotTheApprovalReviewers(t *testing.T) {
	main, reviewer := rolloutFixture(t, mainRollout), rolloutFixture(t, reviewerRollout)
	missing := filepath.Join(t.TempDir(), oldRollout)
	partial := filepath.Join(t.TempDir(), reviewerRollout)
	put(t, partial, `{"type":"session_meta","payload":`, 0o600)
	for _, tc := range []struct {
		name  string
		files []string
		want  string
	}{
		{name: "nothing open"},
		{name: "partial reviewer metadata", files: []string{partial}},
		{name: "other files", files: []string{"/home/dev/.codex/state_5.sqlite", main + ".zst", "pipe:[12]"}},
		{name: "agent and reviewer", files: []string{reviewer, main}, want: "codex:01a2560f-0d80-7201-aac4-56188530b6b6"},
		{name: "reviewer alone", files: []string{reviewer}},
		{name: "unreadable", files: []string{missing}},
	} {
		if got := codexTranscript(tc.files); got != tc.want {
			t.Errorf("%s: codexTranscript = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCodexOpenFilesOnLinux(t *testing.T) {
	proc := t.TempDir()
	fds := filepath.Join(proc, "4711", "fd")
	info := filepath.Join(proc, "4711", "fdinfo")
	for _, dir := range []string{fds, info} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for i, open := range []struct{ path, flags string }{
		{"/home/dev/.codex/sessions/" + oldRollout, "02100000"},
		{"/home/dev/.codex/sessions/" + mainRollout, "02102002"},
		{"/home/dev/.codex/log/codex.log", "0102001"},
	} {
		fd := strconv.Itoa(i + 3)
		if err := os.Symlink(open.path, filepath.Join(fds, fd)); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(info, fd), "pos:\t0\nflags:\t"+open.flags+"\nmnt_id:\t29\n", 0o600)
	}
	got, err := procWritableFiles(proc, 4711)
	want := []string{"/home/dev/.codex/sessions/" + mainRollout, "/home/dev/.codex/log/codex.log"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("procWritableFiles = %q, %v, want %q", got, err, want)
	}
	if _, err := procWritableFiles(proc, 1); err == nil {
		t.Error("procWritableFiles of a missing process gave no error")
	}
}

func TestCodexOpenFilesOnMacOS(t *testing.T) {
	listed, err := os.ReadFile(filepath.Join("testdata", "codex", "lsof.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/Users/dev/.codex/state_5.sqlite",
		"/Users/dev/.codex/sessions/2026/12/08/" + mainRollout,
		"/Users/dev/.codex/log/codex.log",
	}
	if got := lsofWritableFiles(string(listed)); !slices.Equal(got, want) {
		t.Errorf("lsofWritableFiles = %q, want %q", got, want)
	}
}

func TestHelperLabelsTheTerminalOnceCodexOpensItsTranscript(t *testing.T) {
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "t2"})
	var warnings strings.Builder
	looks := 0
	open := func(context.Context) ([]string, error) {
		looks++
		if looks < 3 {
			return nil, nil
		}
		return []string{rolloutFixture(t, mainRollout)}, nil
	}
	labelCodexTranscript(t.Context(), hc.client(), newOutput(io.Discard, &warnings, time.Now), "t2", codexProcess{
		running: func() bool { return true }, writableFiles: open,
	}, hc.pause)
	if got := hc.term("t2").labels["transcript"]; got != "codex:01a2560f-0d80-7201-aac4-56188530b6b6" || warnings.String() != "" {
		t.Errorf("transcript label = %q, warnings %q", got, warnings.String())
	}
	if got := len(hc.pauses()); got != 2 {
		t.Errorf("paused %d times, want 2", got)
	}
}

func TestHelperWarnsWhenItFindsNoTranscript(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
		want    string
	}{
		{name: "never opened", want: "warning: found no Codex transcript within 10m0s, so this terminal gets no transcript label\n"},
		{name: "cannot list open files", failure: errors.New("no lsof"), want: "warning: found no Codex transcript within 10m0s, so this terminal gets no transcript label: no lsof\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc := newFakeHC(t)
			var warnings strings.Builder
			labelCodexTranscript(t.Context(), hc.client(), newOutput(io.Discard, &warnings, time.Now), "t2", codexProcess{
				running:       func() bool { return true },
				writableFiles: func(context.Context) ([]string, error) { return nil, tc.failure },
			}, hc.pause)
			var waited time.Duration
			for _, d := range hc.pauses() {
				waited += d
			}
			if warnings.String() != tc.want || waited != 10*time.Minute || len(hc.calls()) != 0 {
				t.Errorf("warnings %q after %s, calls %q", warnings.String(), waited, hc.calls())
			}
		})
	}
}

func TestHelperStopsSilentlyWhenCodexExits(t *testing.T) {
	hc := newFakeHC(t)
	var warnings strings.Builder
	labelCodexTranscript(t.Context(), hc.client(), newOutput(io.Discard, &warnings, time.Now), "t2", codexProcess{
		running:       func() bool { return false },
		writableFiles: func(context.Context) ([]string, error) { return nil, errors.New("gone") },
	}, hc.pause)
	if warnings.String() != "" || len(hc.calls()) != 0 || len(hc.pauses()) != 0 {
		t.Errorf("warnings %q, calls %q", warnings.String(), hc.calls())
	}
}

func TestLauncherWatchesANewCodexTranscript(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "sxf")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build sxf: %v\n%s", err, out)
	}
	lsof, err := exec.LookPath("lsof")
	if runtime.GOOS == "darwin" {
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(lsof, filepath.Join(dir, "lsof")); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(dir, "codex"), "#!/bin/sh\nexec 9>>\"$TRANSCRIPT\"\n/bin/sleep 3\n", 0o755)
	transcript := filepath.Join(dir, mainRollout)
	put(t, transcript, `{"type":"session_meta","payload":{"source":"cli","thread_source":"user"}}`+"\n", 0o600)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{want: "warning: could not write the label transcript=codex:01a2560f-0d80-7201-aac4-56188530b6b6"},
		{args: []string{"resume", "01a2560f-0d80-7201-aac4-56188530b6b6"}},
	} {
		command := exec.CommandContext(t.Context(), binary, append([]string{"agent-env", "TRANSCRIPT", "--", "codex"}, tc.args...)...)
		command.Env = []string{"PATH=" + dir, "HC_TERMINAL_ID=t2", "TRANSCRIPT=" + transcript}
		var stdout, stderr strings.Builder
		command.Stdout, command.Stderr = &stdout, &stderr
		if err := command.Run(); err != nil {
			t.Fatalf("agent-env: %v\n%s", err, &stderr)
		}
		if got := stderr.String(); !strings.HasPrefix(got, tc.want) || (tc.want == "") != (got == "") || stdout.String() != "" {
			t.Errorf("codex %q: stderr = %q, stdout %q, want %q", tc.args, got, &stdout, tc.want)
		}
	}
}
