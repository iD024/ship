package diagnose

import (
	"strings"
	"testing"

	"github.com/iD024/ship/internal/trace"
)

// The third run on 0.3.10 was fine, but its diagnosis counted what the Lead built itself as
// Builder tasks, called one ordinary acceptance a sign of a wrong rule, and said that a
// Builder "started its SHIP server (no start line was found)".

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
