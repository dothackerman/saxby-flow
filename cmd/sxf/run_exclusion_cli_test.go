package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestWorkflowSupervisorsExcludeEachOther(t *testing.T) {
	releases := t.TempDir()
	entry := filepath.Join(releases, "vtest")
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-ldflags=-X main.version=vtest", "-o", entry, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	relationships := func(kind string) []string {
		if kind == "spec" {
			return []string{`SXF_TEST_RELATIONSHIPS={"data":{"node":{"parent":null,"subIssues":{"totalCount":1}}}}`}
		}
		return nil
	}
	for _, kinds := range [][2]string{{"ticket", "spec"}, {"spec", "ticket"}} {
		t.Run(kinds[0]+" then "+kinds[1], func(t *testing.T) {
			r := newResumeCLIWithReleases(t, releases, "vtest", "vtest")
			put(t, filepath.Join(r.root, ".sxf/config/spec.md"), originalWorkflow, 0o644)
			ready, release := make(chan struct{}, 1), make(chan struct{})
			r.hc.onCall(func(call string) {
				if strings.HasPrefix(call, "hc wait t1 ") {
					ready <- struct{}{}
					<-release
				}
			})
			r.extra = relationships(kinds[0])
			first := r.command(r.root, entry, kinds[0], "7")
			var log bytes.Buffer
			first.Stdout, first.Stderr = &log, &log
			if err := first.Start(); err != nil {
				t.Fatal(err)
			}
			defer close(release)
			t.Cleanup(func() {
				_ = first.Process.Kill()
				_ = first.Wait()
			})
			select {
			case <-ready:
				if err := first.Process.Signal(syscall.SIGSTOP); err != nil {
					t.Fatal(err)
				}
				r.hc.onCall(nil)
				release <- struct{}{}
			case <-time.After(10 * time.Second):
				_ = first.Process.Kill()
				_ = first.Wait()
				t.Fatalf("first supervisor did not start a lead:\n%s", &log)
			}
			for _, flags := range [][]string{nil, {"--resume"}, {"--resume", "implement"}} {
				args := append([]string{kinds[1], "7"}, flags...)
				out, err := r.invoke(r.root, r.newer, args...)
				if err == nil || !strings.Contains(out, "locked") || strings.Contains(out, "reading") {
					t.Errorf("competing %v prepared a run or missed the lock: %v\n%s", args, err, out)
				}
			}
			if got := len(r.hc.runCommands()); got != 1 {
				t.Errorf("started %d leads, want 1", got)
			}
			clone := filepath.Join(filepath.Dir(r.root), "clone")
			r.git(filepath.Dir(r.root), "clone", "origin", "clone")
			put(t, filepath.Join(clone, ".sxf/config/spec.md"), originalWorkflow, 0o644)
			r.hc.add(fakeTerm{address: "vanishing", cwd: r.worktree, labels: map[string]string{labelIssue: "7", "sxf-checkout": r.root}})
			r.hc.onCall(func(call string) {
				if call == "hc get vanishing --json" {
					r.hc.remove("vanishing")
				}
			})
			r.hc.expect(turnEnds("t2", "done").label("verdict", "done"))
			r.extra = relationships(kinds[1])
			if out, err := r.invoke(clone, r.newer, kinds[1], "7", "--resume", "review"); err != nil {
				t.Fatalf("independent clone could not supervise issue #7: %v\n%s", err, out)
			}
			r.hc.onCall(nil)
			if err := first.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			_ = first.Wait()

			record := filepath.Join(r.root, ".sxf/runs", kinds[0]+"-7.json")
			before, err := os.ReadFile(record)
			if err != nil {
				t.Fatal(err)
			}
			for _, flags := range [][]string{nil, {"--resume"}, {"--resume", "implement"}} {
				args := append([]string{kinds[1], "7"}, flags...)
				out, err := r.invoke(r.root, r.newer, args...)
				recover := "sxf " + kinds[0] + " 7 --resume"
				if err == nil || !strings.Contains(out, "unfinished") || !strings.Contains(out, recover) ||
					!strings.Contains(out, recover+" <phase>") || strings.Contains(out, "reading") {
					t.Errorf("competing %v after crash missed recovery guidance: %v\n%s", args, err, out)
				}
			}
			after, err := os.ReadFile(record)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("crash recovery attempts changed %s: %v", record, err)
			}
			otherRecord := filepath.Join(r.root, ".sxf/runs", kinds[1]+"-7.json")
			historical := strings.Replace(string(before), `"kind": "`+kinds[0]+`"`, `"kind": "`+kinds[1]+`"`, 1)
			for _, evidence := range []struct{ record, message string }{
				{historical, "conflicting unfinished runs"},
				{"{broken", "cannot verify the " + kinds[1] + " run record"},
			} {
				put(t, otherRecord, evidence.record, 0o600)
				out, err := r.invoke(r.root, r.newer, kinds[0], "7", "--resume", "implement")
				if err == nil || !strings.Contains(out, evidence.message) ||
					!strings.Contains(out, otherRecord) || !strings.Contains(out, "herdr") || strings.Contains(out, "reading") {
					t.Errorf("unsafe recovery with conflicting evidence: %v\n%s", err, out)
				}
				for path, want := range map[string]string{record: string(before), otherRecord: evidence.record} {
					got, err := os.ReadFile(path)
					if err != nil || string(got) != want {
						t.Fatalf("rejected recovery changed %s: %v", path, err)
					}
				}
			}
			if err := os.Remove(otherRecord); err != nil {
				t.Fatal(err)
			}
			inv := invocation{Kind: kinds[0], Issue: "7"}
			stale, err := loadRunRecord(r.root, inv)
			if err != nil || stale == nil {
				t.Fatalf("load crashed run: %v", err)
			}
			stale.Completed, stale.RunID = true, strings.Repeat("0", 32)
			if err := saveRunRecord(r.root, inv, stale); err != nil {
				t.Fatal(err)
			}
			checkStale := func() {
				t.Helper()
				out, err := r.invoke(r.root, r.newer, kinds[1], "7", "--resume", "review")
				if err == nil || !strings.Contains(out, "hc get t1 --json") || strings.Contains(out, "is pushed") {
					t.Fatalf("stale completed record hid a surviving lead: %v\n%s", err, out)
				}
			}
			checkStale()
			stale.Kind = kinds[1]
			if err := saveRunRecord(r.root, invocation{Kind: stale.Kind, Issue: "7"}, stale); err != nil {
				t.Fatal(err)
			}
			checkStale()
			if err := os.Remove(otherRecord); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(record); err != nil {
				t.Fatal(err)
			}
			for _, state := range []string{"live", "lost"} {
				if state == "lost" {
					r.hc.stopHerdr("server_stop")
				}
				for _, flags := range [][]string{nil, {"--resume"}, {"--resume", "implement"}} {
					args := append([]string{kinds[1], "7"}, flags...)
					out, err := r.invoke(r.root, r.newer, args...)
					if err == nil || !strings.Contains(out, "record is missing") ||
						!strings.Contains(out, kinds[0]+" #7") || !strings.Contains(out, "hc get t1 --json") || strings.Contains(out, "is pushed") {
						t.Errorf("competing %v with %s agents and missing record: %v\n%s", args, state, err, out)
					}
				}
			}
			if err := r.hc.client().label(t.Context(), "t1", map[string]string{"sxf-checkout": "", "sxf-kind": ""}); err != nil {
				t.Fatal(err)
			}
			out, err := r.invoke(r.root, r.newer, kinds[1], "7", "--resume", "implement")
			if err == nil || !strings.Contains(out, "agent for issue #7") || !strings.Contains(out, "hc get t1 --json") {
				t.Errorf("lost agent without workflow labels in the run worktree: %v\n%s", err, out)
			}
			if got := len(r.hc.runCommands()); got != 2 {
				t.Errorf("started %d leads, want one in each clone", got)
			}
		})
	}
}
