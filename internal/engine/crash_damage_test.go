package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iD024/ship/internal/trace"
)

// After a power cut a log can hold NUL bytes where unsynced lines were, with whole lines
// behind them (appended after the restart), and a last line cut short.
func TestM310LogReadersSkipCrashDamage(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	pid := mustPid(t, e, repo)
	now := time.Now().UTC().Format(time.RFC3339)
	nul := string(make([]byte, 5<<20)) // longer than any reader's line limit
	put := func(dir, name, line string) string {
		write(t, dir, name, line+"\n"+nul+line+"\n"+line[:len(line)/2])
		return filepath.Join(dir, name)
	}
	dir := e.projectDir(pid)
	put(dir, trace.File, `{"ts":"`+now+`","kind":"call","tool":"ship_run"}`)
	if n := len(trace.Read(dir)); n != 2 {
		t.Fatalf("trace: %d lines, want 2", n)
	}
	put(dir, "meter.jsonl", `{"ts":"`+now+`","class":"read","tool":"view_file"}`)
	if n := len(e.readMeter(pid)); n != 2 {
		t.Fatalf("meter: %d lines, want 2", n)
	}
	put(e.Home, serversFile, `{"ts":"`+now+`","role":"lead","event":"initialize","pid":1}`)
	if n := len(e.readServers()); n != 2 {
		t.Fatalf("servers: %d lines, want 2", n)
	}
	p := put(dir, "calls.jsonl", `{"ts":"`+now+`","tool":"ship_run","ms":3}`)
	if _, n, _ := readCalls(p); n != 2 {
		t.Fatalf("calls: %d, want 2", n)
	}
	put(dir, "hook-calls.jsonl", `{"ts":"`+now+`","conversation":"c","tool":"ship_run"}`)
	if n := len(e.shipCalls(pid)); n != 2 {
		t.Fatalf("hook calls: %d, want 2", n)
	}
	if n := len(e.shipCallsAll(pid)); n != 2 {
		t.Fatalf("all hook calls: %d, want 2", n)
	}
	os.Remove(p)
}
