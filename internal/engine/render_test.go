package engine

import (
	"strings"
	"testing"

	"github.com/iD024/ship/internal/evidence"
)

func TestRunOutputIsShapedForTheReader(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("line of test output\n", 400) + "THE END\n"
	mk := func(verdict string, parsed bool) *RunOutput {
		return &RunOutput{Tail: long, Next: "go on", Evidence: evidence.Record{ID: "ev_1", Verdict: verdict, Purpose: "green", Tests: evidence.Tests{Parsed: parsed, Selected: 3, Passed: 3}}}
	}
	pass := RenderRun(mk("pass", true))
	fail := RenderRun(mk("fail", true))
	unparsed := RenderRun(mk("pass", false))
	if len(pass) > 1200 || !strings.Contains(pass, "THE END") {
		t.Fatalf("a passing run with test counts shows only a short tail (%d bytes)", len(pass))
	}
	if len(fail) > 3400 || len(fail) <= len(pass) || !strings.Contains(fail, "THE END") {
		t.Fatalf("a failure keeps more, but is capped (%d bytes)", len(fail))
	}
	if len(unparsed) <= len(pass) {
		t.Fatalf("a pass without parsed counts keeps its evidence tail (%d bytes)", len(unparsed))
	}
}
