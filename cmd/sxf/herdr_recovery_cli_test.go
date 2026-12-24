package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBuiltCLIDelegatesAndReportsOnTerminalCoreWithConflictingSocket(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	out, err := r.run()
	if err == nil || !strings.Contains(out, "lead agent t1") {
		t.Fatalf("expected an unfinished lead: %v\n%s", err, out)
	}
	core := dedicatedCoreSummary(t, out)
	otherSocket := filepath.Join(r.home, "other.sock")
	other := newFakeHC(t)
	r.hc.routeSocket(otherSocket, other)
	other.add(fakeTerm{address: "t1", cwd: r.worktree})
	other.add(fakeTerm{address: "t2", cwd: r.worktree})
	other.add(fakeTerm{address: "t3", cwd: r.worktree})
	r.extra = []string{"HC_SESSION=" + core[1], "HC_SOCKET=" + otherSocket, "HC_TERMINAL_SOCKET=" + core[2]}

	r.hc.expect(startsIdle("t2"))
	out, err = r.agent("t1", "start", "--model", "opus", "--effort", "high", "--name", "reviewer", "review")
	requireCoordinationOutput(t, out, err, "Assignment submitted")
	r.hc.expect(startsIdle("t3"))
	out, err = r.agent("t2", "start", "--model", "opus", "--effort", "high", "--name", "investigator", "investigate")
	requireCoordinationOutput(t, out, err, "Assignment submitted")
	r.hc.stopHerdr("stopped_by_restart")
	r.hc.expect(startsIdle("t4"), startsIdle("t5"), startsIdle("t6"), turnEnds("t4", "blocked"))
	out, err = r.run("--resume")
	if err == nil || !strings.Contains(out, "waiting for a human") {
		t.Fatalf("resume after Herdr restart: %v\n%s", err, out)
	}
	if r.hc.term("t5").parent != "t4" || r.hc.term("t6").parent != "t5" || len(r.hc.sent("t6")) != 1 {
		t.Fatalf("revival lost a parent or skipped the grandchild's continuation:\n%s", out)
	}
	r.hc.expect(startsIdle("t7"))
	out, err = r.agent("t5", "start", "--model", "opus", "--effort", "high", "--name", "followup", "check a follow-up")
	requireCoordinationOutput(t, out, err, "Assignment submitted")
	if r.hc.term("t7").parent != "t5" {
		t.Fatal("delegation used a retired parent after revival")
	}
	out, err = r.agent("t6", "done", "investigated")
	requireCoordinationOutput(t, out, err)
	out, err = r.agent("t4", "status")
	requireCoordinationOutput(t, out, err, "investigator", "investigated")
	out, err = r.agent("t4", "stop", "reviewer")
	requireCoordinationOutput(t, out, err)
	if otherCalls := other.calls(); len(otherCalls) != 0 {
		t.Fatalf("agent coordination contacted the conflicting core: %v", otherCalls)
	}
	for _, command := range r.hc.runCommands() {
		if !slices.Contains(command, "ORIGINAL_SCOPE") {
			t.Errorf("agent did not get its run's access scope: %q", command)
		}
	}
}

func TestBuiltCLIPrintsManualRevivalCommandsForOriginalCore(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	out, err := r.run()
	if err == nil || !strings.Contains(out, "lead agent t1") {
		t.Fatalf("expected an unfinished lead: %v\n%s", err, out)
	}
	core := dedicatedCoreSummary(t, out)
	r.extra = []string{"HC_TERMINAL_SOCKET=" + core[2]}
	r.hc.expect(startsIdle("t2"))
	out, err = r.agent("t1", "start", "--model", "opus", "--effort", "high", "review")
	requireCoordinationOutput(t, out, err, "Assignment submitted")
	if err := r.hc.client().label(t.Context(), "t2", map[string]string{"interrupted": "resuming"}); err != nil {
		t.Fatal(err)
	}
	r.hc.stopHerdr("stopped_by_restart")
	r.extra = []string{"HC_SOCKET=/unrelated.sock"}
	r.hc.expect(startsIdle("t3"))
	out, err = r.run("--resume")
	if err == nil || !strings.Contains(out, "unclear interruption label") {
		t.Fatalf("expected manual revival of the sub-agent: %v\n%s", err, out)
	}
	for _, line := range []string{"Revive it with:", "clear its label with", "Open the lead agent:"} {
		if !slices.ContainsFunc(strings.Split(out, "\n"), func(row string) bool {
			return strings.Contains(row, line) && strings.Contains(row, "HC_SOCKET="+core[2]+" ")
		}) {
			t.Errorf("guidance %q did not select the original core:\n%s", line, out)
		}
	}
	if !strings.Contains(out, "hc run --bg --outlive-parent --parent t3") || len(r.hc.runCommands()) != 3 {
		t.Fatalf("manual revival did not name the revived lead as parent:\n%s", out)
	}
}

func TestBuiltCLIResumesOriginalCoreAfterShellAndCheckoutUpgrade(t *testing.T) {
	releases := t.TempDir()
	for _, release := range []string{"v1.0.0", "v2.0.0"} {
		buildCLIRelease(t, releases, release)
	}
	for _, setting := range []string{"shared", "dedicated"} {
		t.Run(setting, func(t *testing.T) {
			r := newResumeCLI(t, releases)
			path := filepath.Join(r.root, ".sxf/config/access.local")
			put(t, path, "[herdr]\ncore = "+setting+"\n", 0o600)
			socket := filepath.Join(r.home, "state", "herdr-core", "original", "original.sock")
			r.extra = []string{"HC_SESSION=original"}
			out, err := r.run()
			if err == nil || !strings.Contains(out, "lead agent t1") {
				t.Fatalf("expected an unfinished lead: %v\n%s", err, out)
			}
			if setting == "dedicated" {
				socket = dedicatedCoreSummary(t, out)[2]
			}
			firstAttempt := r.hc.term("t1").labels["sxf-attempt"]
			otherSocket := filepath.Join(r.home, "other.sock")
			other := newFakeHC(t)
			r.hc.routeSocket(otherSocket, other)
			other.add(fakeTerm{address: "t1", cwd: r.worktree})

			r.upgrade()
			next := "dedicated"
			if setting == "dedicated" {
				next = "shared"
			}
			put(t, path, "[herdr]\ncore = "+next+"\n", 0o600)
			r.extra = []string{
				"HC_SESSION=other", "HC_SOCKET=" + otherSocket, "HC_TERMINAL_ID=t1",
				"HC_TERMINAL_SOCKET=" + otherSocket, "XDG_STATE_HOME=" + filepath.Join(r.home, "other-state"),
			}
			r.hc.expect(turnEnds("t1", "blocked"))
			out, err = r.run("--resume")
			if err == nil || !strings.Contains(out, "waiting for a human") || !strings.Contains(out, "run uses recorded sxf version v1.0.0; checkout pins v2.0.0") {
				t.Fatalf("plain resume: %v\n%s", err, out)
			}
			if !strings.Contains(out, "HC_SOCKET="+socket+" ") || len(r.hc.sent("t1")) != 1 || len(r.hc.runCommands()) != 1 {
				t.Fatalf("plain resume did not continue the surviving lead on its original core:\n%s", out)
			}
			r.hc.expect(turnEnds("t2", "done").label("verdict", "done"), turnEnds("t3", "done").label("verdict", "done"))
			out, err = r.run("--resume", "implement")
			requireCoordinationOutput(t, out, err, "phase implement: done", "phase review: done")
			if attempt := r.hc.term("t2").labels["sxf-attempt"]; attempt == "" || attempt == firstAttempt {
				t.Fatal("the named phase restart did not create a fresh attempt")
			}
			for _, command := range r.hc.runCommands() {
				if command[0] != r.older || !slices.Contains(command, "ORIGINAL_SCOPE") || slices.Contains(command, "CHANGED_SCOPE") {
					t.Fatalf("wrong release or access scope: %q", command)
				}
			}
			if calls := other.calls(); len(calls) != 0 {
				t.Fatalf("resume contacted the unrelated core: %v", calls)
			}
		})
	}
}

func TestBuiltCLIRefusesRecoveryWithoutEvidenceOfOriginalCore(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	for _, setting := range []string{"shared", "dedicated", "legacy"} {
		t.Run(setting, func(t *testing.T) {
			r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
			if setting == "dedicated" {
				configureDedicatedCore(t, r.root)
			}
			stateHome := filepath.Join(r.home, "state")
			session := "original"
			originalSocket := filepath.Join(r.home, "original.sock")
			r.extra = []string{"HC_SESSION=" + session, "HC_SOCKET=" + originalSocket}
			out, err := r.run()
			if err == nil || !strings.Contains(out, "lead agent t1") {
				t.Fatalf("expected an unfinished lead: %v\n%s", err, out)
			}
			path := filepath.Join(r.root, ".sxf/runs/ticket-7.json")
			if setting == "dedicated" {
				session = dedicatedCoreSummary(t, out)[1]
			}
			if setting == "legacy" {
				legacy := map[string]json.RawMessage{}
				if err := json.Unmarshal(readTestFile(t, path), &legacy); err != nil {
					t.Fatal(err)
				}
				delete(legacy, "shared_herdr_core")
				if err := saveLocalJSON(path, legacy); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Remove(filepath.Join(stateHome, "herdr-core", session, "core.json")); err != nil {
				t.Fatal(err)
			}
			before := readTestFile(t, path)

			otherSocket := filepath.Join(r.home, "other.sock")
			other := newFakeHC(t)
			r.hc.routeSocket(otherSocket, other)
			other.add(fakeTerm{address: "t1", cwd: r.worktree})
			r.extra = []string{"HC_SESSION=other", "HC_SOCKET=" + otherSocket}
			for _, args := range [][]string{{"--resume"}, {"--resume", "implement"}} {
				out, err = r.run(args...)
				if err == nil || !strings.Contains(strings.ToLower(out), "inspect") || !strings.Contains(out, "Herdr core") {
					t.Fatalf("expected core inspection guidance for %v: %v\n%s", args, err, out)
				}
				if !bytes.Equal(before, readTestFile(t, path)) || len(r.hc.runCommands()) != 1 || len(other.runCommands()) > 0 || len(other.sent("t1")) > 0 {
					t.Fatalf("unverified recovery changed run state or launched work:\n%s", out)
				}
			}
			if setting == "legacy" {
				r.extra = []string{"HC_SESSION=original", "HC_SOCKET=" + originalSocket}
				r.hc.expect(turnEnds("t2", "done").label("verdict", "done"), turnEnds("t3", "done").label("verdict", "done"))
				out, err = r.run("--resume", "implement")
				requireCoordinationOutput(t, out, err, "phase implement: done")
			}
		})
	}
}

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestDedicatedCoreRevivalContract(t *testing.T) {
	if os.Getenv("SXF_REQUIRE_HC") != "1" {
		t.Skip("set SXF_REQUIRE_HC=1 to check revival with real Herdr")
	}
	shared := startRealHCWithEnv(t, []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()})
	sharedAddr := started(t, shared.client(), []string{"run", "--json", "--bg", "--", "sleep", "120"})
	sharedSocket := filepath.Join(shared.dir, "herdr-core", shared.session+".sock")

	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	useRealHC(t, r.bin)
	configureDedicatedCore(t, r.root)
	put(t, filepath.Join(r.root, ".sxf/config/access.local"), "[herdr]\ncore = dedicated\n[variables]\nSXF_WRONG_SOCKET\nSXF_AFTER_CRASH\n", 0o600)
	put(t, filepath.Join(r.bin, "claude"), `#!/bin/sh
set -eu
case "$PWD" in
  */issue-8)
    test "$SXF_AFTER_CRASH" = synthetic-new
    sxf agent done
    exit
    ;;
esac
resumed=
for arg in "$@"; do
    if [ "$arg" = "--resume" ]; then resumed=yes; fi
done
if [ "$resumed" = yes ]; then
    `+report("idle")+`
    read -r continued
    HC_SOCKET="$SXF_WRONG_SOCKET" sxf agent done "revived on original core"
else
    `+report("blocked")+`
fi
exec cat
`, 0o755)
	r.extra = append(slices.Clone(shared.env), "HOME="+r.home, "XDG_DATA_HOME="+filepath.Join(r.home, "data"),
		"PATH="+r.bin+":"+os.Getenv("PATH"), "HC_SOCKET="+sharedSocket, "SXF_WRONG_SOCKET="+sharedSocket)
	out, err := r.run()
	match := dedicatedCoreLine.FindStringSubmatch(out)
	if len(match) != 3 {
		t.Fatalf("dedicated startup: %v\n%s", err, out)
	}
	dedicated := &realHC{t: t, dir: shared.dir, env: append(slices.Clone(shared.env), "HC_SESSION="+match[1], "HC_SOCKET="+match[2])}
	t.Cleanup(dedicated.cleanUp)
	if err == nil || !strings.Contains(out, "waiting for a human") {
		t.Fatalf("expected the original lead to pause: %v\n%s", err, out)
	}
	dedicated.killCore()
	r.git(r.root, "push", "origin", "HEAD:refs/heads/issue-8")
	r.extra = append(r.extra, "SXF_AFTER_CRASH=synthetic-new")
	out, err = r.invoke(r.root, r.newer, "ticket", "8")
	requireCoordinationOutput(t, out, err, "was unreachable", "phase implement: done")
	if strings.Contains(out, "reusing the environment") || strings.Contains(out, "synthetic-new") {
		t.Fatalf("incorrect or sensitive start diagnostic:\n%s", out)
	}

	r.extra = append(r.extra, "XDG_STATE_HOME="+filepath.Join(r.home, "new-state"),
		"HC_TERMINAL_ID="+sharedAddr, "HC_TERMINAL_SOCKET="+sharedSocket)
	out, err = r.run("--resume")
	requireCoordinationOutput(t, out, err, "was lost. Revived it as", "phase implement: done")
	term, err := shared.client().get(t.Context(), sharedAddr)
	if err != nil || term.State != "live" || term.Labels[labelVerdict] != "" {
		t.Fatalf("revival changed the shared terminal: %+v, %v", term, err)
	}
}

func TestBuiltCLIDedicatedRunsKeepSeparateAgentAccessScopes(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	r.git(r.root, "push", "origin", "HEAD:refs/heads/issue-8")

	first, err := r.run()
	if err == nil || !strings.Contains(first, "lead agent t1") {
		t.Fatalf("expected the first run to remain unfinished: %v\n%s", err, first)
	}
	config := filepath.Join(r.root, ".sxf/config")
	put(t, filepath.Join(config, "env.md"), "SECOND_SCOPE\n", 0o644)
	second, err := r.invoke(r.root, r.newer, "ticket", "8")
	if err == nil || !strings.Contains(second, "lead agent t2") {
		t.Fatalf("expected the second run to remain unfinished: %v\n%s", err, second)
	}
	socket := dedicatedCoreSummary(t, first)[2]
	if got := dedicatedCoreSummary(t, second)[2]; got != socket {
		t.Fatalf("runs in the checkout used separate sockets: %q and %q", socket, got)
	}

	r.extra = []string{"HC_TERMINAL_SOCKET=" + socket}
	r.hc.expect(startsIdle("t3"), startsIdle("t4"))
	for _, lead := range []string{"t1", "t2"} {
		out, err := r.agent(lead, "start", "--model", "opus", "--effort", "high", "review")
		requireCoordinationOutput(t, out, err, "Assignment submitted")
	}
	commands := r.hc.runCommands()
	if len(commands) != 4 {
		t.Fatalf("expected two leads and two sub-agents, got %d launches", len(commands))
	}
	put(t, filepath.Join(r.bin, "claude"), `#!/bin/sh
printf '%s/%s' "${ORIGINAL_SCOPE-unset}" "${SECOND_SCOPE-unset}"
`, 0o755)
	r.extra = append(r.extra, "ORIGINAL_SCOPE=first", "SECOND_SCOPE=second")
	for i, command := range commands {
		want := []string{"first/unset", "unset/second"}[i%2]
		out, err := r.command(r.worktree, command[0], command[1:]...).Output()
		if err != nil || string(out) != want {
			t.Errorf("agent %d observed %q, want %q: %v", i+1, out, want, err)
		}
	}
}

func TestBuiltCLICoreSwitchCannotHideMissingRunRecord(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	out, err := r.run()
	if err == nil || !strings.Contains(out, "lead agent t1") {
		t.Fatalf("expected an unfinished lead: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(r.root, ".sxf/runs/ticket-7.json")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(r.root, ".sxf/config/access.local"), "[herdr]\ncore = shared\n", 0o600)
	other := newFakeHC(t)
	socket := filepath.Join(r.home, "other.sock")
	r.hc.routeSocket(socket, other)
	r.extra = []string{"HC_SESSION=other", "HC_SOCKET=" + socket}
	for _, args := range [][]string{nil, {"--resume", "implement"}} {
		out, err := r.run(args...)
		if err == nil || !strings.Contains(out, "record is missing") || len(other.runCommands()) != 0 {
			t.Fatalf("switched cores with an unaccounted lead: %v\n%s", err, out)
		}
	}
}

func TestBuiltCLIRefreshesAfterSuccessfulRevival(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	out, err := r.run()
	if err == nil || !strings.Contains(out, "lead agent t1") {
		t.Fatalf("expected an unfinished lead: %v\n%s", err, out)
	}
	r.hc.stopHerdr("stopped_by_restart")
	r.hc.expect(startsIdle("t2"), turnEnds("t2", "done").label("verdict", "done"))
	out, err = r.run("--resume")
	requireCoordinationOutput(t, out, err, "Revived it as t2", "phase implement: done")
	r.hc.finish("t2")
	r.hc.breaks("hc server restart --fresh --json", os.ErrPermission)
	out, err = r.run()
	if err == nil || !strings.Contains(out, "environment refresh could not be confirmed") {
		t.Fatalf("expected refresh despite retained history: %v\n%s", err, out)
	}
}

func TestBuiltCLIResumesSharedRunWithRelativeSocket(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	r.extra = []string{"HC_SOCKET=./shared.sock"}
	out, err := r.run()
	if err == nil || !strings.Contains(out, "lead agent t1") {
		t.Fatalf("expected an unfinished shared lead: %v\n%s", err, out)
	}
	r.extra = nil
	r.hc.expect(turnEnds("t1", "blocked"))
	out, err = r.run("--resume")
	if err == nil || !strings.Contains(out, "waiting for a human") || !strings.Contains(out, "HC_SOCKET="+filepath.Join(r.root, "shared.sock")) {
		t.Fatalf("expected original socket on resume: %v\n%s", err, out)
	}
}

func TestBuiltCLIRefusesUnidentifiedSharedCoreBeforeStartingRun(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	stateHome := filepath.Join(r.home, "state")
	r.hc.startSharedCore(stateHome)
	lock := filepath.Join(stateHome, "herdr-core", "default", "core.lock")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}

	out, err := r.run()
	if err == nil || !strings.Contains(out, lock) || !strings.Contains(out, "HC_SOCKET") {
		t.Fatalf("expected guidance for selecting the shared core: %v\n%s", err, out)
	}
	if len(r.hc.runCommands()) != 0 {
		t.Fatal("started a lead without a recoverable shared core")
	}
	for _, path := range []string{r.worktree, filepath.Join(r.root, ".sxf/runs/ticket-7.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("expected no %s before identifying the shared core, got %v", path, err)
		}
	}
}
