package diagnose

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/trace"
)

func fixture() *Input {
	t0 := time.Date(2026, 12, 19, 15, 0, 0, 0, time.Local)
	exit0 := 0
	l := func(d time.Duration, tl trace.Line) Line {
		tl.TS = t0.Add(d)
		return Line{Line: tl, Ref: "trace.jsonl:1"}
	}
	return &Input{
		Now: t0.Add(time.Hour), Scope: "item it_1", From: t0, To: t0.Add(time.Hour), Degraded: true,
		HostNotes: []string{"Antigravity CLI log: not found"},
		Items:     []Item{{ID: "it_1", Part: "P3", Status: "building", Open: true, Created: t0}},
		Packets:   map[string]Packet{"pk_1": {ID: "pk_1", Task: "T2"}},
		Failures:  []Failure{{RunID: "r1", Tail: "FAIL: <boom> & more"}},
		Lines: []Line{
			l(0, trace.Line{Kind: "server", Event: "start", PID: 123, Role: "lead", Version: "0.3.8"}),
			l(time.Second, trace.Line{Kind: "call", Method: "tools/call", Tool: "ship_next", Item: "it_1", Action: "invoke", Task: "T1, T2", Step: "4"}),
			l(2*time.Second, trace.Line{Kind: "hook", Event: "PreToolUse", Decision: "allow"}),
			l(3*time.Second, trace.Line{Kind: "hook", Event: "PreToolUse", Decision: "allow"}),
			l(4*time.Second, trace.Line{Kind: "hook", Event: "PreToolUse", Decision: "deny", Tool: "run_command", Reason: "run_command_open_item"}),
			l(5*time.Second, trace.Line{Kind: "call", Tool: "ship_write", Role: "builder", Packet: "pk_1", Item: "it_1"}),
			l(6*time.Second, trace.Line{Kind: "call", Tool: "ship_write", Role: "builder", Packet: "pk_1", Item: "it_1"}),
			l(7*time.Second, trace.Line{Kind: "run", Event: "end", RunID: "r1", Command: "flutter test", Text: "fail", Exit: &exit0, MS: 4100, Error: true, Item: "it_1"}),
			l(20*time.Minute, trace.Line{Kind: "gate", Event: "finish", Decision: "refused", Text: "needs a review"}),
			l(21*time.Minute, trace.Line{Kind: "conduct", Event: "packet", Packet: "pk_1", Reason: "fix", Text: "fix: ", Attempt: 2}),
		},
	}
}

func TestTimelineRows(t *testing.T) {
	var b bytes.Buffer
	RenderTimeline(fixture(), &b)
	out := b.String()
	for _, want := range []string{
		"(degraded: built from records older than the trace)", "Host: Antigravity CLI log: not found",
		"ship_next → invoke T1, T2 (P3, step 4)", "server start pid 123 (lead, 0.3.8)",
		"2 hook allows", "hook denied run_command (run_command_open_item)",
		"Builder T2 wrote 2 files", "run flutter test ended fail in 4.1 s",
		"⏸ 20 min with no SHIP call", "⚠ finish refused: needs a review", "the fix text is empty",
		"FAIL: <boom> & more",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Count(out, "⚠") < 3 {
		t.Errorf("expected several warnings:\n%s", out)
	}
}

func TestTimelineHTML(t *testing.T) {
	var b bytes.Buffer
	if err := RenderHTML(fixture(), &b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.HasPrefix(out, "<!DOCTYPE html>") || !strings.Contains(out, "</html>") {
		t.Fatal("not a full document")
	}
	if strings.Contains(out, "<boom>") || !strings.Contains(out, "&lt;boom&gt;") {
		t.Errorf("tail not escaped")
	}
	if !strings.Contains(out, "prefers-color-scheme:dark") || strings.Contains(out, "<script") {
		t.Errorf("css/js expectations")
	}
}
