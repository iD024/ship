package diagnose

import (
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/trace"
)

func TestFailedJourneyNamesStepWidthAndPicture(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	fail := func(run string, min int, cmd, verdict, tail string, shots ...string) Failure {
		return Failure{Item: "it_A", RunID: run, Command: cmd, Criterion: "J1", Verdict: verdict, Exit: 1, TS: t0.Add(time.Duration(min) * time.Minute), Tail: tail, Shots: shots, Ref: run}
	}
	const j1, j2 = "ship journey J1@0123456789ab", "ship journey J2@0123456789ab"
	in := &Input{Items: []Item{{ID: "it_A", Part: "P2", Created: t0}}}
	in.Failures = []Failure{
		fail("run_1", 1, j1, "fail", "FAIL J1 Buy a plant\n- step 3, see \"1 item\": there is no \"1 item\" on the page (at 360 px)\nnote: small print", "/s/run_1/J1-360.jpg", "/s/run_1/J1-1280.jpg"),
		fail("run_2", 2, j2, "unavailable", "NOT CHECKED J2 Pay: no Chrome or Chromium was found"),
		fail("run_3", 3, "npm test", "fail", "- step 9 of something else"),
	}
	in.Lines = []Line{{Line: trace.Line{TS: t0.Add(4 * time.Minute), Kind: "run", Event: "end", Item: "it_A", Command: j1, Text: "pass J1"}}}
	got := findRule(Diagnose(in), 21)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	complete(t, got[0])
	text := got[0].What + "\n" + strings.Join(got[0].Evidence, "\n")
	for _, want := range []string{"J1 Buy a plant", "failed once", "passed later, at 10:04:00", `step 3, see "1 item"`, "at 360 px", "/s/run_1/J1-360.jpg", "/s/run_1/J1-1280.jpg", "P2"} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "small print") || strings.Contains(text, "step 9") {
		t.Error(text)
	}
	if text = got[1].Title + got[1].What; !strings.Contains(text, "J2 Pay") || !strings.Contains(text, "not checked in a browser") || !strings.Contains(text, "no Chrome") {
		t.Error(text)
	}
}
