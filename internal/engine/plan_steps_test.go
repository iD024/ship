package engine

import (
	"strings"
	"testing"

	"github.com/iD024/ship/assets"
)

const planTitle = "How to plan (SHIP planning steps)"

// The planning steps replace two skill files of about 28 KB in every spec intake. They stay
// in the conversation, so each byte is read again on every later turn.
func TestPlanStepsAreSmallAndSayWhatTheSkillsWereFor(t *testing.T) {
	t.Parallel()
	s := string(assets.PlanSteps)
	if len(s) > 2400 || !strings.HasPrefix(s, planTitle) {
		t.Fatalf("the planning steps are %d bytes (limit 2400): %.60q", len(s), s)
	}
	for _, want := range []string{
		`"just build it" accepts`, "At most 2 rounds", // the owner's one yes
		"never mentions",                // inputs the spec is silent on get a criterion
		"smallest piece",                // task size
		"no jsdom",                      // a journey is the page's test
		"one task",                      // small work isn't split
		"manual", "searches the source", // a line for eyes isn't proven by a text search
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the planning steps don't say %q", want)
		}
	}
	for _, other := range []string{"docs/superpowers", "brainstorming", "writing-plans", "at the same time"} {
		if strings.Contains(s, other) {
			t.Errorf("the planning steps send the agent to %q", other)
		}
	}
}

func TestAgentTextsRejectTestsThatOnlySearchTheSource(t *testing.T) {
	t.Parallel()
	if !strings.Contains(string(assets.Brief), "searching source text") {
		t.Error("the builder brief doesn't rule out a test that only searches the source")
	}
	if r := string(assets.Reviewer); !strings.Contains(r, "reasonable user") || !strings.Contains(r, "plan asks for") {
		t.Error("the Reviewer isn't told how to judge what the spec leaves out, or a defect the plan asks for")
	}
	if strings.Contains(string(assets.Steps), "brainstorming") {
		t.Error("the Build steps still send the agent to a skill file for the design")
	}
}
