package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/trace"
)

// rawClient keeps every response line byte for byte (0.3.8 token promise).
type rawClient struct {
	t    *testing.T
	w    io.WriteCloser
	r    *bufio.Scanner
	id   int
	done chan error
	stop context.CancelCauseFunc
}

func startRaw(t *testing.T, home, actor string) *rawClient {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, stop := context.WithCancelCause(context.Background())
	s := New(engine.New(home, actor))
	c := &rawClient{t: t, w: inW, r: bufio.NewScanner(outR), done: make(chan error, 1), stop: stop}
	c.r.Buffer(make([]byte, 1<<20), 16<<20)
	go func() { c.done <- s.ServeContext(ctx, inR, outW); outW.Close() }()
	return c
}

func (c *rawClient) raw(method string, params any) string {
	c.t.Helper()
	c.id++
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	c.w.Write(append(b, '\n'))
	for c.r.Scan() {
		var m struct {
			ID *int `json:"id"`
		}
		json.Unmarshal(c.r.Bytes(), &m)
		if m.ID != nil && *m.ID == c.id {
			return c.r.Text()
		}
	}
	c.t.Fatal("no response")
	return ""
}

func (c *rawClient) tool(name string, args map[string]any) string {
	return c.raw("tools/call", map[string]any{"name": name, "arguments": args})
}

func (c *rawClient) close() {
	c.w.Close()
	go func() {
		for c.r.Scan() {
		}
	}()
	select {
	case <-c.done:
	case <-time.After(12 * time.Second):
		c.t.Fatal("server did not stop")
	}
}

var (
	reVolatile = regexp.MustCompile(`\b(it|run|ses|sn|ev|tk|pk|en|ef|tr|rv|ws)_[0-9A-Za-z]{6,}|\b[0-9a-f]{7,64}\b|\d+(\.\d+)?\s?(ms|s|min|m|KB|B)\b|\d{4}-\d\d-\d\dT[0-9:.]+Z?|\d\d:\d\d(:\d\d)?`)
)

// normalise blanks what differs between two otherwise identical sessions: ids, hashes,
// durations, times and the temporary paths.
func normalise(s string, paths ...string) string {
	for _, p := range paths {
		s = strings.ReplaceAll(s, p, "PATH")
	}
	return reVolatile.ReplaceAllString(s, "X")
}

// session runs one scripted MCP session per role and returns every response line.
func session(t *testing.T, home, repoDir string) []string {
	var out []string
	lead := startRaw(t, home, "lead")
	out = append(out, lead.raw("initialize", map[string]any{"protocolVersion": "2025-06-18"}), lead.raw("tools/list", map[string]any{}))
	start := lead.tool("ship_start", map[string]any{"project": repoDir, "request": "add a greeting", "mode": "build", "risk": "routine", "reason": "test"})
	item := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(start)
	if item == "" {
		t.Fatalf("no item: %s", start)
	}
	out = append(out, start,
		lead.tool("ship_record", map[string]any{"item": item, "kind": "criteria", "criteria": []map[string]any{{"id": "AC1", "expect": "a passes", "check": "test -f a", "expect_red": false}}}),
		lead.tool("ship_status", map[string]any{"item": item}),
		lead.tool("ship_run", map[string]any{"item": item, "command": "echo hi", "purpose": "explore"}),
		lead.tool("ship_run", map[string]any{"item": item, "criterion": "AC1", "purpose": "green"}),
		lead.tool("ship_finish", map[string]any{"item": item, "summary": "done"}),
		lead.tool("ship_status", map[string]any{"item": item, "full": true}),
		lead.tool("ship_next", map[string]any{"project": repoDir}),
		lead.tool("ship_nope", map[string]any{}))
	lead.close()
	c := startRaw(t, home, engine.ActorReviewer)
	out = append(out, c.raw("initialize", map[string]any{}), c.raw("tools/list", map[string]any{}),
		c.tool("ship_packet", map[string]any{"packet": "pk_01MA7C48NHHPN38KEQEX"}),
		c.tool("ship_report", map[string]any{"packet": "pk_01MA52J0Y3S0F74B6G68", "verdict": "pass"}))
	c.close()
	return out
}

// 0.3.8 L5: the trace never reaches an agent. With SHIP_TRACE on and off, the server's
// instructions, its tool lists and every answer are byte-identical (after blanking ids and
// times, which differ between any two sessions).
func TestTraceTokenPromise(t *testing.T) {
	homeOn, repoOn := t.TempDir(), repo(t)
	on := session(t, homeOn, repoOn)
	if len(trace.Read(homeOn)) == 0 {
		t.Fatal("tracing on wrote no server lines")
	}
	pdirs, _ := filepath.Glob(filepath.Join(homeOn, "projects", "*"))
	calls := 0
	for _, d := range pdirs {
		for _, l := range trace.Read(d) {
			if l.Kind == trace.KindCall {
				calls++
			}
		}
	}
	if calls < 5 {
		t.Fatalf("tracing on wrote %d call lines", calls)
	}

	t.Setenv("SHIP_TRACE", "off")
	homeOff, repoOff := t.TempDir(), repo(t)
	off := session(t, homeOff, repoOff)
	if fs, _ := filepath.Glob(filepath.Join(homeOff, "**", trace.File)); len(fs) > 0 || len(trace.Files(homeOff)) > 0 {
		t.Fatal("SHIP_TRACE=off still wrote a trace")
	}
	if len(on) != len(off) {
		t.Fatalf("%d answers with tracing on, %d off", len(on), len(off))
	}
	for i := range on {
		if i < 2 || on[i] == off[i] { // initialize and tools/list must match exactly
			if on[i] != off[i] {
				t.Fatalf("answer %d differs exactly:\non:  %s\noff: %s", i, on[i], off[i])
			}
			continue
		}
		a, b := normalise(on[i], homeOn, repoOn), normalise(off[i], homeOff, repoOff)
		if os.Getenv("M38_DUMP") != "" {
			t.Logf("%d: %.300s", i, a)
		}
		if a != b {
			t.Fatalf("answer %d differs with tracing on:\non:  %s\noff: %s", i, a, b)
		}
	}
}

// 0.3.8 L2: a handler panic gives the agent the same short error as before, and leaves a
// crash report and a panic line for the owner.
func TestPanicWritesCrashFile(t *testing.T) {
	home := t.TempDir()
	callHook = func(tool string) {
		if tool == "ship_status" {
			panic("boom in a handler")
		}
	}
	defer func() { callHook = nil }()
	c := startRaw(t, home, "lead")
	c.raw("initialize", map[string]any{})
	out := c.tool("ship_status", map[string]any{})
	c.close()
	if !strings.Contains(out, `internal error: boom in a handler`) || !strings.Contains(out, `"isError":true`) {
		t.Fatalf("agent answer changed: %s", out)
	}
	files, _ := filepath.Glob(filepath.Join(home, trace.CrashDir, "*-lead.txt"))
	if len(files) != 1 {
		t.Fatalf("want one crash file, got %v", files)
	}
	b, _ := os.ReadFile(files[0])
	for _, want := range []string{"panic: boom in a handler", "call: ship_status", "--- stack ---", "last 50 trace lines", engine.Version} {
		if !strings.Contains(string(b), want) {
			t.Errorf("crash file lacks %q", want)
		}
	}
	found := false
	for _, l := range trace.Read(home) {
		found = found || l.Kind == trace.KindServer && l.Event == "panic" && l.File == files[0]
	}
	if !found {
		t.Fatal("no panic line pointing at the crash file")
	}
}

// 0.3.8 L2: a call still running after SlowAfter gets a slow line and a goroutine dump.
func TestSlowCallLine(t *testing.T) {
	old := trace.SlowAfter
	trace.SlowAfter = 300 * time.Millisecond
	defer func() { trace.SlowAfter = old }()
	home, r := t.TempDir(), repo(t)
	c := startRaw(t, home, "lead")
	start := c.tool("ship_start", map[string]any{"project": r, "request": "x", "mode": "build", "risk": "routine", "reason": "t"})
	item := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(start)
	c.tool("ship_run", map[string]any{"item": item, "command": "sleep 1", "purpose": "explore", "wait_s": 5})
	c.close()
	pdirs, _ := filepath.Glob(filepath.Join(home, "projects", "*"))
	var slow *trace.Line
	for _, d := range pdirs {
		for _, l := range trace.Read(d) {
			if l.Kind == trace.KindSlow {
				slow = &l
			}
		}
	}
	if slow == nil || slow.Tool != "ship_run" || slow.File == "" {
		t.Fatalf("want a slow ship_run line with a dump, got %+v", slow)
	}
	b, _ := os.ReadFile(slow.File)
	if !strings.Contains(string(b), "goroutine") {
		t.Fatalf("dump %s has no goroutines", slow.File)
	}
}

// 0.3.8 L2: the server writes start, stdin_closed and exit lines, a signal line when its
// context ends, and a goroutine dump on SIGUSR1 (`ship debug dump`).
func TestServerLifecycleLines(t *testing.T) {
	home := t.TempDir()
	c := startRaw(t, home, "builder")
	c.raw("initialize", map[string]any{})
	syscall.Kill(os.Getpid(), syscall.SIGUSR1)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if m, _ := filepath.Glob(filepath.Join(home, trace.CrashDir, "*dump-builder.txt")); len(m) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	c.close()
	events := map[string]bool{}
	for _, l := range trace.Read(home) {
		if l.Kind == trace.KindServer {
			events[l.Event] = true
			if l.Role != "builder" || l.PID != os.Getpid() || l.Version != engine.Version {
				t.Fatalf("server line lacks identity: %+v", l)
			}
		}
	}
	for _, e := range []string{"start", "stdin_closed", "exit", "dump"} {
		if !events[e] {
			t.Errorf("no %s line: %v", e, events)
		}
	}

	home2 := t.TempDir()
	c2 := startRaw(t, home2, "lead")
	c2.raw("initialize", map[string]any{})
	c2.stop(errors.New("terminated signal received"))
	select {
	case <-c2.done:
	case <-time.After(12 * time.Second):
		t.Fatal("server did not stop")
	}
	var sig string
	for _, l := range trace.Read(home2) {
		if l.Event == "signal" {
			sig = l.Text
		}
	}
	if !strings.Contains(sig, "terminated") {
		t.Fatalf("signal line should name the signal, got %q", sig)
	}
}

// 0.3.8 L5: tracing costs well under 1 ms per call. The fastest of many short batches says
// what it costs: an average also counts the time other packages' tests take the CPU, which on
// a busy machine and under the race detector came to more than 1 ms.
func TestTraceOverhead(t *testing.T) {
	home, r := t.TempDir(), repo(t)
	e := engine.New(home, "lead")
	s := New(e)
	out, _ := e.Start(context.Background(), engine.StartInput{Project: r, Request: "x", Mode: "build", Risk: "routine", Reason: "t"})
	item := engine.ItemIn(out)
	args := json.RawMessage(`{"item":"` + item + `","full":true}`)
	const batches, n = 30, 10
	best := time.Hour
	for range batches {
		t0 := time.Now()
		for i := range n {
			s.traceCall(json.RawMessage(`7`), "ship_status", args, item, strings.Repeat("status line\n", 50+i%5), false, time.Millisecond)
		}
		best = min(best, time.Since(t0)/n)
	}
	if best > time.Millisecond {
		t.Fatalf("tracing took %s per call", best)
	}
	t.Logf("tracing: %s per call", best)
}

func BenchmarkTraceCall(b *testing.B) {
	home := b.TempDir()
	s := New(engine.New(home, "lead"))
	args := json.RawMessage(`{"project":"/nowhere","wait_s":30}`)
	for b.Loop() {
		s.traceCall(json.RawMessage(`7`), "ship_next", args, "", `{"run":"it_X","step":"P1","action":"wait"}`, false, time.Millisecond)
	}
}
