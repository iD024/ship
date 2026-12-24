package mcp

import (
	"bufio"
	"context"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/engine"
	"github.com/iD024/ship/internal/fsx"
)

// 0.3.7 F2: when the client stops the server with a signal (ctx ends), every command it
// started is stopped and recorded before ServeContext returns.
func TestServeContextStopsRuns(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	home := t.TempDir()
	s := New(engine.New(home, "lead"))
	sctx, stop := context.WithCancel(context.Background())
	c := &client{t: t, w: inW, r: bufio.NewScanner(outR), srv: make(chan error, 1)}
	c.r.Buffer(make([]byte, 1<<20), 16<<20)
	go func() { c.srv <- s.ServeContext(sctx, inR, outW); outW.Close() }()
	defer inW.Close()
	c.call("initialize", map[string]any{})
	r := repo(t)
	b := c.tool("ship_start", map[string]any{"project": r, "request": "x", "mode": "build", "risk": "routine", "reason": "t"})
	item := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(b)
	out := c.tool("ship_run", map[string]any{"item": item, "command": "sleep 619", "purpose": "explore", "wait_s": 1})
	if !strings.Contains(out, "Still running") {
		t.Fatalf("want still running: %s", out)
	}
	pgs := listPGIDsFor("sleep 619")
	if len(pgs) == 0 {
		t.Fatal("no process group found")
	}
	go func() { // keep reading so the server never blocks on a write
		for c.r.Scan() {
		}
	}()
	t0 := time.Now()
	stop()
	select {
	case <-c.srv:
	case <-time.After(12 * time.Second):
		t.Fatal("server did not stop when its context ended")
	}
	if d := time.Since(t0); d > 9*time.Second {
		t.Fatalf("stop took %s", d)
	}
	for _, pg := range pgs {
		if m := fsx.GroupMembers(pg); len(m) > 0 {
			t.Fatalf("process group %d survived: %v", pg, m)
		}
	}
	st, err := engine.New(home, "user").Status(context.Background(), item, "")
	if err != nil || strings.Contains(st, "unresolved") || strings.Contains(st, "cut off") {
		t.Fatalf("status after stop: %v\n%s", err, st)
	}
}
