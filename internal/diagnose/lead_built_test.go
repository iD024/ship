package diagnose

import (
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/trace"
)

// The third run on 0.3.10 was fine, but its diagnosis counted what the Lead built itself as
// Builder tasks, called one ordinary acceptance a sign of a wrong rule, and said that a
// Builder "started its SHIP server (no start line was found)".

func leadTurns(in *Input, from, n int) {
	for i := 0; i < n; i++ {
		in.Lines = append(in.Lines, Line{Line: trace.Line{TS: at310(from).Add(time.Duration(i) * time.Second), Kind: "meter", Event: "turn", Role: "lead"}})
	}
}

func TestM310LeadBuiltTasksAreNotBuilderTasks(t *testing.T) {
	in := &Input{Now: at310(60), Items: []Item{{ID: "it_6", Part: "P6", Role: "part", Created: at310(0), Updated: at310(10)}},
		Packets: map[string]Packet{"tk_8": {ID: "tk_8", Item: "it_6", Task: "T8", ByLead: true, Created: at310(0)}, "tk_9": {ID: "tk_9", Item: "it_6", Task: "T8", ByLead: true, Created: at310(1)}}}
	leadTurns(in, 1, 28)
	in.Lines = append(in.Lines, Line{Line: trace.Line{TS: at310(0).Add(time.Second), Kind: "call", Method: "initialize", Role: "builder"}})
	for _, rule := range []int{1, 11} {
		if fs := findRule(Diagnose(in), rule); len(fs) != 0 {
			t.Errorf("rule %d on a part the Lead built: %+v", rule, fs)
		}
	}
	// A part with both: only the turns while a Builder had its task count.
	in.Packets["tk_b"] = Packet{ID: "tk_b", Item: "it_6", Task: "T7", Created: at310(5), Claimed: true}
	in.Lines = append(in.Lines, Line{Line: trace.Line{TS: at310(7), Kind: "call", Event: "task_reported", Role: "builder", Packet: "tk_b", Item: "it_6"}})
	if fs := findRule(Diagnose(in), 11); len(fs) != 0 {
		t.Errorf("the Lead's turns for its own tasks: %+v", fs)
	}
	leadTurns(in, 6, 9)
	f := oneFinding(t, in, 11, "9 Lead turns", "1 Builder task")
	if strings.Contains(f.What, "28") || strings.Contains(f.What, "37") {
		t.Errorf("%s", f.What)
	}
	for _, r := range Timeline(in) {
		if strings.Contains(r.Text, "tk_8") && strings.Contains(r.Text, "handed out") {
			t.Errorf("a Lead's own task is not handed out: %s", r.Text)
		}
	}
}

func TestM310LateServerStartIsFoundOrSaidPlainly(t *testing.T) {
	in := &Input{Now: at310(60), Packets: map[string]Packet{"tk_4": {ID: "tk_4", Item: "it_3", Task: "T4", Created: at310(0), Claimed: true}}}
	line := func(sec int, l trace.Line) {
		l.TS = at310(0).Add(time.Duration(sec) * time.Second)
		in.Lines = append(in.Lines, Line{Line: l})
	}
	line(0, trace.Line{Kind: "conduct", Event: "packet", Role: "lead", Item: "it_3", Packet: "tk_4", Task: "T4"})
	line(94, trace.Line{Kind: "conduct", Event: "no_tools_retry", Role: "lead", Item: "it_3", Packet: "tk_4", Task: "T4"})
	line(103, trace.Line{Kind: "call", Method: "tools/call", Tool: "ship_packet", Role: "builder", Item: "it_3", Packet: "tk_4"})
	f := oneFinding(t, in, 1, "T4", "no start of a Builder's SHIP server", "invoked it again once", "fetched its packet at 18:35:43")
	if strings.Contains(f.What, "started its SHIP server") {
		t.Errorf("contradicts itself: %s", f.What)
	}
	// Four seconds after the hand-out, as in the run.
	line(4, trace.Line{Kind: "server", Event: "start", Role: "builder", PID: 9128})
	line(4, trace.Line{Kind: "call", Method: "initialize", Role: "builder", PID: 9128})
	line(100, trace.Line{Kind: "server", Event: "start", Role: "builder", PID: 9999}) // after the retry: not this start
	f = oneFinding(t, in, 1, "4s after the hand-out", "pid=9128")
	if strings.Contains(f.What+strings.Join(f.Evidence, "\n"), "no start of") || strings.Contains(strings.Join(f.Evidence, "\n"), "9999") {
		t.Errorf("%s\n%s", f.What, strings.Join(f.Evidence, "\n"))
	}
}

func TestM310NormalAcceptIsNoFinding(t *testing.T) {
	in := &Input{Now: at310(60), Decisions: []Decision{{TS: at310(5), Item: "it_5", Part: "P5", What: "review-accept", Why: "looks good", Chat: true, Proof: "checked against the conversation"}}}
	fs := Diagnose(in)
	if len(findRule(fs, 14)) != 0 {
		t.Fatalf("an acceptance SHIP always asks for: %+v", fs)
	}
	out := RenderFindings(fs, in)
	for _, w := range []string{"P5", "accepted in chat", "looks good", "checked against the conversation", "No problems found"} {
		if !strings.Contains(out, w) {
			t.Errorf("lacks %q:\n%s", w, out)
		}
	}
	in.Decisions[0].Proof = "passed on by the agent, not checked"
	if out := RenderFindings(nil, in); !strings.Contains(out, "passed on by the agent, not checked") {
		t.Errorf("%s", out)
	}
	in.Decisions[0].Proof = ""
	if out := RenderFindings(nil, in); !strings.Contains(out, "no record of a check against the conversation") {
		t.Errorf("%s", out)
	}
	// One waiver is a decision, not yet a pattern; the same kind again may be one.
	in.Decisions = append(in.Decisions, Decision{TS: at310(6), Item: "it_5", Part: "P5", What: "waive red:AC1", Why: "text only"})
	f := oneFinding(t, in, 14, "once in the terminal", "waive red:AC1")
	if strings.Contains(f.Cause+f.Next, "wrong") || strings.Contains(f.What, "accept") {
		t.Errorf("%+v", f)
	}
	in.Decisions = append(in.Decisions, Decision{TS: at310(7), Item: "it_6", Part: "P6", What: "waive red:AC2", Why: "text only"})
	if f := oneFinding(t, in, 14, "2 times in the terminal"); !strings.Contains(f.Cause, "waive came up 2 times") {
		t.Errorf("%+v", f)
	}
}

func TestM310TimelineShowsTheAcceptance(t *testing.T) {
	in := &Input{Now: at310(60), Lines: []Line{{Line: trace.Line{TS: at310(5), Kind: "event", Event: "review_accepted", Item: "it_5", Role: "lead",
		Text: `{"evidence_ids":["ev_01MAJ3W0XKFWN4GXXZCE","ev_01MAJ3W1HS6EDC3AE…`}}}, // the trace cuts long texts
		Decisions: []Decision{{TS: at310(5), Item: "it_5", Part: "P5", What: "review-accept", Why: "looks good", Chat: true, Proof: "checked against the conversation"}}}
	rows := Timeline(in)
	if len(rows) != 1 || rows[0].Text != `review accepted in chat: "looks good" (checked against the conversation)` {
		t.Fatalf("%+v", rows)
	}
}

// A test written before its code has to fail: that is no warning in the timeline either.
func TestM310TimelineExpectedFailureIsNoWarning(t *testing.T) {
	end := func(purpose, verdict string) Row {
		in := &Input{Now: at310(60), Lines: []Line{{Line: trace.Line{TS: at310(5), Kind: "run", Event: "end", Item: "it_1", RunID: "run_1", Command: "node --test a.test.js", Purpose: purpose, Text: verdict, Error: true, Role: "lead"}}}}
		return Timeline(in)[0]
	}
	if r := end("red", "fail"); r.Warn || !strings.Contains(r.Text, "ended fail") || !strings.Contains(r.Text, "as it should") {
		t.Errorf("%+v", r)
	}
	for _, r := range []Row{end("green", "fail"), end("red", "error"), end("red", "timeout")} {
		if !r.Warn || strings.Contains(r.Text, "as it should") {
			t.Errorf("%+v", r)
		}
	}
}
