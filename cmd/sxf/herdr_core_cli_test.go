package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBuiltCLIRejectsInvalidHerdrCoreBeforeContactingHerdr(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	path := filepath.Join(r.root, ".sxf/config/access.local")
	for _, config := range []string{
		"[herdr]\ncore = unexpected-secret-value\n",
		"[herdr]\ncore=shared\ncore=dedicated\n",
		"[herdr]\ncores=dedicated\n",
	} {
		put(t, path, config, 0o600)
		out, err := r.invoke(r.root, filepath.Join(releases, "v1.0.0"), "ticket", "7")
		if err == nil || !strings.Contains(out, path) || !strings.Contains(out, "core") || strings.Contains(out, "unexpected-secret-value") {
			t.Fatalf("invalid Herdr setting: %v\n%s", err, out)
		}
		if calls := r.hc.calls(); len(calls) != 0 {
			t.Fatalf("invalid setting contacted Herdr: %v", calls)
		}
	}
}

func TestDedicatedCoreEnvironmentContract(t *testing.T) {
	if os.Getenv("SXF_REQUIRE_HC") != "1" {
		t.Skip("set SXF_REQUIRE_HC=1 to check dedicated core startup against real Herdr")
	}
	shared := startRealHCWithEnv(t, []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()})
	h := shared.client()
	sharedProgram := `test -z "${SXF_SCOPE_PROBE+x}" && printf 'unrelated-clear\n'`
	existing := started(t, h, []string{"run", "--json", "--bg", "--name", "existing", "--", "sh", "-c", sharedProgram + "; exec cat"})

	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	useRealHC(t, r.bin)
	workflows := filepath.Join(r.root, ".sxf/config")
	put(t, filepath.Join(workflows, "ticket.md"), "## implement\nskill: sxf-implement\nlead: opus:high\n", 0o644)
	put(t, filepath.Join(workflows, "access.local"), "[herdr]\ncore = dedicated\n[variables]\nSXF_SCOPE_PROBE\nSXF_EMPTY_PROBE\n", 0o600)
	put(t, filepath.Join(r.bin, "claude"), `#!/bin/sh
set -eu
test "${SXF_SCOPE_PROBE-}" = synthetic-permitted
test "${SXF_EMPTY_PROBE+x}" = x
test -z "$SXF_EMPTY_PROBE"
test -z "${SXF_DENY_PROBE+x}"
test -n "$HC_TERMINAL_ID"
test "$HC_TERMINAL_ID" != inherited-address
test "$HC_TERMINAL_SOCKET" = "$HC_SOCKET"
test "$TERM_PROGRAM" != inherited-terminal
sxf agent done
`, 0o755)
	r.extra = append(slices.Clone(shared.env),
		"HOME="+r.home,
		"XDG_DATA_HOME="+filepath.Join(r.home, "data"),
		"PATH="+r.bin+":"+os.Getenv("PATH"),
		"XDG_RUNTIME_DIR="+shared.dir,
		"HC_SOCKET="+filepath.Join(shared.dir, "herdr-core", shared.session+".sock"),
		"HC_TERMINAL_ID=inherited-address",
		"HC_TERMINAL_SOCKET="+filepath.Join(shared.dir, "herdr-core", shared.session+".sock"),
		"TERM_PROGRAM=inherited-terminal",
		"SXF_SCOPE_PROBE=synthetic-permitted",
		"SXF_EMPTY_PROBE=",
		"SXF_DENY_PROBE=synthetic-denied",
	)
	out, err := r.run()
	match := dedicatedCoreLine.FindStringSubmatch(out)
	if len(match) == 3 {
		dedicated := &realHC{t: t, dir: shared.dir, env: append(slices.Clone(shared.env), "HC_SESSION="+match[1], "HC_SOCKET="+match[2])}
		t.Cleanup(dedicated.cleanUp)
	}
	if err != nil || len(match) != 3 || !strings.Contains(out, "phase implement: done") || strings.Contains(out, "synthetic-") {
		t.Fatalf("dedicated start: %v\n%s", err, out)
	}
	if got := mustHC(t, h, "read", existing); !strings.Contains(got, "unrelated-clear") {
		t.Fatal("the existing unrelated terminal lost its history")
	}
	if item, err := h.get(t.Context(), existing); err != nil || item.State != "live" {
		t.Fatalf("existing unrelated terminal did not stay live: %v", err)
	}
	if got := mustHC(t, h, "run", "--", "sh", "-c", sharedProgram); !strings.Contains(got, "unrelated-clear") {
		t.Fatal("a later terminal on the unrelated core inherited the dedicated environment")
	}
	for _, name := range []string{"herdr-core.json", "ticket-7.json"} {
		data, err := os.ReadFile(filepath.Join(r.root, ".sxf/runs", name))
		if err != nil || strings.Contains(string(data), "synthetic-") {
			t.Fatalf("unexpected startup or access information in %s: %v", name, err)
		}
	}
}

func TestBuiltCLIStartsTicketAndSpecOnOneDedicatedCheckoutCore(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	r.extra = []string{"HC_SESSION=unrelated", "HC_SOCKET=/unrelated.sock", "HC_TERMINAL_ID=unrelated-terminal"}

	run := func(root, kind, address string) string {
		t.Helper()
		r.hc.expect(turnEnds(address, "done").label("verdict", "done"))
		out, err := r.invoke(root, filepath.Join(releases, "v1.0.0"), kind, "7")
		if err != nil || !strings.Contains(out, "phase implement: done") {
			t.Fatalf("%s start: %v\n%s", kind, err, out)
		}
		return dedicatedCoreSummary(t, out)[1]
	}
	first := run(r.root, "ticket", "t1")
	r.extra = append(r.extra, `SXF_TEST_RELATIONSHIPS={"data":{"node":{"parent":null,"subIssues":{"totalCount":1}}}}`)
	if next := run(r.root, "spec", "t2"); next != first {
		t.Fatalf("same checkout selected %s and %s", first, next)
	}

	clone := filepath.Join(filepath.Dir(r.root), "clone")
	r.git(filepath.Dir(r.root), "clone", "origin", "clone")
	configureDedicatedCore(t, clone)
	other := run(clone, "spec", "t3")
	if other == first {
		t.Fatalf("separate checkouts both selected %s", first)
	}

	var starts, leads []string
	for _, request := range r.hc.cliRequests() {
		if request.Terminal != "" || request.Socket == "/unrelated.sock" || (request.Session != first && request.Session != other) {
			t.Fatalf("Herdr call inherited unrelated routing: %+v", request)
		}
		switch request.Args[0] {
		case "server":
			starts = append(starts, request.Session)
		case "ls":
			if !slices.Contains(starts, request.Session) {
				t.Fatalf("a query selected %s before explicit startup", request.Session)
			}
		case "run":
			leads = append(leads, request.Session)
		}
	}
	if !slices.Equal(starts, []string{first, first, other}) || !slices.Equal(leads, starts) {
		t.Fatalf("core startup sessions %v, lead sessions %v", starts, leads)
	}
}

func TestBuiltCLIRefusesConflictingDedicatedCore(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	r.hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	out, err := r.run()
	if err != nil {
		t.Fatalf("initial dedicated start: %v\n%s", err, out)
	}
	socket := dedicatedCoreSummary(t, out)[2]
	put(t, socket, "foreign endpoint", 0o600)
	t.Cleanup(func() { _ = os.Remove(socket) })
	out, err = r.run()
	if err == nil || !strings.Contains(out, "socket path is occupied") {
		t.Fatalf("conflicting socket: %v\n%s", err, out)
	}
	if contents, err := os.ReadFile(socket); err != nil || string(contents) != "foreign endpoint" {
		t.Fatalf("Saxby changed a conflicting socket path: %v", err)
	}
	if err := os.Remove(socket); err != nil {
		t.Fatal(err)
	}

	registration := filepath.Join(r.root, ".sxf/runs/herdr-core.json")
	if err := os.Remove(registration); err != nil {
		t.Fatal(err)
	}
	out, err = r.run()
	if err == nil || !strings.Contains(out, "cannot reserve existing") {
		t.Fatalf("unowned session: %v\n%s", err, out)
	}
	if launches := len(r.hc.runCommands()); launches != 1 {
		t.Fatalf("conflicting core started another lead (%d total)", launches)
	}
}

func TestBuiltCLIRetriesDedicatedCoreStartupWithoutLeakingDiagnostics(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	r.hc.breaks("hc server start --json", errors.New("SYNTHETIC-PRIVATE-DIAGNOSTIC"))
	out, err := r.run()
	if err == nil || !strings.Contains(out, "hc server start failed") || strings.Contains(out, "SYNTHETIC-PRIVATE-DIAGNOSTIC") {
		t.Fatalf("failed dedicated start: %v\n%s", err, out)
	}
	if launches := len(r.hc.runCommands()); launches != 0 {
		t.Fatal("failed core startup still started a lead")
	}
	r.hc.breaks("hc server start --json", nil)
	request := r.hc.cliRequests()[0]
	conflict := filepath.Join(request.StateHome, "herdr-core", request.Session)
	if err := os.MkdirAll(conflict, 0o700); err != nil {
		t.Fatal(err)
	}
	out, err = r.run()
	if err == nil || !strings.Contains(out, "cannot reserve existing") || len(r.hc.cliRequests()) != 1 {
		t.Fatalf("pending registration adopted unexpected state: %v\n%s", err, out)
	}
	if err := os.Remove(conflict); err != nil {
		t.Fatalf("unexpected state was changed: %v", err)
	}
	r.hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	out, err = r.run()
	if err != nil || !strings.Contains(out, "phase implement: done") {
		t.Fatalf("retry after failed dedicated start: %v\n%s", err, out)
	}
}

func configureDedicatedCore(t *testing.T, root string) {
	t.Helper()
	config := filepath.Join(root, ".sxf/config")
	for _, kind := range []string{"ticket", "spec"} {
		put(t, filepath.Join(config, kind+".md"), "## implement\nskill: sxf-implement\nlead: opus:high\n", 0o644)
	}
	put(t, filepath.Join(config, "access.local"), "[herdr]\ncore = dedicated\n", 0o600)
}

var dedicatedCoreLine = regexp.MustCompile(`(?m)^.*dedicated Herdr core (sxf-[a-f0-9]+) \(([^\n]+)\)$`)

func dedicatedCoreSummary(t *testing.T, out string) []string {
	t.Helper()
	summary := dedicatedCoreLine.FindStringSubmatch(out)
	if summary == nil {
		t.Fatalf("missing dedicated core summary:\n%s", out)
	}
	return summary
}

func TestBuiltCLIConcurrentDedicatedStartsShareTheCheckoutCore(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	r.git(r.root, "push", "origin", "HEAD:refs/heads/issue-8")
	r.hc.expect(turnEnds("t1", "done").label("verdict", "done"), turnEnds("t2", "done").label("verdict", "done"))

	starting, unblock := make(chan struct{}, 2), make(chan struct{})
	release := sync.OnceFunc(func() { close(unblock) })
	defer release()
	r.hc.onCall(func(call string) {
		if call == "hc server start --json" {
			starting <- struct{}{}
			<-unblock
		}
	})
	type outcome struct {
		out []byte
		err error
	}
	start := func(issue string) <-chan outcome {
		ch := make(chan outcome, 1)
		cmd := r.command(r.root, r.newer, "ticket", issue)
		go func() {
			out, err := cmd.CombinedOutput()
			ch <- outcome{out, err}
		}()
		return ch
	}
	first := start("7")
	select {
	case <-starting:
	case r := <-first:
		t.Fatalf("first run exited before starting the core: %v\n%s", r.err, r.out)
	case <-time.After(10 * time.Second):
		t.Fatal("first run did not reach explicit startup")
	}
	second := start("8")
	select {
	case <-starting:
		t.Fatal("the second start reached Herdr while the first was still claiming the core")
	case r := <-second:
		t.Fatalf("second run exited while the first was still starting: %v\n%s", r.err, r.out)
	case <-time.After(400 * time.Millisecond):
	}
	release()

	sessions := make(map[string]bool)
	for _, result := range []<-chan outcome{first, second} {
		select {
		case r := <-result:
			if r.err != nil {
				t.Fatalf("concurrent start: %v\n%s", r.err, r.out)
			}
			sessions[dedicatedCoreSummary(t, string(r.out))[1]] = true
		case <-time.After(10 * time.Second):
			t.Fatal("concurrent run did not finish")
		}
	}
	if len(sessions) != 1 || len(r.hc.runCommands()) != 2 {
		t.Fatalf("two new runs did not start on one dedicated core: %v", sessions)
	}
}

func TestBuiltCLICoreSettingChangeKeepsRecordedRunOnItsCore(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	for _, dedicated := range []bool{false, true} {
		name := "shared"
		if dedicated {
			name = "dedicated"
		}
		t.Run(name, func(t *testing.T) {
			r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
			configureDedicatedCore(t, r.root)
			path := filepath.Join(r.root, ".sxf/config/access.local")
			put(t, path, "[herdr]\ncore = "+name+"\n", 0o600)
			session := "original-shared-core"
			r.extra = []string{"HC_SESSION=" + session}
			out, err := r.run()
			if err == nil || !strings.Contains(out, "lead agent t1") {
				t.Fatalf("expected an unfinished lead: %v\n%s", err, out)
			}
			next := "dedicated"
			if dedicated {
				session = dedicatedCoreSummary(t, out)[1]
				next = "shared"
			}
			put(t, path, "[herdr]\ncore = "+next+"\n", 0o600)
			r.hc.expect(turnEnds("t2", "done").label("verdict", "done"))
			out, err = r.invoke(r.root, filepath.Join(releases, "v1.0.0"), "ticket", "7", "--resume", "implement")
			if err != nil || !strings.Contains(out, "phase implement: done") {
				t.Fatalf("restart after changing the core setting: %v\n%s", err, out)
			}
			for _, request := range r.hc.cliRequests() {
				if request.Session != session {
					t.Fatalf("recorded run moved from %s to %s", session, request.Session)
				}
			}
		})
	}
}
