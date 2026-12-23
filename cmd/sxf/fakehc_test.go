package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const recordingsDir = "testdata/hc"

//go:embed testdata/hc
var recordedFiles embed.FS

type hcBridgeRequest struct {
	Args                                 []string
	Session, Socket, StateHome, Terminal string
}

type hcBridgeReply struct {
	Output string
	Error  string
	Exit   int
}

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "hc" {
		path, err := exec.LookPath(os.Args[0])
		if err != nil {
			newTerminalOutput(time.Now).plainError(err)
			os.Exit(1)
		}
		socket, err := os.Readlink(filepath.Join(filepath.Dir(path), ".hc-bridge"))
		if err != nil {
			newTerminalOutput(time.Now).plainError(err)
			os.Exit(1)
		}
		out := newTerminalOutput(time.Now)
		conn, err := net.Dial("unix", socket)
		if err != nil {
			out.plainError(err)
			os.Exit(1)
		}
		request := hcBridgeRequest{
			Args: os.Args[1:], Session: os.Getenv("HC_SESSION"), Socket: os.Getenv("HC_SOCKET"),
			StateHome: os.Getenv("XDG_STATE_HOME"), Terminal: os.Getenv("HC_TERMINAL_ID"),
		}
		if err := json.NewEncoder(conn).Encode(request); err != nil {
			out.plainError(err)
			os.Exit(1)
		}
		var reply hcBridgeReply
		if err := json.NewDecoder(conn).Decode(&reply); err != nil {
			out.plainError(err)
			os.Exit(1)
		}
		_ = conn.Close()
		if reply.Exit != 0 {
			out.plainError(errors.New(reply.Error))
			os.Exit(reply.Exit)
		}
		out.plain(reply.Output)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func (f *fakeHC) serveCLI(t *testing.T, binDir string) string {
	t.Helper()
	socketDir, err := os.MkdirTemp("", "sxf-hc-")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(socketDir, "socket")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(program, filepath.Join(binDir, "hc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(socket, filepath.Join(binDir, ".hc-bridge")); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var requests sync.WaitGroup
		defer requests.Wait()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			requests.Go(func() {
				defer func() { _ = conn.Close() }()
				var request hcBridgeRequest
				if err := json.NewDecoder(conn).Decode(&request); err != nil {
					return
				}
				out, callErr := f.executeCLI(request)
				reply := hcBridgeReply{Output: out}
				if callErr != nil {
					reply.Exit, reply.Error = 1, callErr.Error()
					if exit, ok := errors.AsType[*exec.ExitError](callErr); ok {
						reply.Exit = exit.ExitCode()
						if len(exit.Stderr) > 0 {
							reply.Error = string(exit.Stderr)
						}
					}
				}
				_ = json.NewEncoder(conn).Encode(reply)
			})
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); <-done; _ = os.RemoveAll(socketDir) })
	return socket
}

type sample struct {
	Args   []string        `json:"args"`
	Exit   int             `json:"exit"`
	Stdout json.RawMessage `json:"stdout"`
	Stderr json.RawMessage `json:"stderr"`
}

type rawAnswer struct {
	args   []string
	stdout string
}

type realHC struct {
	t       testing.TB
	env     []string
	dir     string
	session string
	mu      sync.Mutex
	answers []rawAnswer
}

func hcEnvironment(session, dir string) []string {
	return isolatedHCEnvironment(os.Environ(), session, dir)
}

func isolatedHCEnvironment(base []string, session, dir string) []string {
	var env []string
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "CLAUDE") || strings.HasPrefix(name, "HC_") || strings.HasPrefix(name, "HERDR") || strings.HasPrefix(name, "XDG_") && strings.HasSuffix(name, "_HOME") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"HC_SESSION="+session,
		"XDG_RUNTIME_DIR="+dir,
		"XDG_DATA_HOME="+filepath.Join(dir, "data"),
		"XDG_CONFIG_HOME="+filepath.Join(dir, "config"),
		"XDG_STATE_HOME="+filepath.Join(dir, "state"),
		"XDG_CACHE_HOME="+filepath.Join(dir, "cache"))
}

func startRealHC(t testing.TB) *realHC {
	t.Helper()
	return startRealHCWithEnv(t, os.Environ())
}

func startRealHCWithEnv(t testing.TB, base []string) *realHC {
	t.Helper()
	if _, err := exec.LookPath("hc"); err != nil {
		t.Fatal("hc is not on PATH: ", err)
	}
	dir, err := os.MkdirTemp("/tmp", "sxfhc")
	if err != nil {
		t.Fatal(err)
	}
	session := "sxfprobe-" + strconv.Itoa(os.Getpid())
	r := &realHC{t: t, dir: dir, session: session, env: isolatedHCEnvironment(base, session, dir)}
	verified := false
	t.Cleanup(func() {
		defer func() { _ = os.RemoveAll(dir) }()
		if !verified {
			return
		}
		r.cleanUp()
	})
	ctx := t.Context()
	list, _, code, err := r.call(ctx, "ls", "--all", "--json")
	if err != nil || code != 0 {
		t.Fatalf("hc ls --all --json: exit %d, %v", code, err)
	}
	var listing struct{ Terminals []json.RawMessage }
	if err := json.Unmarshal([]byte(list), &listing); err != nil || len(listing.Terminals) != 0 {
		t.Fatalf("the herdr session %s is not empty: %s, %v", session, list, err)
	}
	status, _, code, err := r.call(ctx, "server", "status")
	if err != nil || code != 0 {
		t.Fatalf("hc server status: exit %d, %v", code, err)
	}
	var core struct {
		Live     int
		Finished int
		UptimeMS int64 `json:"uptime_ms"`
		Holders  []json.RawMessage
	}
	if err := json.Unmarshal([]byte(status), &core); err != nil || core.Live != 0 || core.Finished != 0 || len(core.Holders) != 0 || core.UptimeMS > 30_000 {
		t.Fatalf("the herdr core of session %s is not a new one: %s, %v", session, status, err)
	}
	verified = true
	return r
}

func (r *realHC) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "hc", args...)
	cmd.Env = r.env
	cmd.Dir = r.dir
	cmd.WaitDelay = waitDelay
	return cmd
}

func (r *realHC) call(ctx context.Context, args ...string) (stdout, stderr string, code int, err error) {
	cmd := r.command(ctx, args...)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err = cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code, err = exit.ExitCode(), nil
	}
	return strings.TrimSpace(out.String()), strings.TrimSpace(errs.String()), code, err
}

func (r *realHC) cleanUp() {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.t.Context()), 10*time.Second)
	defer cancel()
	if _, stderr, code, err := r.call(ctx, "server", "stop"); err != nil || code != 0 {
		r.t.Errorf("hc server stop: exit %d, %v: %s", code, err, stderr)
	}
}

func (r *realHC) stopServer() {
	r.t.Helper()
	if _, stderr, code, err := r.call(r.t.Context(), "server", "stop"); err != nil || code != 0 {
		r.t.Fatalf("hc server stop: exit %d, %v: %s", code, err, stderr)
	}
}

func (r *realHC) killCore() {
	r.t.Helper()
	status, _, code, err := r.call(r.t.Context(), "server", "status")
	var core struct {
		PID     int
		Holders []struct{ PID int }
	}
	if err != nil || code != 0 || json.Unmarshal([]byte(status), &core) != nil || core.PID <= 1 || len(core.Holders) == 0 {
		r.t.Fatalf("hc server status: exit %d, %v: %s", code, err, status)
	}
	pids := []int{core.PID}
	for _, holder := range core.Holders {
		pids = append(pids, holder.PID)
	}
	for _, pid := range pids {
		if pid <= 1 {
			r.t.Fatalf("hc server status names process %d: %s", pid, status)
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			r.t.Fatalf("kill %d: %v", pid, err)
		}
	}
	time.Sleep(2 * time.Second)
}

func (r *realHC) client() hcClient {
	return hcClient{exec: func(ctx context.Context, _ string, _ []string, program string, args ...string) (string, error) {
		if program != "hc" {
			return "", exec.ErrNotFound
		}
		out, err := output(ctx, r.command(ctx, args...))
		r.mu.Lock()
		r.answers = append(r.answers, rawAnswer{args: args, stdout: out})
		r.mu.Unlock()
		return out, err
	}}
}

type recorder struct {
	t       testing.TB
	hc      *realHC
	work    string
	samples map[string][]sample
}

func (rc *recorder) normalise(text string) string {
	text = strings.ReplaceAll(text, rc.work, "/work")
	text = strings.ReplaceAll(text, rc.hc.session, "sxfprobe")
	if strings.Contains(text, rc.hc.dir) {
		rc.t.Fatalf("answer holds the scratch directory: %s", text)
	}
	return text
}

func (rc *recorder) normalValue(v any, key string) any {
	switch v := v.(type) {
	case map[string]any:
		if key == "core" {
			v["id"], v["name"] = "8403300b26e5b49fd2cb19830d5f04b0", "probe-host"
		}
		for k, child := range v {
			v[k] = rc.normalValue(child, k)
		}
		return v
	case []any:
		for i, child := range v {
			v[i] = rc.normalValue(child, "")
		}
		return v
	case json.Number:
		if strings.HasSuffix(key, "_ms") {
			return json.Number("1000")
		}
		if key == "pid" {
			return json.Number("4242")
		}
	}
	return v
}

func (rc *recorder) document(text string) json.RawMessage {
	text = rc.normalise(text)
	if text == "" {
		return json.RawMessage(`""`)
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		v = text
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rc.normalValue(v, "")); err != nil {
		rc.t.Fatal(err)
	}
	return json.RawMessage(bytes.TrimSpace(buf.Bytes()))
}

func (rc *recorder) do(args ...string) string {
	rc.t.Helper()
	out, errs, code, err := rc.hc.call(rc.t.Context(), args...)
	if err != nil {
		rc.t.Fatalf("hc %v: %v", args, err)
	}
	file := args[0]
	if code != 0 {
		file = "errors"
	}
	normal := make([]string, len(args))
	for i, a := range args {
		normal[i] = rc.normalise(a)
	}
	rc.samples[file] = append(rc.samples[file], sample{Args: normal, Exit: code, Stdout: rc.document(out), Stderr: rc.document(errs)})
	return out
}

func (rc *recorder) spawn(args ...string) string {
	rc.t.Helper()
	out := rc.do(append([]string{"run", "--json", "--bg", "--outlive-parent"}, args...)...)
	var started struct{ Address string }
	if err := json.Unmarshal([]byte(out), &started); err != nil || started.Address == "" {
		rc.t.Fatalf("hc run: %s, %v", out, err)
	}
	return started.Address
}

func report(state string) string {
	return `printf '\033]7501;state=` + state + `\007'`
}

func program(steps ...string) []string {
	return []string{"--", "sh", "-c", strings.Join(append(steps, "sleep 120"), "; ")}
}

func (rc *recorder) write() {
	rc.t.Helper()
	for file, samples := range rc.samples {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(samples); err != nil {
			rc.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(recordingsDir, file+".json"), buf.Bytes(), 0o644); err != nil {
			rc.t.Fatal(err)
		}
	}
}

func TestRecordHC(t *testing.T) {
	if os.Getenv("SXF_RECORD_HC") != "1" {
		t.Skip("set SXF_RECORD_HC=1 to record answers of the real hc")
	}
	r := startRealHCWithEnv(t, []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()})
	rc := &recorder{t: t, hc: r, work: filepath.Join(r.dir, "work"), samples: map[string][]sample{}}
	rc.do("server", "start", "--json")
	rc.do("server", "status", "--json")
	rc.do("server", "restart", "--fresh", "--json")
	if err := os.MkdirAll(rc.work, 0o755); err != nil {
		t.Fatal(err)
	}
	version, _, _, err := r.call(t.Context(), "--version")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recordingsDir, "version.txt"), []byte(version+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lead := rc.spawn(append([]string{"--no-parent", "--name", "sxfprobe-lead", "--cwd", rc.work, "--label", "lead=true", "--label", "issue=42", "--label", "phase=implement"},
		program(report("working"), "sleep 1", report("done"))...)...)
	sub := rc.spawn(append([]string{"--parent", lead, "--name", "sxfprobe-sub", "--cwd", rc.work},
		program(report("working"))...)...)
	plain := rc.spawn(append([]string{"--name", "sxfprobe-plain", "--cwd", rc.work}, "--", "sleep", "120")...)
	blocked := rc.spawn(append([]string{"--no-parent", "--name", "sxfprobe-blocked", "--cwd", rc.work},
		program(report("blocked"))...)...)
	unnamed := rc.spawn("--no-parent", "--cwd", rc.work, "--", "sleep", "120")
	rc.do("wait", lead, "--timeout", "120", "--json")
	rc.do("wait", blocked, "--timeout", "20", "--json")
	time.Sleep(time.Second)

	rc.do("ls", "--json")
	rc.do("ls", "--json", "--label", "issue=42", "--label", "lead=true")
	rc.do("ls", "--all", "--json")
	for _, a := range []string{lead, sub, plain, blocked, unnamed} {
		rc.do("get", a, "--json")
	}
	rc.do("read", lead, "--lines", "200", "--json")
	rc.do("wait", plain, "--timeout", "1", "--json")
	rc.do("wait", sub, "--timeout", "1", "--json")

	brief := rc.spawn(append([]string{"--parent", lead, "--name", "sxfprobe-brief", "--cwd", rc.work},
		program(report("working"), "sleep 2", report("done"))...)...)
	rc.do("wait", lead, "--children", "any", "--timeout", "600", "--json")
	_ = brief

	rc.do("label", lead, "verdict=blocked: tests")
	rc.do("get", lead, "--json")
	rc.do("label", lead, "verdict=")
	rc.do("label", unnamed, "note=x")
	rc.do("label", sub, "interrupted=true")
	rc.do("label", sub, "interrupted=")
	rc.do("keep", plain, "--off")
	rc.do("keep", lead, "--off")
	rc.do("keep", sub, "--off")
	rc.do("send", lead, "Continue your interrupted task.")
	rc.do("send", plain, "Continue your interrupted task.")

	gone := rc.spawn("--parent", lead, "--rm", "--name", "sxfprobe-gone", "--cwd", rc.work, "--", "sh", "-c", "sleep 1")
	rc.do("wait", gone, "--timeout", "20", "--json")
	exiting := rc.spawn("--parent", lead, "--name", "sxfprobe-exit", "--cwd", rc.work, "--", "sh", "-c", "sleep 1; exit 7")
	rc.do("wait", exiting, "--timeout", "20", "--json")
	rc.do("get", gone, "--json")
	rc.do("get", exiting, "--json")
	rc.do("send", blocked, "hello")
	rc.do("interrupt", plain)
	time.Sleep(time.Second)
	rc.do("interrupt", plain)
	for _, behaviour := range []string{"stops-on-interrupt", "ignores-interrupt"} {
		target := rc.spawn(append([]string{"--parent", lead, "--cwd", rc.work}, programFor(behaviour)...)...)
		rc.do("wait", target, "--timeout", "1", "--json")
		rc.do("interrupt", "--timeout", "2", target)
	}
	rc.do("keep", plain, "--off")
	rc.do("ls", "--json")
	rc.do("ls", "--all", "--json")
	for _, c := range [][]string{{"get", "t99", "--json"}, {"label", "t99", "a=b"}, {"send", "t99", "hi"}, {"interrupt", "t99"}, {"keep", "t99", "--off"}, {"wait", "t99", "--timeout", "1", "--json"}} {
		rc.do(c...)
	}
	recordLostTerminals(rc, lead, sub)
	recordFailureEvidence(rc)
	rc.write()
}

func recordFailureEvidence(rc *recorder) {
	lead := rc.spawn(append([]string{"--no-parent", "--cwd", rc.work, "--name", "sxfprobe-notice-lead"}, program(report("idle"), "stty -echo", "cat")...)...)
	parent := rc.spawn(append([]string{"--parent", lead, "--cwd", rc.work, "--name", "sxfprobe-notice-parent"}, program(report("idle"), "stty -echo", "cat")...)...)
	reason := "Model example is not supported"
	status := report("error:msg=" + base64.StdEncoding.EncodeToString([]byte(reason)))
	errored := rc.spawn(append([]string{"--parent", parent, "--cwd", rc.work, "--name", "sxfprobe-error", "--label", "sxf-probe=removal"}, program(status)...)...)
	rc.do("wait", errored, "--timeout", "10", "--json")
	var term terminal
	if err := json.Unmarshal([]byte(rc.do("get", errored, "--json")), &term); err != nil || term.Status.Msg != reason {
		rc.t.Fatalf("harness rejection not reported: %+v, %v", term.Status, err)
	}
	child := rc.spawn("--parent", lead, "--cwd", rc.work, "--name", "sxfprobe-unreported", "--", "sh", "-c", "sleep 1; exit 0")
	rc.do("wait", child, "--timeout", "10", "--json")
	for _, recipient := range []struct{ address, want, other string }{
		{parent, "sxfprobe-error", "sxfprobe-unreported"},
		{lead, "sxfprobe-unreported", "sxfprobe-error"},
	} {
		rc.do("wait", recipient.address, "--output", "hc read", "--timeout", "3", "--json")
		got := rc.do("read", recipient.address, "--lines", "0", "--json")
		if !strings.Contains(got, recipient.want) || !strings.Contains(got, "hc read") || strings.Contains(got, recipient.other) {
			rc.t.Fatalf("native notice to %s: %s", recipient.address, got)
		}
	}
	rc.do("kill", errored, "--json")
	rc.do("get", errored, "--json")
	rc.do("ls", "--all", "--json", "--label", "sxf-probe=removal")
	unsettled := rc.spawn("--no-parent", "--cwd", rc.work, "--name", "sxfprobe-unsettled", "--", "sh", "-c", "while :; do printf .; sleep .03; done")
	rc.do("send", unsettled, "Check readiness.")
}

func recordLostTerminals(rc *recorder, lead, sub string) {
	rc.t.Helper()
	rc.hc.stopServer()
	rc.do("ls", "--all", "--json")
	rc.do("ls", "--all", "--json", "--label", "issue=42", "--label", "lead=true")
	rc.do("get", lead, "--json")
	rc.do("get", sub, "--json")
	rc.do("label", sub, "interrupted=ready")
	rc.do("label", sub, "interrupted=")

	parent := rc.spawn(append([]string{"--no-parent", "--name", "sxfprobe-lead", "--cwd", rc.work, "--label", "issue=42", "--label", "lead=true", "--label", "transcript=claude:11111111-1111-4111-8111-111111111111"},
		program(report("working"), report("done"))...)...)
	child := rc.spawn(append([]string{"--parent", parent, "--name", "sxfprobe-sub", "--cwd", rc.work, "--label", "interrupted=ready"},
		program(report("working"))...)...)
	rc.do("wait", parent, "--timeout", "20", "--json")
	rc.hc.killCore()
	rc.do("ls", "--all", "--json")
	rc.do("get", parent, "--json")
	rc.do("get", child, "--json")
}

const maxFakeCalls = 500

type recording struct {
	file    string
	samples []sample
	docs    []any
	types   map[string]map[string]bool
	objects map[string][][]string
	absent  map[string]bool
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case string:
		return "string"
	case json.Number, int, int64, float64:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

func (r *recording) collect(path string, v any) {
	if r.types[path] == nil {
		r.types[path] = map[string]bool{}
	}
	r.types[path][typeName(v)] = true
	switch v := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k, child := range v {
			keys = append(keys, k)
			r.collect(joinPath(path, k), child)
		}
		r.objects[path] = append(r.objects[path], keys)
	case []any:
		for _, child := range v {
			r.collect(path+".*", child)
		}
	}
}

func (r *recording) finish() {
	for path, instances := range r.objects {
		union := map[string]bool{}
		for _, keys := range instances {
			for _, k := range keys {
				union[k] = true
			}
		}
		for k := range union {
			for _, keys := range instances {
				if !slices.Contains(keys, k) {
					r.absent[joinPath(path, k)] = true
				}
			}
		}
	}
}

func (r *recording) misfits(path string, v any) []string {
	kinds, known := r.types[path]
	if !known {
		return []string{fmt.Sprintf("field %s is in no sample of %s", path, r.file)}
	}
	if !kinds[typeName(v)] {
		return []string{fmt.Sprintf("field %s is %s, which no sample of %s has", path, typeName(v), r.file)}
	}
	var problems []string
	switch v := v.(type) {
	case map[string]any:
		if path == "labels" {
			break
		}
		for k, child := range v {
			problems = append(problems, r.misfits(joinPath(path, k), child)...)
		}
	case []any:
		for _, child := range v {
			problems = append(problems, r.misfits(path+".*", child)...)
		}
	}
	return problems
}

func clone(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, child := range v {
			out[k] = clone(child)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, child := range v {
			out[i] = clone(child)
		}
		return out
	}
	return v
}

func loadRecordings(t testing.TB) map[string]*recording {
	t.Helper()
	all := map[string]*recording{}
	for _, name := range []string{"ls", "get", "run", "wait", "read", "label", "send", "interrupt", "keep", "kill", "server", "errors"} {
		path := recordingsDir + "/" + name + ".json"
		data, err := recordedFiles.ReadFile(path)
		if err != nil {
			t.Fatalf("%v. Record with SXF_RECORD_HC=1 go test ./cmd/sxf -run TestRecordHC", err)
		}
		r := &recording{file: path, types: map[string]map[string]bool{}, objects: map[string][][]string{}, absent: map[string]bool{}}
		if err := json.Unmarshal(data, &r.samples); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for _, s := range r.samples {
			body := s.Stdout
			if s.Exit != 0 {
				body = s.Stderr
			}
			dec := json.NewDecoder(bytes.NewReader(body))
			dec.UseNumber()
			var v any
			if err := dec.Decode(&v); err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			r.docs = append(r.docs, v)
			r.collect("", v)
		}
		r.finish()
		all[name] = r
	}
	return all
}

type builder struct {
	t   testing.TB
	r   *recording
	err error
}

func (b *builder) fail(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if b.err == nil {
		b.err = errors.New(msg)
		b.t.Error(msg)
	}
}

func (b *builder) set(obj map[string]any, objPath, key string, value any) {
	path := joinPath(objPath, key)
	kinds, known := b.r.types[path]
	if !known {
		b.fail("%s has no field %s; record it", b.r.file, path)
		return
	}
	if !kinds[typeName(value)] {
		b.fail("%s has no %s as field %s; record it", b.r.file, typeName(value), path)
		return
	}
	obj[key] = value
}

func (b *builder) unset(obj map[string]any, objPath, key string) {
	path := joinPath(objPath, key)
	if !b.r.absent[path] {
		b.fail("%s never lacks field %s; record it", b.r.file, path)
		return
	}
	delete(obj, key)
}

func (b *builder) pick(candidates []map[string]any, what string, preferences ...func(map[string]any) bool) map[string]any {
	for _, prefer := range preferences {
		for _, c := range candidates {
			if prefer(c) {
				return clone(c).(map[string]any)
			}
		}
	}
	b.fail("%s has no sample for %s; record it", b.r.file, what)
	return map[string]any{}
}

func (b *builder) documents() []map[string]any {
	var docs []map[string]any
	for i, d := range b.r.docs {
		if m, ok := d.(map[string]any); ok && b.r.samples[i].Exit == 0 {
			docs = append(docs, m)
		}
	}
	return docs
}

func (b *builder) elements(key string) []map[string]any {
	var found []map[string]any
	for _, doc := range b.documents() {
		list, _ := doc[key].([]any)
		for _, item := range list {
			if m, ok := item.(map[string]any); ok {
				found = append(found, m)
			}
		}
	}
	return found
}

type fakeTerm struct {
	address, name, parent, cwd, foregroundDir, state, status string
	interruptOutcome, reason                                 string
	argv                                                     []string
	labels                                                   map[string]string
	createdMS                                                int64
	keep                                                     bool
}

type fakeEntry struct {
	fakeTerm
	turn int
	rm   bool
	sent []string
}

type step struct {
	kind    string
	address string
	status  string
	labels  map[string]string
}

func startsIdle(address string) step { return step{kind: "startsIdle", address: address} }

func turnEnds(address, status string) step {
	return step{kind: "turnEnds", address: address, status: status}
}

func silent(address string) step { return step{kind: "silent", address: address} }

func exits(address string) step { return step{kind: "exits", address: address} }

func childStops(child, status string) step {
	return step{kind: "childStops", address: child, status: status}
}

func (s step) label(key, value string) step {
	labels := maps.Clone(s.labels)
	if labels == nil {
		labels = map[string]string{}
	}
	labels[key] = value
	s.labels = labels
	return s
}

func (s step) String() string {
	return s.kind + " " + s.address
}

type outcome struct {
	reason string
	child  *fakeEntry
}

type fakeHC struct {
	t          testing.TB
	recordings map[string]*recording
	exitErrors map[int]*exec.ExitError
	mu         sync.Mutex
	terms      map[string]*fakeEntry
	order      []string
	steps      []step
	log        []string
	commands   [][]string
	slept      []time.Duration
	afterPause func()
	hook       func(context.Context, string)
	broken     map[string]error
	answered   []rawAnswer
	clock      int64
	requests   []hcBridgeRequest
	otherCores map[string]*fakeHC
}

func newFakeHC(t testing.TB) *fakeHC {
	t.Helper()
	f := &fakeHC{t: t, recordings: loadRecordings(t), exitErrors: map[int]*exec.ExitError{}, terms: map[string]*fakeEntry{}, broken: map[string]error{}}
	for _, s := range f.recordings["errors"].samples {
		if _, done := f.exitErrors[s.Exit]; done {
			continue
		}
		exit, ok := errors.AsType[*exec.ExitError](exec.Command("sh", "-c", "exit "+strconv.Itoa(s.Exit)).Run())
		if !ok {
			t.Fatalf("exit %d did not give an exit error", s.Exit)
		}
		f.exitErrors[s.Exit] = exit
	}
	t.Cleanup(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.steps) > 0 {
			t.Errorf("%d expected steps were not used, the next is %s", len(f.steps), f.steps[0])
		}
	})
	return f
}

func (f *fakeHC) startSharedCore(stateHome string) {
	f.t.Helper()
	if _, err := f.executeCLI(hcBridgeRequest{Args: []string{"ls", "--json"}, StateHome: stateHome}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeHC) executeCLI(request hcBridgeRequest) (string, error) {
	f.mu.Lock()
	if other := f.otherCores[request.Socket]; other != nil {
		f.mu.Unlock()
		return other.executeCLI(request)
	}
	f.requests = append(f.requests, request)
	f.mu.Unlock()
	out, err := f.exec(context.Background(), "", nil, "hc", request.Args...)
	if err != nil || request.StateHome == "" {
		return out, err
	}
	session := request.Session
	if session == "" {
		session = "default"
	}
	dir := filepath.Join(request.StateHome, "herdr-core", session)
	socket := request.Socket
	if socket == "" {
		socket = filepath.Join(dir, session+".sock")
	}
	var startup string
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case slices.Equal(request.Args, []string{"server", "start", "--json"}):
		startup = out
	case request.Args[0] == "ls":
		if _, err := os.Stat(filepath.Join(dir, "core.json")); !errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		startup = string(f.recordings["server"].samples[0].Stdout)
	default:
		return out, nil
	}
	var result struct{ Core json.RawMessage }
	if err := json.Unmarshal([]byte(startup), &result); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "core.json"), result.Core, 0o600); err != nil {
		return "", err
	}
	return out, os.WriteFile(filepath.Join(dir, "core.lock"), []byte(socket), 0o600)
}

func (f *fakeHC) routeSocket(socket string, other *fakeHC) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.otherCores == nil {
		f.otherCores = make(map[string]*fakeHC)
	}
	f.otherCores[socket] = other
}

func (f *fakeHC) cliRequests() []hcBridgeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func useRealHC(t *testing.T, bin string) {
	t.Helper()
	if err := os.Remove(filepath.Join(bin, "hc")); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeHC) client() hcClient {
	return hcClient{exec: f.exec}
}

func (f *fakeHC) supervisor(out *terminalOutput) phaseSupervisor {
	return newPhaseSupervisor(f.client(), out, f.pause)
}

func (r *realHC) supervisor(out *terminalOutput) phaseSupervisor {
	return newPhaseSupervisor(r.client(), out, sleep)
}

func (f *fakeHC) pause(ctx context.Context, d time.Duration) error {
	f.mu.Lock()
	f.slept = append(f.slept, d)
	after := f.afterPause
	f.afterPause = nil
	f.mu.Unlock()
	if after != nil {
		after()
	}
	return ctx.Err()
}

func (f *fakeHC) add(term fakeTerm) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.terms[term.address]; exists {
		f.t.Fatalf("terminal %s is already added", term.address)
	}
	if term.state == "" {
		term.state = "live"
	}
	term.labels = maps.Clone(term.labels)
	if term.labels == nil {
		term.labels = map[string]string{}
	}
	f.terms[term.address] = &fakeEntry{fakeTerm: term}
	f.order = append(f.order, term.address)
}

func (f *fakeHC) remove(address string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.terms, address)
	f.order = slices.DeleteFunc(f.order, func(a string) bool { return a == address })
}

func (f *fakeHC) addReviewLead(run runInfo, address string, createdMS int64) {
	f.add(fakeTerm{
		address: address, cwd: run.Worktree, status: "done", createdMS: createdMS,
		labels: map[string]string{"issue": run.Issue, "lead": "true", "phase": "review"},
	})
}

func (f *fakeHC) stopHerdr(reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.terms {
		if e.state == "live" {
			e.state, e.status, e.reason = "finished", "", reason
		}
	}
}

func (f *fakeHC) finish(address string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.terms[address]
	if e == nil {
		f.t.Fatalf("terminal %s is not in the fake", address)
	}
	f.apply(exits(address), e)
}

func (f *fakeHC) adoptIntoSpace(address string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.terms[address]
	if e == nil {
		f.t.Fatalf("terminal %s is not in the fake", address)
	}
	e.keep = true
}

func (f *fakeHC) expect(steps ...step) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps = append(f.steps, steps...)
}

func (f *fakeHC) onCall(hook func(call string)) {
	if hook == nil {
		f.onContextCall(nil)
		return
	}
	f.onContextCall(func(_ context.Context, call string) { hook(call) })
}

func (f *fakeHC) onContextCall(hook func(context.Context, string)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hook = hook
}

func (f *fakeHC) breaks(call string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.broken[call] = err
}

func (f *fakeHC) cannotStartSend(call string, err error) {
	f.breaks(call, fmt.Errorf("hc send: %w", &os.PathError{Op: "fork/exec", Path: "/bin/hc", Err: err}))
}

func (f *fakeHC) exitErr(code int) *exec.ExitError {
	f.t.Helper()
	exit, ok := f.exitErrors[code]
	if !ok {
		f.t.Fatalf("testdata/hc/errors.json has no exit %d; record it", code)
	}
	return exit
}

func (f *fakeHC) pauses() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.slept)
}

func (f *fakeHC) rawAnswers() []rawAnswer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.answered)
}

func (f *fakeHC) behave(address, behaviour string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.terms[address]
	switch behaviour {
	case "reports":
		e.status, e.turn = "done", 1
	case "stops-on-interrupt":
		e.status, e.interruptOutcome = "working", "stopped"
	case "working", "brief", "cycles":
		e.status = "working"
	case "ignores-interrupt":
		e.status = "working"
		e.interruptOutcome = "still_working"
	case "blocked", "error":
		e.status = behaviour
	}
}

func (f *fakeHC) exec(ctx context.Context, _ string, _ []string, program string, args ...string) (string, error) {
	call := strings.Join(append([]string{program}, args...), " ")
	f.mu.Lock()
	f.log = append(f.log, call)
	count, hook, broken := len(f.log), f.hook, f.broken[call]
	if broken == nil && len(args) > 0 {
		broken = f.broken[program+" "+args[0]]
	}
	f.mu.Unlock()
	if hook != nil {
		hook(ctx, call)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if count > maxFakeCalls {
		return "", fmt.Errorf("fake hc: more than %d calls", maxFakeCalls)
	}
	if program != "hc" {
		return "", exec.ErrNotFound
	}
	if broken != nil {
		return "", broken
	}
	if len(args) == 0 {
		return "", errors.New("fake hc: no command")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out, err := f.answer(args)
	if err == nil {
		f.answered = append(f.answered, rawAnswer{args: slices.Clone(args), stdout: out})
	}
	return out, err
}

func (f *fakeHC) lookup(ref string) *fakeEntry {
	if e, ok := f.terms[ref]; ok {
		return e
	}
	for _, a := range f.order {
		if f.terms[a].name == ref {
			return f.terms[a]
		}
	}
	return nil
}

func (f *fakeHC) answer(args []string) (string, error) {
	command := args[0]
	if command == "server" {
		for _, sample := range f.recordings["server"].samples {
			if slices.Equal(args, sample.Args) {
				return string(sample.Stdout), nil
			}
		}
	}
	if command == "run" {
		return f.runTerminal(args)
	}
	if command == "ls" {
		return f.list(args)
	}
	if len(args) < 2 {
		return "", fmt.Errorf("fake hc: %s needs a terminal", command)
	}
	e := f.lookup(args[1])
	if e == nil {
		return "", f.notFound(args)
	}
	switch command {
	case "get":
		return f.render(f.terminalDocument(command, e))
	case "read":
		b := &builder{t: f.t, r: f.recordings["read"]}
		return f.render(b.pick(b.documents(), "screen history", func(map[string]any) bool { return true }), b.err)
	case "keep":
		e.keep = !slices.Contains(args[2:], "--off")
		return f.render(f.terminalDocument(command, e))
	case "label":
		for _, kv := range args[2:] {
			key, value, found := strings.Cut(kv, "=")
			switch {
			case !found:
			case value == "":
				delete(e.labels, key)
			default:
				e.labels[key] = value
			}
		}
		return f.render(f.terminalDocument(command, e))
	case "send":
		e.sent = append(e.sent, args[len(args)-1])
		return f.render(f.sendDocument(e))
	case "interrupt":
		return f.interrupt(e)
	case "kill":
		e.state, e.status, e.reason = "finished", "", "killed"
		return f.render(f.terminalDocument(command, e))
	case "wait":
		return f.wait(args, e)
	}
	return "", fmt.Errorf("fake hc: unexpected command %s", command)
}

func (f *fakeHC) render(doc map[string]any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(doc)
	return string(out), err
}

func (f *fakeHC) interrupt(e *fakeEntry) (string, error) {
	outcome := e.interruptOutcome
	if outcome == "" {
		outcome = "stopped"
	}
	b := &builder{t: f.t, r: f.recordings["interrupt"]}
	doc := b.pick(b.documents(), outcome+" interrupt", func(c map[string]any) bool { return c["outcome"] == outcome })
	if outcome == "stopped" && e.status == "working" {
		e.status = "done"
	}
	return f.render(doc, b.err)
}

func (f *fakeHC) sendDocument(e *fakeEntry) (map[string]any, error) {
	b := &builder{t: f.t, r: f.recordings["send"]}
	reported := e.status != ""
	m := b.pick(b.documents(), "a terminal that reported "+strconv.FormatBool(reported), func(c map[string]any) bool { return (c["status"] != nil) == reported })
	if reported {
		b.set(m, "", "status", e.status)
	}
	b.set(m, "", "turn", e.turn)
	return m, b.err
}

func (f *fakeHC) notFound(args []string) error {
	return f.recordedError(args[0], args[1], "not_found")
}

func (f *fakeHC) recordedError(command, address, kind string) error {
	b := &builder{t: f.t, r: f.recordings["errors"]}
	var found *sample
	for i, s := range b.r.samples {
		doc, _ := b.r.docs[i].(map[string]any)
		inner, _ := doc["error"].(map[string]any)
		if inner["kind"] != kind {
			continue
		}
		if found == nil || s.Args[0] == command {
			found = &b.r.samples[i]
		}
	}
	if found == nil {
		b.fail("%s has no %s answer; record it", b.r.file, kind)
		return b.err
	}
	var text bytes.Buffer
	if err := json.Compact(&text, found.Stderr); err != nil {
		return err
	}
	exit := *f.exitErr(found.Exit)
	exit.Stderr = []byte(strings.ReplaceAll(text.String(), found.Args[1], address))
	return fmt.Errorf("hc %s: %w: %s", command, &exit, exit.Stderr)
}

func (e *fakeEntry) endReason() string {
	if e.state == "finished" && e.reason == "" {
		return "exited"
	}
	return e.reason
}

func (e *fakeEntry) matchesEnd(c map[string]any) bool {
	recorded, _ := c["reason"].(string)
	return c["state"] == e.state && recorded == e.endReason()
}

func (f *fakeHC) listEntry(b *builder, e *fakeEntry) map[string]any {
	reason := e.endReason()
	m := b.pick(b.elements("terminals"), "a "+e.state+" terminal "+reason,
		e.matchesEnd)
	const path = "terminals.*"
	if reason != "" {
		b.set(m, path, "reason", reason)
	}
	b.set(m, path, "address", e.address)
	if e.name == "" {
		b.unset(m, path, "name")
	} else {
		b.set(m, path, "name", e.name)
	}
	if e.cwd != "" {
		b.set(m, path, "cwd", e.cwd)
	}
	if e.parent == "" {
		b.unset(m, path, "parent")
	} else {
		b.set(m, path, "parent", e.parent)
	}
	if e.status == "" {
		b.unset(m, path, "status")
	} else {
		b.set(m, path, "status", e.status)
	}
	b.set(m, path, "state", e.state)
	b.set(m, path, "turn", e.turn)
	return m
}

func (f *fakeHC) list(args []string) (string, error) {
	b := &builder{t: f.t, r: f.recordings["ls"]}
	filters := map[string]string{}
	for i, a := range args {
		if a == "--label" && i+1 < len(args) {
			key, value, _ := strings.Cut(args[i+1], "=")
			filters[key] = value
		}
	}
	all := slices.Contains(args, "--all")
	doc := b.pick(b.documents(), "a listing", func(map[string]any) bool { return true })
	entries := []any{}
	hidden := 0
	for _, a := range f.order {
		e := f.terms[a]
		if !labelsInclude(e.labels, filters) {
			continue
		}
		if e.state == "finished" && !all {
			hidden++
			continue
		}
		entries = append(entries, f.listEntry(b, e))
	}
	b.set(doc, "", "hidden_finished", hidden)
	b.set(doc, "", "terminals", entries)
	return f.render(doc, b.err)
}

func labelsInclude(labels, filters map[string]string) bool {
	for k, v := range filters {
		if labels[k] != v {
			return false
		}
	}
	return true
}

func (f *fakeHC) terminalDocument(command string, e *fakeEntry) (map[string]any, error) {
	b := &builder{t: f.t, r: f.recordings[command]}
	reported := e.status != ""
	reason := e.endReason()
	m := b.pick(b.documents(), "a "+e.state+" terminal",
		func(c map[string]any) bool {
			status, _ := c["status"].(map[string]any)
			return e.matchesEnd(c) && status["state"] == e.status
		},
		func(c map[string]any) bool { return e.matchesEnd(c) && c["reported"] == reported },
		e.matchesEnd,
		func(c map[string]any) bool { return c["state"] == e.state && c["reported"] == reported },
		func(c map[string]any) bool { return c["state"] == e.state })
	b.set(m, "", "address", e.address)
	if e.name == "" {
		b.set(m, "", "name", nil)
	} else {
		b.set(m, "", "name", e.name)
	}
	if e.cwd != "" {
		b.set(m, "", "cwd", e.cwd)
	}
	foregroundDir := e.foregroundDir
	if foregroundDir == "" {
		foregroundDir = e.cwd
	}
	if foregroundDir != "" {
		foreground, ok := m["foreground"].(map[string]any)
		if ok {
			b.set(foreground, "foreground", "cwd", foregroundDir)
		}
	}
	if e.parent == "" {
		b.set(m, "", "parent", nil)
	} else {
		b.set(m, "", "parent", e.parent)
	}
	labels := map[string]any{}
	for k, v := range e.labels {
		labels[k] = v
	}
	b.set(m, "", "labels", labels)
	if e.argv != nil {
		argv := []any{}
		for _, arg := range e.argv {
			argv = append(argv, arg)
		}
		b.set(m, "", "argv", argv)
	}
	if reason != "" {
		b.set(m, "", "reason", reason)
	}
	if e.createdMS != 0 {
		b.set(m, "", "created_ms", e.createdMS)
	}
	b.set(m, "", "state", e.state)
	b.set(m, "", "turn", e.turn)
	b.set(m, "", "keep", e.keep)
	b.set(m, "", "reported", reported)
	if reported {
		status, _ := m["status"].(map[string]any)
		if status["state"] != e.status {
			status = map[string]any{}
		}
		b.set(status, "status", "state", e.status)
		b.set(m, "", "status", status)
	} else {
		b.set(m, "", "status", nil)
	}
	return m, b.err
}

func (f *fakeHC) runTerminal(args []string) (string, error) {
	term := fakeTerm{state: "live", labels: map[string]string{}}
	if i := slices.Index(args, "--"); i >= 0 {
		term.argv = slices.Clone(args[i+1:])
		f.commands = append(f.commands, term.argv)
	}
	rm := false
	for i := 1; i < len(args) && args[i] != "--"; i++ {
		value := ""
		if i+1 < len(args) {
			value = args[i+1]
		}
		switch args[i] {
		case "--name":
			term.name = value
		case "--cwd":
			term.cwd = value
		case "--parent":
			term.parent = value
		case "--label":
			key, label, _ := strings.Cut(value, "=")
			term.labels[key] = label
		case "--rm":
			rm = true
		}
	}
	n := 1
	for f.terms["t"+strconv.Itoa(n)] != nil {
		n++
	}
	term.address = "t" + strconv.Itoa(n)
	f.clock++
	term.createdMS = 1000 + f.clock
	f.terms[term.address] = &fakeEntry{fakeTerm: term, rm: rm}
	f.order = append(f.order, term.address)
	b := &builder{t: f.t, r: f.recordings["run"]}
	hasParent := func(c map[string]any) bool { _, ok := c["parent"]; return ok == (term.parent != "") }
	hasName := func(c map[string]any) bool { _, ok := c["name"]; return ok == (term.name != "") }
	m := b.pick(b.documents(), "a started terminal", func(c map[string]any) bool { return hasParent(c) && hasName(c) }, hasParent)
	b.set(m, "", "address", term.address)
	if term.name == "" {
		b.unset(m, "", "name")
	} else {
		b.set(m, "", "name", term.name)
	}
	if term.cwd != "" {
		b.set(m, "", "cwd", term.cwd)
	}
	if term.parent == "" {
		b.unset(m, "", "parent")
	} else {
		b.set(m, "", "parent", term.parent)
	}
	b.set(m, "", "state", "live")
	b.set(m, "", "turn", 0)
	return f.render(m, b.err)
}

func (f *fakeHC) wait(args []string, e *fakeEntry) (string, error) {
	children := slices.Contains(args, "--children")
	var o outcome
	if len(f.steps) == 0 {
		o = f.quietOutcome(e, children)
	} else {
		next := f.steps[0]
		if !f.matches(next, e, children) {
			err := fmt.Errorf("fake hc: %s while the next step is %s", strings.Join(args, " "), next)
			f.t.Error(err)
			return "", err
		}
		f.steps = f.steps[1:]
		o = f.apply(next, e)
	}
	return f.render(f.waitDocument(e, o))
}

func (f *fakeHC) matches(s step, e *fakeEntry, children bool) bool {
	if s.kind == "childStops" {
		child := f.terms[s.address]
		return children && child != nil && child.parent == e.address
	}
	return !children && s.address == e.address
}

func (f *fakeHC) apply(s step, e *fakeEntry) outcome {
	switch s.kind {
	case "startsIdle":
		e.status = "idle"
		return outcome{reason: "status"}
	case "turnEnds":
		e.turn++
		e.status = s.status
		maps.Copy(e.labels, s.labels)
		return outcome{reason: "status"}
	case "exits":
		e.state, e.status, e.reason = "finished", "", "exited"
		if e.rm {
			delete(f.terms, e.address)
			f.order = slices.DeleteFunc(f.order, func(a string) bool { return a == e.address })
		}
		return outcome{reason: "exit"}
	case "childStops":
		child := f.terms[s.address]
		child.turn++
		child.status = s.status
		return outcome{reason: "children", child: child}
	}
	return outcome{reason: "timeout"}
}

func (f *fakeHC) quietOutcome(e *fakeEntry, children bool) outcome {
	if children {
		for _, a := range f.order {
			if c := f.terms[a]; c.parent == e.address && c.state == "live" && c.status != "working" {
				return outcome{reason: "children", child: c}
			}
		}
		return outcome{reason: "timeout"}
	}
	switch {
	case e.state == "finished":
		return outcome{reason: "exit"}
	case e.status == "done" || e.status == "idle":
		return outcome{reason: "status"}
	}
	return outcome{reason: "timeout"}
}

func (f *fakeHC) waitDocument(e *fakeEntry, o outcome) (map[string]any, error) {
	b := &builder{t: f.t, r: f.recordings["wait"]}
	m := b.pick(b.documents(), "reason "+o.reason, func(c map[string]any) bool { return c["reason"] == o.reason })
	b.set(m, "", "terminal", e.address)
	switch o.reason {
	case "status", "timeout":
		if e.status == "" {
			b.set(m, "", "status", nil)
		} else {
			b.set(m, "", "status", e.status)
		}
		b.set(m, "", "turn", e.turn)
	case "children":
		var elements []map[string]any
		for _, c := range b.elements("children") {
			if c["reason"] == "status" {
				elements = append(elements, c)
			}
		}
		item := b.pick(elements, "a child that stopped", func(map[string]any) bool { return true })
		b.set(item, "children.*", "terminal", o.child.address)
		if o.child.status == "" {
			b.set(item, "children.*", "status", nil)
		} else {
			b.set(item, "children.*", "status", o.child.status)
		}
		b.set(item, "children.*", "turn", o.child.turn)
		b.set(m, "", "children", []any{item})
	}
	return m, b.err
}

func (f *fakeHC) runCommands() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.commands)
}

func (f *fakeHC) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.log)
}

func (f *fakeHC) term(address string) fakeTerm {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.terms[address]
	if e == nil {
		f.t.Fatalf("terminal %s is not in the fake", address)
	}
	term := e.fakeTerm
	term.labels = maps.Clone(e.labels)
	return term
}

func (f *fakeHC) sent(address string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.terms[address]; e != nil {
		return slices.Clone(e.sent)
	}
	return nil
}

const fakeFile = "fakehc_test.go"

func programName(text string) bool {
	for _, name := range []string{"hc", "herdr-app"} {
		if text == name || strings.HasSuffix(text, "/"+name) {
			return true
		}
	}
	return false
}

func standInType(name string) bool {
	return name == "hcClient" || name == "phaseSupervisor"
}

func standInField(name string) bool {
	return slices.Contains([]string{"exec", "hc", "output", "pause", "parentTerminal"}, name)
}

func standInProblems(name string, source any) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, source, 0)
	if err != nil {
		return nil, err
	}
	isFake := name == fakeFile
	var problems []string
	report := func(pos token.Pos, format string, args ...any) {
		problem := fset.Position(pos).String() + ": " + fmt.Sprintf(format, args...)
		if !slices.Contains(problems, problem) {
			problems = append(problems, problem)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CompositeLit:
			if id, ok := n.Type.(*ast.Ident); ok && standInType(id.Name) && !isFake {
				report(n.Pos(), "builds a %s value; use newFakeHC", id.Name)
			}
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				if sel, ok := lhs.(*ast.SelectorExpr); ok && standInField(sel.Sel.Name) && !isFake {
					report(n.Pos(), "assigns the hc client or phase supervisor field %s", sel.Sel.Name)
				}
			}
		case *ast.ValueSpec:
			if id, ok := n.Type.(*ast.Ident); ok && standInType(id.Name) && len(n.Values) == 0 && !isFake {
				report(n.Pos(), "builds a %s value; use newFakeHC", id.Name)
			}
		case *ast.CallExpr:
			if isFake {
				break
			}
			if id, ok := n.Fun.(*ast.Ident); ok {
				switch id.Name {
				case "newHCClient", "newPhaseSupervisor":
					report(n.Pos(), "calls %s; use newFakeHC", id.Name)
				case "new":
					if len(n.Args) == 1 {
						if typ, ok := n.Args[0].(*ast.Ident); ok && standInType(typ.Name) {
							report(n.Pos(), "builds a %s value; use newFakeHC", typ.Name)
						}
					}
				}
			}
			for _, arg := range n.Args {
				ast.Inspect(arg, func(inner ast.Node) bool {
					if lit, ok := inner.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if text, err := strconv.Unquote(lit.Value); err == nil && programName(text) {
							report(lit.Pos(), "names the program %s in a call", text)
						}
					}
					return true
				})
			}
		case *ast.BasicLit:
			if n.Kind != token.STRING {
				break
			}
			text, err := strconv.Unquote(n.Value)
			if err != nil {
				break
			}
			if isFake && text != "" && slices.Contains([]byte{'{', '['}, text[0]) {
				report(n.Pos(), "holds a JSON document; copy a recorded answer")
			}
			for _, word := range []string{"terminals", "reason", "reported", "created_ms"} {
				if !isFake && (text == word || strings.Contains(text, `"`+word+`"`)) {
					report(n.Pos(), "types an answer of hc (%s); record it instead", word)
				}
			}
		}
		return true
	})
	return problems, nil
}

func TestNoHCStandIns(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no test files scanned: %v", err)
	}
	for _, name := range files {
		problems, err := standInProblems(name, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, problem := range problems {
			t.Error(problem)
		}
	}
}

func TestStandInGuardCatchesStandIns(t *testing.T) {
	for _, tc := range []struct {
		name, file, source string
		want               int
	}{
		{"client literal", "x_test.go", "package p\nvar _ = hcClient{}", 1},
		{"supervisor literal", "x_test.go", "package p\nvar _ = phaseSupervisor{}", 1},
		{"production client", "x_test.go", "package p\nvar _ = newHCClient()", 1},
		{"supervisor constructor", "x_test.go", "package p\nvar _ = newPhaseSupervisor(client, out, pause)", 1},
		{"zero client", "x_test.go", "package p\nvar _ hcClient", 1},
		{"new supervisor", "x_test.go", "package p\nvar _ = new(phaseSupervisor)", 1},
		{"exec field", "x_test.go", "package p\nfunc f(h *hcClient) { h.exec = nil }", 1},
		{"pause field", "x_test.go", "package p\nfunc f(s *phaseSupervisor) { s.pause = nil }", 1},
		{"client field", "x_test.go", "package p\nfunc f(s *phaseSupervisor) { s.hc = client }", 1},
		{"output field", "x_test.go", "package p\nfunc f(s *phaseSupervisor) { s.output = nil }", 1},
		{"terminal field", "x_test.go", "package p\nfunc f(s *phaseSupervisor) { s.parentTerminal = tab }", 1},
		{"program", "x_test.go", "package p\nfunc f() { exec.Command(\"hc\", \"ls\") }", 1},
		{"script", "x_test.go", "package p\nfunc f() { put(t, filepath.Join(dir, \"hc\"), \"\") }", 1},
		{"script path", "x_test.go", "package p\nfunc f() { put(t, dir+\"/herdr-app\", \"\") }", 1},
		{"command", "x_test.go", "package p\nfunc f() { command(ctx, \"\", \"hc\", \"ls\") }", 1},
		{"answer", "x_test.go", "package p\nvar _ = `{\"reason\":1}`", 1},
		{"key", "x_test.go", "package p\nvar _ = m[\"reason\"]", 1},
		{"prose", "x_test.go", "package p\nvar _ = \"a <reason> why\"", 0},
		{"fields", "x_test.go", "package p\nvar _, _, _ = \"terminals\", \"reported\", \"created_ms\"", 3},
		{"fake document", fakeFile, "package p\nvar _, _ = \"{}\", \"[]\"", 2},
		{"fake program", fakeFile, "package p\nfunc f() { exec.Command(\"hc\") }\nvar _ = hcClient{}\nvar _ = phaseSupervisor{}\nvar _ = \"terminals\"", 0},
		{"names", "x_test.go", "package p\nvar _ = []string{\"hc\", \"claude\"}\nfunc f() { git(\"init\") }", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems, err := standInProblems(tc.file, tc.source)
			if err != nil || len(problems) != tc.want {
				t.Fatalf("%d problems, want %d: %q, %v", len(problems), tc.want, problems, err)
			}
		})
	}
}

func serveAgentCLI(t *testing.T, dir string, record *runRecord, cwd string) (*fakeHC, string) {
	t.Helper()
	hc := newFakeHC(t)
	hc.add(fakeTerm{address: "lead", cwd: cwd, labels: map[string]string{labelLead: "true", labelIssue: record.Issue, labelPhase: record.Phase.Name, labelRunID: record.RunID, labelAttempt: record.Attempt, "sxf-checkout": record.Checkout, "sxf-kind": record.Kind}})
	return hc, hc.serveCLI(t, dir)
}

func (f *fakeHC) setForegroundDir(address, dir string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.terms[address].foregroundDir = dir
}
