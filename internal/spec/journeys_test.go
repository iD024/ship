package spec

import (
	"strings"
	"testing"

	"github.com/iD024/ship/internal/journey"
)

func webPlan(covers ...string) Plan {
	p := part("P1")
	p.Accept = []string{"one", "two"}
	p.Tasks = []Task{task("T1", 1)}
	return Plan{Parts: []Part{p}, App: &journey.App{Static: "site"}, Journeys: []journey.Journey{
		{ID: "J1", Title: "Look", After: "P1", Covers: covers, Steps: []string{"open /", `see "two"`}}}}
}

func TestValidateJourneys(t *testing.T) {
	o, _ := Parse([]byte("# A\nx\n"))
	with := func(f func(*Plan)) Plan { p := webPlan("P1:2"); f(&p); return p }
	// A line only a journey covers needs no criterion; without the journey it does.
	problems(t, webPlan("P1:2"), o, true, "")
	problems(t, webPlan(), o, true, "accept line 2 is covered by no")
	if p := webPlan("P1:2"); len(p.PartProblems(p.Parts[0])) != 0 {
		t.Error("PartProblems doesn't know what a journey covers")
	}

	problems(t, with(func(p *Plan) { p.Journeys[0].Steps[1] = "wait" }), o, false, `journey J1: step 2: "wait" is not a step`)
	problems(t, with(func(p *Plan) { p.Journeys = append(p.Journeys, p.Journeys[0]) }), o, false, "journey J1 appears twice")
	problems(t, with(func(p *Plan) {
		for _, id := range []string{"J2", "J3", "J4", "J5", "J6"} {
			j := p.Journeys[0]
			j.ID = id
			p.Journeys = append(p.Journeys, j)
		}
	}), o, false, "6 journeys (at most 5)")
	problems(t, with(func(p *Plan) { p.App = &journey.App{} }), o, false, "app:")

	// While the plan is still being sent, a part or the app may be missing; at the end not.
	noApp := with(func(p *Plan) { p.App = nil })
	problems(t, noApp, o, false, "")
	problems(t, noApp, o, true, "journeys need app")
	gone := with(func(p *Plan) { p.Journeys[0].After, p.Journeys[0].Covers = "P7", []string{"P7:1"} })
	problems(t, gone, o, false, "")
	problems(t, gone, o, true, "journey J1: after P7, which is not a part")
	problems(t, webPlan("P1:2", "P1:3"), o, true, "journey J1: covers P1:3, but the part has 2 accept lines")
}

func TestMergeKeepsJourneys(t *testing.T) {
	a := webPlan("P1:2")
	m := Merge(a, Plan{Parts: []Part{part("P2")}})
	if m.App == nil || len(m.Journeys) != 1 {
		t.Fatalf("lost: %+v", m)
	}
	j := a.Journeys[0]
	j.Title = "New"
	k := j
	k.ID = "J2"
	m = Merge(a, Plan{App: &journey.App{Static: "dist"}, Journeys: []journey.Journey{j, k}})
	if m.App.Static != "dist" || len(m.Journeys) != 2 || m.Journeys[0].Title != "New" || a.Journeys[0].Title != "Look" {
		t.Fatalf("merged: %+v", m)
	}
}

func TestFormatListsTheSteps(t *testing.T) {
	if !strings.Contains(Format, journey.Forms) {
		t.Fatal("Format doesn't list the step forms")
	}
}
