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
	sharedProgram := `test -z "${SXF_SCOPE_PROBE+x}${GITHUB_TOKEN+x}" && printf 'unrelated-clear\n'`
	existing := started(t, h, []string{"run", "--json", "--bg", "--name", "existing", "--", "sh", "-c", sharedProgram + "; exec cat"})

	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	useRealHC(t, r.bin)
	workflows := filepath.Join(r.root, ".sxf/config")
	put(t, filepath.Join(workflows, "ticket.md"), "## implement\nskill: sxf-implement\nlead: opus:high\n", 0o644)
	put(t, filepath.Join(workflows, "access.local"), "[herdr]\ncore = dedicated\n[variables]\nSXF_SCOPE_PROBE\nSXF_EMPTY_PROBE\n", 0o600)
	expected := filepath.Join(r.home, "expected")
	put(t, expected, "x:synthetic-permitted", 0o600)
	put(t, filepath.Join(r.bin, "claude"), `#!/bin/sh
set -eu
test "${SXF_SCOPE_PROBE+x}:${SXF_SCOPE_PROBE-}" = "$(cat "$HOME/expected")"
test "${SXF_EMPTY_PROBE+x}" = x
test -z "$SXF_EMPTY_PROBE"
test -z "${SXF_DENY_PROBE+x}"
test -n "$HC_TERMINAL_ID"
test "$HC_TERMINAL_ID" != inherited-address
test "$HC_TERMINAL_SOCKET" = "$HC_SOCKET"
test "$TERM_PROGRAM" != inherited-terminal
if test "${SXF_SCOPE_PROBE-}" = synthetic-permitted; then
    test "$GITHUB_TOKEN" = synthetic-expired
    case "$PWD" in
      */issue-8)
        `+report("blocked")+`
        exec cat ;;
    esac
    exec sxf agent blocked "credentials expired"
fi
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
		"GITHUB_TOKEN=synthetic-expired",
		"SXF_EMPTY_PROBE=",
		"SXF_DENY_PROBE=synthetic-denied",
	)
	out, err := r.run()
	match := dedicatedCoreLine.FindStringSubmatch(out)
	var dedicated *realHC
	if len(match) == 3 {
		dedicated = &realHC{t: t, dir: shared.dir, env: append(slices.Clone(shared.env), "HC_SESSION="+match[1], "HC_SOCKET="+match[2])}
		t.Cleanup(dedicated.cleanUp)
	}
	if err == nil || len(match) != 3 || !strings.Contains(out, "phase verdict: blocked: credentials expired") || strings.Contains(out, "synthetic-") {
		t.Fatalf("dedicated start: %v\n%s", err, out)
	}
	r.git(r.root, "push", "origin", "HEAD:refs/heads/issue-8")
	out, err = r.invoke(r.root, r.newer, "ticket", "8")
	if err == nil || !strings.Contains(out, "waiting for a human") || strings.Contains(out, "synthetic-") {
		t.Fatalf("second blocked ticket: %v\n%s", err, out)
	}
	active, err := dedicated.client().list(t.Context(), map[string]string{labelLead: "true", labelIssue: "8"})
	if err != nil || len(active) != 1 {
		t.Fatalf("expected one open lead terminal for ticket 8: %v, %v", active, err)
	}
	mustHC(t, dedicated.client(), "kill", active[0].Address, "--json")
	path := filepath.Join(r.root, ".sxf/runs/ticket-7.json")
	before := readAccessRecord(t, path)
	waitForDedicatedTerminalsToExit(t, dedicated.client())
	put(t, filepath.Join(workflows, "access.local"), "[herdr]\ncore = dedicated\n[variables]\nGITHUB_SERVER_URL\n", 0o600)
	r.extra = append(r.extra, "GITHUB_TOKEN=synthetic-new-credential", "GITHUB_SERVER_URL=https://synthetic.example")
	original := readTestFile(t, filepath.Join(r.bin, "claude"))
	put(t, filepath.Join(r.bin, "claude"), `#!/bin/sh
set -eu
test "$GITHUB_TOKEN" = synthetic-new-credential
case "$PWD" in
  */issue-7) test "$GITHUB_SERVER_URL" = https://synthetic.example ;;
  */issue-8) test -z "${GITHUB_SERVER_URL+x}" ;;
  *) exit 1 ;;
esac
test -z "${SXF_SCOPE_PROBE+x}"
sxf agent done
`, 0o755)
	out, err = r.run("--resume", "implement", "--refresh-access")
	requireCoordinationOutput(t, out, err, "phase implement: done")
	after := readAccessRecord(t, path)
	if before.Completed || !after.Completed || after.RunID != before.RunID || after.Attempt == before.Attempt {
		t.Fatal("expected a fresh attempt in the blocked run")
	}
	if strings.Contains(out, "synthetic") || !slices.Equal(dedicatedCoreSummary(t, out)[1:], match[1:]) {
		t.Fatal("access refresh exposed a credential or changed the core")
	}
	r.extra = append(r.extra, "GITHUB_TOKEN=synthetic-other-shell")
	out, err = r.invoke(r.root, r.newer, "ticket", "8", "--resume", "implement")
	requireCoordinationOutput(t, out, err, "phase implement: done")
	if strings.Contains(out, "synthetic") || !slices.Equal(dedicatedCoreSummary(t, out)[1:], match[1:]) {
		t.Fatal("second restart exposed a credential or changed the core")
	}
	put(t, filepath.Join(r.bin, "claude"), string(original), 0o755)
	put(t, filepath.Join(workflows, "access.local"), "[herdr]\ncore = dedicated\n[variables]\nSXF_SCOPE_PROBE\nSXF_EMPTY_PROBE\n", 0o600)
	for _, value := range []struct {
		env, want string
	}{
		{"SXF_SCOPE_PROBE=synthetic-changed", "x:synthetic-changed"},
		{"SXF_SCOPE_PROBE=", "x:"},
		{"", ":"},
	} {
		waitForDedicatedTerminalsToExit(t, dedicated.client())
		put(t, expected, value.want, 0o600)
		r.extra = slices.DeleteFunc(r.extra, func(entry string) bool { return strings.HasPrefix(entry, "SXF_SCOPE_PROBE=") })
		if value.env != "" {
			r.extra = append(r.extra, value.env)
		}
		out, err = r.run()
		if err != nil || !strings.Contains(out, "phase implement: done") || strings.Contains(out, "synthetic-") {
			t.Fatalf("dedicated refresh: %v\n%s", err, out)
		}
		if got := dedicatedCoreSummary(t, out); !slices.Equal(got[1:], match[1:]) {
			t.Fatal("refresh changed the dedicated core route")
		}
	}
	waitForDedicatedTerminalsToExit(t, dedicated.client())
	put(t, filepath.Join(r.bin, "claude"), `#!/bin/sh
set -eu
test "${SXF_SCOPE_PROBE-}" = synthetic-busy
case "$PWD" in
  */delegated)
    `+report("idle")+`
    read -r task
    touch "$HOME/delegated"
    sxf agent done "environment observed"
    ;;
  */issue-7)
    `+report("blocked")+`
    while test ! -f "$HOME/ready-to-resume"; do sleep 0.1; done
    `+report("idle")+`
    read -r continued
    test "$SXF_SCOPE_PROBE" = synthetic-busy
    mkdir -p delegated
    sxf agent start --model opus --effort high --cwd delegated "check the environment"
    for attempt in 1 2 3 4 5; do
      test ! -f "$HOME/delegated" || break
      sleep 1
    done
    test -f "$HOME/delegated"
    sxf agent done
    ;;
  *) sxf agent done ;;
esac
`, 0o755)
	r.extra = append(r.extra, "SXF_SCOPE_PROBE=synthetic-busy")
	out, err = r.run()
	if err == nil || !strings.Contains(out, "waiting for a human") {
		t.Fatalf("expected a live lead to wait for continuation: %v\n%s", err, out)
	}
	r.extra = append(r.extra, "SXF_SCOPE_PROBE=synthetic-new-shell")
	out, err = r.invoke(r.root, r.newer, "ticket", "8")
	requireCoordinationOutput(t, out, err, "reusing the environment", "Recent shell environment changes may not apply", "phase implement: done")
	hc := dedicated.client()
	leads, err := hc.list(t.Context(), map[string]string{labelLead: "true", labelIssue: "7"})
	if err != nil || len(leads) != 1 {
		t.Fatalf("could not find original lead before resume: %v, %v", leads, err)
	}
	put(t, filepath.Join(r.home, "ready-to-resume"), "", 0o600)
	for deadline := time.Now().Add(5 * time.Second); ; {
		lead, err := hc.get(t.Context(), leads[0].Address)
		if err == nil && lead.Status.State == "idle" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("original lead did not become idle before resume: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	out, err = r.run("--resume")
	if err != nil {
		t.Log(mustHC(t, hc, "read", leads[0].Address))
	}
	requireCoordinationOutput(t, out, err, "phase implement: done")
	if strings.Contains(out, "synthetic-") {
		t.Fatalf("resume disclosed a synthetic value:\n%s", out)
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
	for _, name := range []string{"herdr-core.json", "ticket-7.json", "ticket-8.json"} {
		data, err := os.ReadFile(filepath.Join(r.root, ".sxf/runs", name))
		if err != nil || strings.Contains(string(data), "synthetic-") {
			t.Fatalf("unexpected startup or access information in %s: %v", name, err)
		}
	}
}

func TestBuiltCLIRefreshFailurePreservesRunRecord(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	r.hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	out, err := r.run()
	requireCoordinationOutput(t, out, err, "phase implement: done")
	r.hc.finish("t1")
	path := filepath.Join(r.root, ".sxf/runs/ticket-7.json")
	before := string(readTestFile(t, path))

	const restart = "hc server restart --fresh --json"
	const privateDiagnostic = "SYNTHETIC-PRIVATE-DIAGNOSTIC"
	r.hc.breaks(restart, errors.New(privateDiagnostic))
	out, err = r.run()
	if err == nil || !strings.Contains(out, "environment refresh could not be confirmed") || strings.Contains(out, privateDiagnostic) {
		t.Fatalf("refresh failure: %v\n%s", err, out)
	}
	marker := filepath.Join(r.root, ".sxf/runs/herdr-refresh.json")
	if err := os.Rename(marker, marker+".previous"); err != nil {
		t.Fatalf("could not move the failed handoff marker aside: %v", err)
	}
	r.hc.breaks(restart, nil)
	r.hc.breaks("hc exec", errors.New(privateDiagnostic))
	out, err = r.run()
	if err == nil || !strings.Contains(out, "environment handoff could not be confirmed") || strings.Contains(out, privateDiagnostic) {
		t.Fatalf("unverified environment handoff: %v\n%s", err, out)
	}
	if len(r.hc.runCommands()) != 1 || string(readTestFile(t, path)) != before {
		t.Fatal("failed refresh changed the run record or started a new lead")
	}
}

func TestBuiltCLIProtectsAnInterruptedDedicatedRefresh(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	r.git(r.root, "push", "origin", "HEAD:refs/heads/issue-8")
	r.hc.expect(turnEnds("t1", "done").label("verdict", "done"))
	out, err := r.run()
	requireCoordinationOutput(t, out, err, "phase implement: done")
	r.hc.finish("t1")

	restarting, unblock := make(chan struct{}), make(chan struct{})
	defer close(unblock)
	r.hc.onCall(func(call string) {
		if call == "hc server restart --fresh --json" {
			close(restarting)
			<-unblock
		}
	})
	first := r.command(r.root, r.newer, "ticket", "7")
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = first.Process.Kill()
		_ = first.Wait()
	}()
	select {
	case <-restarting:
	case <-time.After(10 * time.Second):
		t.Fatal("the first supervisor never reached the refresh")
	}
	r.hc.onCall(nil)
	if err := first.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = first.Wait()

	out, err = r.invoke(r.root, r.newer, "ticket", "8")
	if err == nil || !strings.Contains(out, "an interrupted environment refresh is unresolved") ||
		!strings.Contains(out, "herdr-refresh.json") || len(r.hc.runCommands()) != 1 {
		t.Fatalf("new run proceeded during an interrupted refresh: %v\n%s", err, out)
	}
	restarts := slices.DeleteFunc(r.hc.calls(), func(call string) bool { return call != "hc server restart --fresh --json" })
	if len(restarts) != 1 {
		t.Fatalf("an interrupted refresh triggered %d restarts", len(restarts))
	}
}

func waitForDedicatedTerminalsToExit(t *testing.T, hc hcClient) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		terms, err := hc.list(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(terms) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("dedicated core still has live terminals")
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
	for i, result := range []<-chan outcome{first, second} {
		select {
		case r := <-result:
			if r.err != nil {
				t.Fatalf("concurrent start: %v\n%s", r.err, r.out)
			}
			sessions[dedicatedCoreSummary(t, string(r.out))[1]] = true
		case <-time.After(time.Minute):
			t.Fatalf("concurrent run %d did not finish after %d Herdr calls", i+1, len(r.hc.calls()))
		}
	}
	if len(sessions) != 1 || len(r.hc.runCommands()) != 2 {
		t.Fatalf("two new runs did not start on one dedicated core: %v", sessions)
	}
}

func TestBuiltCLIProtectsInterruptedDedicatedLaunch(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	r.git(r.root, "push", "origin", "HEAD:refs/heads/issue-8")

	launching, unblock := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(unblock) })
	defer release()
	r.hc.breaks("hc run", errors.New("launch was not acknowledged"))
	r.hc.onCall(func(call string) {
		if strings.HasPrefix(call, "hc run ") && strings.Contains(call, "issue=7") {
			close(launching)
			<-unblock
		}
	})
	first := r.command(r.root, r.newer, "ticket", "7")
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = first.Process.Kill()
		_ = first.Wait()
	}()
	select {
	case <-launching:
	case <-time.After(10 * time.Second):
		t.Fatal("first run never attempted to launch its lead")
	}
	r.hc.onCall(nil)
	r.hc.breaks("hc run", nil)
	second := func(address string) {
		t.Helper()
		r.hc.expect(turnEnds(address, "done").label("verdict", "done"))
		out, err := r.invoke(r.root, r.newer, "ticket", "8")
		requireCoordinationOutput(t, out, err, "WARNING:", "Skipped refresh because ticket #7 is unfinished", "phase implement: done")
		if strings.Index(out, "WARNING:") > strings.Index(out, "phase implement: lead agent") {
			t.Fatalf("warning came after launch:\n%s", out)
		}
		r.hc.finish(address)
	}
	second("t1")
	refuseRefresh := func(reason string) {
		t.Helper()
		out, err := r.invoke(r.root, r.newer, "ticket", "8", "--resume", "implement", "--refresh-access")
		if err == nil || !strings.Contains(out, reason) || slices.Contains(r.hc.calls(), "hc server restart --fresh --json") {
			t.Fatalf("refresh during interrupted launch: %v\n%s", err, out)
		}
	}
	refuseRefresh("ticket #7 may still have a supervisor")
	if err := first.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = first.Wait()
	release()
	second("t2")
	refuseRefresh("cannot verify that the lead for ticket #7 exited")

	r.hc.expect(turnEnds("t3", "done").label("verdict", "done"))
	out, err := r.run("--resume", "implement")
	requireCoordinationOutput(t, out, err, "phase implement: done")
}

func TestBuiltCLIReusesDedicatedCoreWithAnUnaccountedForLostTerminal(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	r.git(r.root, "push", "origin", "HEAD:refs/heads/issue-8")
	out, err := r.run()
	if err == nil || !strings.Contains(out, "lead agent t1") {
		t.Fatalf("expected an unfinished lead: %v\n%s", err, out)
	}
	r.hc.stopHerdr("stopped_by_restart")
	for _, name := range []string{"ticket-7.json", "ticket-7.json.active"} {
		if err := os.Remove(filepath.Join(r.root, ".sxf/runs", name)); err != nil {
			t.Fatal(err)
		}
	}
	r.hc.expect(turnEnds("t2", "done").label("verdict", "done"))
	out, err = r.invoke(r.root, r.newer, "ticket", "8")
	requireCoordinationOutput(t, out, err, "a lost terminal may still need recovery", "phase implement: done")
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

func TestBuiltCLIExplicitRefreshProtectsOtherRuns(t *testing.T) {
	releases := t.TempDir()
	buildCLIRelease(t, releases, "v1.0.0")
	r := newResumeCLIWithReleases(t, releases, "v1.0.0", "v1.0.0")
	configureDedicatedCore(t, r.root)
	r.git(r.root, "push", "origin", "HEAD:refs/heads/issue-8")
	r.hc.expect(turnEnds("t1", "blocked"))
	out, err := r.run()
	if err == nil || !strings.Contains(out, "waiting for a human") {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	path := filepath.Join(r.root, ".sxf/runs/ticket-7.json")
	before := string(readTestFile(t, path))
	const restart = "hc server restart --fresh --json"
	refuse := func(reason string) {
		t.Helper()
		out, err := r.run("--resume", "implement", "--refresh-access")
		if err == nil || !strings.Contains(out, "--refresh-access") || !strings.Contains(out, reason) {
			t.Fatalf("expected refusal for %s: %v\n%s", reason, err, out)
		}
		if string(readTestFile(t, path)) != before || slices.Contains(r.hc.calls(), restart) {
			t.Fatal("failed refresh replaced run state or restarted Herdr")
		}
	}
	refuse("live terminals")
	r.hc.finish("t1")
	r.hc.expect(turnEnds("t2", "blocked"))
	out, err = r.invoke(r.root, r.newer, "ticket", "8")
	if err == nil || !strings.Contains(out, "waiting for a human") {
		t.Fatalf("second run: %v\n%s", err, out)
	}
	refuse("ticket #8 has a live lead")
	r.hc.stopHerdr("stopped_by_restart")
	refuse("ticket #8 may need its lead revived")
	if len(r.hc.runCommands()) != 2 {
		t.Fatal("failed refresh launched a lead")
	}
}
