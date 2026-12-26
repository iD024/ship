package diagnose

import (
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/trace"
)

// pause is a part that worked, then these lines a second apart, then 36 minutes of nothing,
// then next.
func pause(before []trace.Line, next trace.Line) *Input {
	t0 := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)
	in := &Input{Now: t0.Add(2 * time.Hour), Items: []Item{{ID: "it_A", Created: t0, Updated: t0.Add(time.Hour), Part: "P1", Role: "part"}}}
	at := t0
	for _, l := range append([]trace.Line{{Kind: "call", Method: "tools/call", Tool: "ship_run"}}, before...) {
		at = at.Add(time.Second)
		l.TS, l.Item = at, "it_A"
		in.Lines = append(in.Lines, Line{Line: l})
	}
	next.TS, next.Item = at.Add(36*time.Minute), "it_A"
	in.Lines = append(in.Lines, Line{Line: next})
	return in
}

func TestWaitingForTheOwnerIsNoSilentGap(t *testing.T) {
	step := func(action string) trace.Line { return trace.Line{Kind: "conduct", Event: "step", Action: action} }
	next := func(action string) trace.Line {
		return trace.Line{Kind: "call", Method: "tools/call", Tool: "ship_next", Action: action}
	}
	stop := trace.Line{Kind: "hook", Event: "Stop", Role: "lead", Decision: "stop"}
	question := trace.Line{Kind: "hook", Event: "Stop", Role: "lead", Decision: "stop", Reason: "asks_owner"}
	status := trace.Line{Kind: "call", Method: "tools/call", Tool: "ship_status"}
	run := trace.Line{Kind: "run", Event: "end", Text: "pass"}
	turn := trace.Line{Kind: "hook", Event: "PreInvocation", Role: "lead", Decision: "allow"}
	reply := trace.Line{Kind: "call", Method: "tools/call", Tool: "ship_record", Args: "kind=decision source=user_chat text=yes"}
	for _, c := range []struct {
		name    string
		before  []trace.Line
		after   trace.Line
		waiting bool
	}{
		{"ship_next asked", []trace.Line{step("ask"), next("ask")}, turn, true},
		{"asked, then looked at the status and stopped", []trace.Line{step("ask"), next("ask"), turn, status, stop}, turn, true},
		{"an ask without a step", []trace.Line{{Kind: "conduct", Event: "ask", Text: "Which one?"}, next("ask")}, turn, true},
		{"ready for review", []trace.Line{{Kind: "gate", Event: "finish", Decision: "ready_for_review"}, {Kind: "call", Method: "tools/call", Tool: "ship_finish"}}, turn, true},
		{"the agent ended its turn", []trace.Line{run, stop}, turn, true},
		{"a reply comes next", []trace.Line{run}, reply, true},
		{"nothing says why", []trace.Line{run}, turn, false},
		{"asked, answered and worked on", []trace.Line{step("ask"), next("ask"), step("do"), next("do"), run}, turn, false},
		{"turn ended while a Builder works", []trace.Line{step("invoke"), next("invoke"), stop}, turn, false},
		{"turn ended in the middle of the Lead's task", []trace.Line{step("do"), next("do"), run, stop}, turn, false},
		{"the agent asked in the middle of its task", []trace.Line{step("do"), next("do"), run, question}, turn, true},
		{"a Builder's turn ended", []trace.Line{run, {Kind: "hook", Event: "Stop", Role: "subagent", Decision: "stop"}}, turn, false},
	} {
		in := pause(c.before, c.after)
		found := findRule(Diagnose(in), 10)
		if (len(found) == 0) != c.waiting {
			t.Errorf("%s: findings %+v", c.name, found)
		}
		var tl strings.Builder
		RenderTimeline(in, &tl)
		if want := map[bool]string{true: "36 min waiting for you", false: "36 min with no SHIP call"}[c.waiting]; !strings.Contains(tl.String(), want) {
			t.Errorf("%s: the timeline lacks %q:\n%s", c.name, want, tl.String())
		}
	}
}

func TestTimelineShowsWhatWasAsked(t *testing.T) {
	in := pause([]trace.Line{{Kind: "conduct", Event: "ask", Text: "P6 needs the Reviewer now"}}, trace.Line{Kind: "run", Event: "end"})
	var tl strings.Builder
	RenderTimeline(in, &tl)
	if !strings.Contains(tl.String(), "SHIP asked you: P6 needs the Reviewer now") {
		t.Error(tl.String())
	}
}
