package main

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type spec struct {
	name, parent, behaviour string
	labels                  map[string]string
	rm                      bool
}

type world struct {
	h          hcClient
	supervisor phaseSupervisor
	pause      func(context.Context, time.Duration) error
	work       string
	spawn      func(spec) string
	script     func(...step)
	stopHerdr  func()
	answers    func() []rawAnswer
}

func programFor(behaviour string) []string {
	switch behaviour {
	case "working", "ignores-interrupt":
		return program(report("working"))
	case "stops-on-interrupt":
		return program("stty -icanon -echo min 1 time 0", report("working"), "dd bs=1 count=1 >/dev/null 2>&1", report("done"))
	case "reports":
		return program(report("working"), "sleep 1", report("done"))
	case "cycles":
		return program(report("working"), "sleep 0.5", report("done"), "sleep 0.5", report("working"), "sleep 0.5", report("done"))
	case "brief":
		return program(report("working"), "sleep 2", report("done"))
	case "ends":
		return []string{"--", "sh", "-c", "sleep 1"}
	}
	return []string{"--", "sleep", "120"}
}

func spawnArgs(work string, s spec) []string {
	args := []string{"run", "--json", "--bg", "--outlive-parent", "--name", "sxfprobe-" + s.name, "--cwd", work}
	if s.parent == "" {
		args = append(args, "--no-parent")
	} else {
		args = append(args, "--parent", s.parent)
	}
	if s.rm {
		args = append(args, "--rm")
	}
	for _, k := range slices.Sorted(maps.Keys(s.labels)) {
		args = append(args, "--label", k+"="+s.labels[k])
	}
	return append(args, programFor(s.behaviour)...)
}

func fakeWorld(t *testing.T) world {
	f := newFakeHC(t)
	w := world{h: f.client(), supervisor: f.supervisor(discardOutput()), pause: f.pause, work: "/work", script: f.expect, stopHerdr: func() { f.stopHerdr("server_stop") }, answers: f.rawAnswers}
	w.spawn = func(s spec) string {
		address := started(t, w.h, spawnArgs(w.work, s))
		f.behave(address, s.behaviour)
		return address
	}
	return w
}

func realWorld(t *testing.T) world {
	r := startRealHC(t)
	work := filepath.Join(r.dir, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	w := world{h: r.client(), supervisor: r.supervisor(discardOutput()), pause: sleep, work: work, script: func(...step) {}, stopHerdr: r.stopServer, answers: func() []rawAnswer {
		r.mu.Lock()
		defer r.mu.Unlock()
		return slices.Clone(r.answers)
	}}
	w.spawn = func(s spec) string { return started(t, w.h, spawnArgs(w.work, s)) }
	return w
}

func started(t *testing.T, h hcClient, args []string) string {
	t.Helper()
	out, err := h.call(t.Context(), args...)
	if err != nil {
		t.Fatal(err)
	}
	var term terminal
	if err := json.Unmarshal([]byte(out), &term); err != nil || term.Address == "" {
		t.Fatalf("hc run gave no address: %q, %v", out, err)
	}
	return term.Address
}

func object(t *testing.T, text string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return m
}

func rows(t *testing.T, h hcClient, args ...string) map[string]map[string]any {
	t.Helper()
	out, err := h.call(t.Context(), append([]string{"ls", "--json"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	byAddress := map[string]map[string]any{}
	var listing struct{ Terminals []map[string]any }
	if err := json.Unmarshal([]byte(out), &listing); err != nil {
		t.Fatal(err)
	}
	for _, row := range listing.Terminals {
		address, _ := row["address"].(string)
		byAddress[address] = row
	}
	return byAddress
}

func TestHCContract(t *testing.T) {
	t.Run("fake", func(t *testing.T) { contract(t, fakeWorld(t)) })
	t.Run("real", func(t *testing.T) {
		if os.Getenv("SXF_REQUIRE_HC") != "1" {
			t.Skip("set SXF_REQUIRE_HC=1 to run these assertions against the real hc")
		}
		contract(t, realWorld(t))
	})
}

func contract(t *testing.T, w world) {
	ctx := t.Context()
	h := w.h
	wait := func(address string, timeout time.Duration, anyChild bool) waitResult {
		t.Helper()
		result, err := h.wait(ctx, address, timeout, anyChild)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	lead := w.spawn(spec{name: "lead", behaviour: "reports", labels: map[string]string{"lead": "true", "issue": "42", "phase": "implement"}})
	sub := w.spawn(spec{name: "sub", parent: lead, behaviour: "working"})
	plain := w.spawn(spec{name: "plain"})
	wait(lead, 20*time.Second, false)

	byAddress := rows(t, h)
	if status, isString := byAddress[lead]["status"].(string); !isString || status != "done" {
		t.Errorf("ls status of the reporting root = %#v", byAddress[lead]["status"])
	}
	if _, has := byAddress[plain]["status"]; has {
		t.Errorf("ls gives a status for the plain terminal: %#v", byAddress[plain]["status"])
	}
	if _, has := byAddress[lead]["parent"]; has {
		t.Errorf("ls gives a parent for the root: %#v", byAddress[lead]["parent"])
	}
	if byAddress[sub]["parent"] != lead {
		t.Errorf("ls parent of the child = %#v", byAddress[sub]["parent"])
	}

	terms, err := h.list(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]listing{}
	for _, row := range terms {
		listed[row.Address] = row
	}
	if row := listed[lead]; row.Name != "sxfprobe-lead" || row.Cwd != w.work || row.State != "live" || row.Parent != "" {
		t.Errorf("list() of the root = %+v", row)
	}
	if row := listed[sub]; row.Parent != lead || row.State != "live" {
		t.Errorf("list() of the child = %+v", row)
	}

	if got := rows(t, h, "--label", "issue=42", "--label", "lead=true"); len(got) != 1 || got[lead] == nil {
		t.Errorf("ls with labels = %v", got)
	}

	leader, err := h.get(ctx, lead)
	if err != nil {
		t.Fatal(err)
	}
	if leader.Status.State != "done" || !leader.Reported || leader.CreatedMS <= 0 || leader.Labels["issue"] != "42" || leader.Labels["lead"] != "true" {
		t.Errorf("get of the reporting terminal = %+v", leader)
	}
	fullReport := strings.Repeat("x", 32768)
	if err := h.label(ctx, sub, map[string]string{"sxf-report": fullReport}); err != nil {
		t.Fatalf("store full report: %v", err)
	}
	withReport, err := h.get(ctx, sub)
	if err != nil || withReport.Labels["sxf-report"] != fullReport {
		t.Fatalf("read full report: %v", err)
	}
	if status, present := object(t, mustHC(t, h, "get", lead, "--json"))["status"].(map[string]any); !present || status["state"] != "done" {
		t.Errorf("status of the reporting terminal is not an object: %v", status)
	}
	idle, err := h.get(ctx, plain)
	if err != nil {
		t.Fatal(err)
	}
	if status, present := object(t, mustHC(t, h, "get", plain, "--json"))["status"]; !present || status != nil || idle.Reported || idle.Status.State != "" {
		t.Errorf("get of the plain terminal = %+v, status %v", idle, status)
	}

	if address := w.spawn(spec{name: "extra"}); address == "" {
		t.Error("run gave no address")
	}

	start := time.Now()
	done := wait(lead, 20*time.Second, false)
	if time.Since(start) > 2*time.Second || done.Reason != "status" || done.Status != "done" || done.Turn != 1 {
		t.Errorf("wait on a done terminal = %+v after %s", done, time.Since(start))
	}

	out, err := h.call(ctx, "wait", plain, "--timeout", "1", "--json")
	var timeout waitResult
	if jsonErr := json.Unmarshal([]byte(out), &timeout); err != nil || jsonErr != nil || timeout.Reason != "timeout" {
		t.Errorf("wait on a plain terminal = %s, %v, %v", out, err, jsonErr)
	}

	cycling := w.spawn(spec{name: "cycling", behaviour: "cycles"})
	w.script(turnEnds(cycling, "done"), turnEnds(cycling, "done"))
	turn := 0
	for deadline := time.Now().Add(10 * time.Second); turn < 2 && time.Now().Before(deadline); {
		turn = wait(cycling, 2*time.Second, false).Turn
		if turn < 2 {
			_ = w.pause(ctx, 200*time.Millisecond)
		}
	}
	if turn != 2 {
		t.Errorf("turn after two cycles = %d", turn)
	}

	mustHC(t, h, "label", lead, "verdict=blocked: tests")
	if v := terminalLabels(t, h, lead); v["verdict"] != "blocked: tests" {
		t.Errorf("labels = %v", v)
	}
	mustHC(t, h, "label", lead, "verdict=")
	if v := terminalLabels(t, h, lead); v["verdict"] != nil || v["issue"] != "42" {
		t.Errorf("labels after removing verdict = %v", v)
	}

	brief := w.spawn(spec{name: "brief", parent: lead, behaviour: "brief"})
	w.script(childStops(brief, "done"))
	if event := wait(lead, 20*time.Second, true); event.Reason == "" || event.Reason == "timeout" {
		t.Errorf("wait for children = %+v", event)
	}

	boss := w.spawn(spec{name: "boss", behaviour: "reports"})
	wait(boss, 20*time.Second, false)
	kid := w.spawn(spec{name: "kid", parent: boss, behaviour: "working"})
	gone := w.spawn(spec{name: "gone", parent: boss, behaviour: "ends", rm: true})
	w.script(exits(gone))
	if event := wait(gone, 20*time.Second, false); event.Reason != "exit" {
		t.Errorf("wait for the child to end = %+v", event)
	}
	if _, err := h.get(ctx, gone); !exitCode(err, 3) {
		t.Errorf("get of the removed child: %v", err)
	}
	if children, err := h.children(ctx, boss); err != nil || len(children) != 1 || children[0].Address != kid || children[0].Status.State != "working" {
		t.Errorf("children = %+v, %v", children, err)
	}

	for _, args := range [][]string{{"send", lead, "hello"}, {"keep", sub, "--off"}} {
		if _, err := h.call(ctx, args...); err != nil {
			t.Errorf("hc %v: %v", args, err)
		}
	}
	for _, tc := range []struct{ behaviour, outcome string }{
		{"stops-on-interrupt", "stopped"},
		{"ignores-interrupt", "still_working"},
	} {
		target := w.spawn(spec{name: tc.behaviour, parent: lead, behaviour: tc.behaviour})
		wait(target, time.Second, false)
		outcome, err := h.interrupt(ctx, target)
		if err != nil || outcome != tc.outcome {
			t.Errorf("hc interrupt (%s) = %q, %v. Want %q", tc.behaviour, outcome, err, tc.outcome)
		}
	}
	for _, args := range [][]string{{"get", "t99", "--json"}, {"label", "t99", "a=b"}} {
		if _, err := h.call(ctx, args...); !exitCode(err, 3) {
			t.Errorf("hc %v: %v", args, err)
		}
	}

	_ = w.pause(ctx, 50*time.Millisecond)
	second := w.spawn(spec{name: "second", behaviour: "reports", labels: map[string]string{"lead": "true", "issue": "42", "phase": "review"}})
	phases := []phase{{Name: "implement"}, {Name: "review"}}
	index, newest, err := w.supervisor.resumePoint(ctx, runInfo{Issue: "42", Worktree: w.work}, phases)
	if err != nil || newest != second || index != 1 {
		t.Errorf("resumePoint = %d, %s, %v", index, newest, err)
	}

	w.stopHerdr()
	if live, err := h.list(ctx, nil); err != nil || len(live) != 0 {
		t.Errorf("list() after herdr stopped = %+v, %v", live, err)
	}
	finished, err := h.listAll(ctx, map[string]string{"issue": "42", "lead": "true"})
	if err != nil || len(finished) != 2 || !finished[0].lost() || !finished[1].lost() {
		t.Errorf("listAll() of the leads after herdr stopped = %+v, %v", finished, err)
	}
	all, err := h.listAll(ctx, nil)
	if err != nil || !slices.ContainsFunc(all, func(row listing) bool { return row.Address == sub && row.Parent == lead && row.lost() }) {
		t.Errorf("listAll() lost the parent of %s: %+v, %v", sub, all, err)
	}
	mustHC(t, h, "label", lead, "lead=")
	stopped, err := h.get(ctx, lead)
	if err != nil || !stopped.lost() || stopped.Cwd != w.work || len(stopped.Argv) == 0 || stopped.Labels["issue"] != "42" || stopped.Labels["lead"] != "" {
		t.Errorf("get of a lost terminal = %+v, %v", stopped, err)
	}

	recorded := loadRecordings(t)
	for _, a := range w.answers() {
		if a.stdout == "" {
			continue
		}
		r := recorded[a.args[0]]
		var doc any
		if err := json.Unmarshal([]byte(a.stdout), &doc); err != nil {
			t.Errorf("hc %v: %v", a.args, err)
			continue
		}
		for _, problem := range r.misfits("", doc) {
			t.Errorf("hc %v: %s", a.args, problem)
		}
	}
}

func mustHC(t *testing.T, h hcClient, args ...string) string {
	t.Helper()
	out, err := h.call(t.Context(), args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func terminalLabels(t *testing.T, h hcClient, address string) map[string]any {
	t.Helper()
	labels, _ := object(t, mustHC(t, h, "get", address, "--json"))["labels"].(map[string]any)
	return labels
}
