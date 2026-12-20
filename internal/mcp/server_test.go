package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/fsx"
)

type client struct {
	t   *testing.T
	w   io.WriteCloser
	r   *bufio.Scanner
	id  int
	srv chan error
}

func newClient(t *testing.T) *client { return newClientAs(t, "lead") }

func newClientAs(t *testing.T, actor string) *client {
	return serveClient(t, New(engine.New(t.TempDir(), actor)))
}

// serveClient runs s over pipes. At the end of the test it closes the client's side and
// waits for Serve to return, so work the server does after a reply (the per-item call
// counter) is finished before t.TempDir removes the data directory.
func serveClient(t *testing.T, s *Server) *client {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &client{t: t, w: inW, r: bufio.NewScanner(outR), srv: make(chan error, 1)}
	c.r.Buffer(make([]byte, 1<<20), 16<<20)
	done := make(chan struct{})
	go func() { c.srv <- s.Serve(inR, outW); outW.Close(); close(done) }()
	t.Cleanup(func() {
		inW.Close()
		outR.Close()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("server did not stop after the test")
		}
	})
	return c
}

func (c *client) call(method string, params any) map[string]any {
	c.t.Helper()
	c.id++
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	c.w.Write(append(b, '\n'))
	for c.r.Scan() {
		var m map[string]any
		json.Unmarshal(c.r.Bytes(), &m)
		if id, ok := m["id"].(float64); ok && int(id) == c.id {
			return m
		}
	}
	c.t.Fatal("no response")
	return nil
}

func (c *client) tool(name string, args map[string]any) string {
	c.t.Helper()
	m := c.call("tools/call", map[string]any{"name": name, "arguments": args})
	res, _ := m["result"].(map[string]any)
	if res == nil {
		c.t.Fatalf("no result: %v", m)
	}
	return res["content"].([]any)[0].(map[string]any)["text"].(string)
}

func repo(t *testing.T) string {
	d := t.TempDir()
	c := exec.Command("sh", "-c", "git init -q && git config user.email t@t && git config user.name t && echo x > a && git add -A && git commit -qm i")
	c.Dir = d
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	return d
}

func TestProtocolAndLongRun(t *testing.T) {
	c := newClient(t)
	init := c.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t"}})
	if init["result"].(map[string]any)["serverInfo"].(map[string]any)["name"] != "ship" {
		t.Fatalf("%v", init)
	}
	tl := c.call("tools/list", map[string]any{})
	tools := tl["result"].(map[string]any)["tools"].([]any)
	var names []string
	for _, x := range tools {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "ship_start,ship_status,ship_record,ship_run,ship_finish,ship_review_request,ship_next" {
		t.Fatalf("lead tools: %v", names)
	}
	r := repo(t)
	b := c.tool("ship_start", map[string]any{"project": r, "request": "explore", "mode": "build", "risk": "routine", "reason": "test"})
	item := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(b)
	if item == "" {
		t.Fatal(b)
	}
	out := c.tool("ship_run", map[string]any{"item": item, "command": "sleep 2; echo finished", "purpose": "explore", "wait_s": 1})
	runID := regexp.MustCompile(`run_[0-9A-Z]{20}`).FindString(out)
	if !strings.Contains(out, "Still running") || runID == "" {
		t.Fatalf("want still running: %s", out)
	}
	out = c.tool("ship_run", map[string]any{"run_id": runID, "wait_s": 10})
	if !strings.Contains(out, "PASS") || !strings.Contains(out, "finished") {
		t.Fatalf("wait result: %s", out)
	}
}

func TestCancelAndEOFKillCommands(t *testing.T) {
	c := newClient(t)
	c.call("initialize", map[string]any{})
	r := repo(t)
	b := c.tool("ship_start", map[string]any{"project": r, "request": "x", "mode": "build", "risk": "routine", "reason": "t"})
	item := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(b)
	out := c.tool("ship_run", map[string]any{"item": item, "command": "echo $$ > pid.txt; sleep 600", "purpose": "explore", "wait_s": 1})
	runID := regexp.MustCompile(`run_[0-9A-Z]{20}`).FindString(out)
	t0 := time.Now()
	out = c.tool("ship_run_wait", map[string]any{"run_id": runID, "cancel": true})
	if !strings.Contains(out, "Cancelled") || time.Since(t0) > 6*time.Second {
		t.Fatalf("cancel: %s", out)
	}
	// A second long run, then the client disappears (EOF): the server must kill it.
	out = c.tool("ship_run", map[string]any{"item": item, "command": "sleep 613", "purpose": "explore", "wait_s": 1})
	runID = regexp.MustCompile(`run_[0-9A-Z]{20}`).FindString(out)
	evs := listPGIDs(t)
	c.w.Close()
	select {
	case <-c.srv:
	case <-time.After(15 * time.Second):
		t.Fatal("server did not exit after EOF")
	}
	for _, pg := range evs {
		if m := fsx.GroupMembers(pg); len(m) > 0 {
			t.Fatalf("process group %d survived EOF: %v (%s)", pg, m, runID)
		}
	}
}

// listPGIDs finds the "sleep 613" process groups (a number no other test uses) started by this test process tree.
func listPGIDs(t *testing.T) []int { return listPGIDsFor("sleep 613") }

func listPGIDsFor(needle string) []int {
	out, _ := exec.Command("sh", "-c", "ps -eo pgid=,args= | grep '"+needle+"' | grep -v grep | awk '{print $1}'").Output()
	var pg []int
	for _, f := range strings.Fields(string(out)) {
		var n int
		fmt.Sscan(f, &n)
		pg = append(pg, n)
	}
	return pg
}

func TestConcurrentMutationDuringFinish(t *testing.T) {
	s := New(engine.New(t.TempDir(), "lead"))
	root := repo(t)
	call := func(tool string, args obj) (string, bool) {
		b, _ := json.Marshal(args)
		return s.call(t.Context(), tool, b)
	}
	check := "touch .git/check-started; while [ ! -f .git/check-release ]; do sleep 0.02; done"
	b, failed := call("ship_start", obj{"project": root, "request": "check", "mode": "build", "risk": "routine", "reason": "fixture",
		"criteria": []obj{{"id": "AC1", "expect": "ready", "check": check}}})
	item := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(b)
	if failed || item == "" {
		t.Fatal(b)
	}
	result := make(chan string, 1)
	go func() {
		out, _ := call("ship_finish", obj{"item": item})
		result <- out
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(root, ".git/check-started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("check did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, failed := call("ship_status", obj{"item": item}); failed {
		t.Error("status blocked")
	}
	msg, rejected := call("ship_record", obj{"item": item, "kind": "criteria", "criteria": []obj{{"id": "AC2", "expect": "other", "check": "false"}}})
	if err := os.WriteFile(filepath.Join(root, ".git/check-release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	out := <-result
	if !rejected || !strings.Contains(msg, "busy") || !strings.HasPrefix(out, "VERIFIED") {
		t.Fatalf("record = %s, finish = %s", msg, out)
	}
}

// While a command runs in the background, conflicting mutations are refused at once,
// while status, waiting and cancellation stay responsive.
func TestMutationsDuringBackgroundRun(t *testing.T) {
	s := New(engine.New(t.TempDir(), "lead"))
	root := repo(t)
	call := func(tool string, args obj) (string, bool) {
		b, _ := json.Marshal(args)
		return s.call(t.Context(), tool, b)
	}
	b, _ := call("ship_start", obj{"project": root, "request": "x", "mode": "build", "risk": "routine", "reason": "fixture"})
	item := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(b)
	out, _ := call("ship_run", obj{"item": item, "command": "sleep 30", "purpose": "explore", "wait_s": 1})
	runID := regexp.MustCompile(`run_[0-9A-Z]{20}`).FindString(out)
	if runID == "" {
		t.Fatal(out)
	}
	t0 := time.Now()
	if msg, failed := call("ship_record", obj{"item": item, "kind": "note", "text": "during run"}); !failed || !strings.Contains(msg, "busy with a running command") {
		t.Fatal(msg)
	}
	if msg, failed := call("ship_finish", obj{"item": item}); !failed || !strings.Contains(msg, "busy") {
		t.Fatal(msg)
	}
	if msg, failed := call("ship_status", obj{"item": item}); failed || !strings.Contains(msg, "unresolved") {
		t.Fatal(msg)
	}
	if msg, failed := call("ship_run_wait", obj{"run_id": runID, "cancel": true}); failed || !strings.Contains(msg, "Cancelled") {
		t.Fatal(msg)
	}
	if time.Since(t0) > 10*time.Second {
		t.Fatal("reads or cancellation waited for the run")
	}
	if msg, failed := call("ship_record", obj{"item": item, "kind": "note", "text": "after run"}); failed {
		t.Fatal(msg)
	}
}

// The reviewer's own server offers only the three review tools.
func TestReviewerRoleServer(t *testing.T) {
	c := newClientAs(t, engine.ActorReviewer)
	init := c.call("initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if info := init["result"].(map[string]any)["serverInfo"].(map[string]any); info["name"] != "ship_review" {
		t.Fatalf("server name %v", info["name"])
	}
	list := c.call("tools/list", map[string]any{})["result"].(map[string]any)["tools"].([]any)
	var names []string
	for _, x := range list {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "ship_packet,ship_search,ship_report" {
		t.Fatalf("reviewer tools %v", names)
	}
	m := c.call("tools/call", map[string]any{"name": "ship_start", "arguments": map[string]any{"project": t.TempDir()}})
	res := m["result"].(map[string]any)
	if res["isError"] != true || !strings.Contains(fmt.Sprint(res["content"]), "only ship_packet") {
		t.Fatalf("ship_start on the reviewer server: %v", res)
	}
}

// M2.5: criterion=all, ship_status full, hidden 0.2.0 tools still callable, and every
// call counted against its item.
func TestLighterSurfaceAndCallCounting(t *testing.T) {
	e := engine.New(t.TempDir(), "lead")
	c := serveClient(t, New(e))
	c.call("initialize", map[string]any{})
	r := repo(t)
	b := c.tool("ship_start", map[string]any{"project": r, "request": "x", "mode": "build", "risk": "routine", "reason": "t",
		"criteria": []map[string]any{{"id": "AC1", "expect": "a exists", "check": "test -f a"}},
		"plan":     []map[string]any{{"title": "only step"}}})
	item := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(b)
	if out := c.tool("ship_run", map[string]any{"item": item, "criterion": "all"}); !strings.Contains(out, "Every criterion has current proof") {
		t.Fatalf("criterion=all: %s", out)
	}
	if out := c.tool("ship_run", map[string]any{"item": item, "criterion": "all", "command": "true"}); !strings.Contains(out, "leave command out") {
		t.Fatalf("criterion=all with a command: %s", out)
	}
	if out := c.tool("ship_status", map[string]any{"item": item, "full": true}); !strings.Contains(out, "only step") {
		t.Fatalf("full status is the handoff: %s", out)
	}
	if out := c.tool("ship_handoff", map[string]any{"item": item}); !strings.Contains(out, "only step") {
		t.Fatalf("the hidden 0.2.0 tool still works: %s", out)
	}
	c.tool("ship_finish", map[string]any{"item": item})
	time.Sleep(100 * time.Millisecond) // the counter is written after the reply
	st, err := e.Stats(item)
	if err != nil || !strings.Contains(st, "SHIP tool calls: 6 (1 returned an error)") || !strings.Contains(st, "ship_run 2") {
		t.Fatalf("%v\n%s", err, st)
	}
}
