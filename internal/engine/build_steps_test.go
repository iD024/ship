package engine

import (
	"strings"
	"testing"

	"github.com/iD024/ship/assets"
)

const stepsTitle = "Steps for Build and Debug"

// The steps of a Build or Debug item are in ship_start's reply, not in the skill. The App
// keeps one SHIP server for several conversations, and the server can't tell them apart, so
// every start and resume gives them in full.
func TestBuildAndDebugGetTheirSteps(t *testing.T) {
	t.Parallel()
	if !strings.HasPrefix(string(assets.Steps), stepsTitle) || strings.Contains(string(assets.Skill), "expect_red: true") {
		t.Fatal("the steps stand in their own file, not in the skill")
	}
	for _, mode := range []string{"build", "debug"} {
		repo := crewRepoWithRole(t)
		e := newEngine(t, t.TempDir())
		in := StartInput{Project: repo, Request: "x", Mode: mode, Risk: "routine", Reason: "r"}
		first, err := e.Start(ctx, in)
		if err != nil || strings.Count(first, stepsTitle) != 1 || !strings.Contains(first, `ship_run(criterion="all", purpose="red")`) {
			t.Fatalf("%s: %v\n%s", mode, err, first)
		}
		if i, j := strings.Index(first, stepsTitle), strings.LastIndex(first, "Next: "); i > j {
			t.Fatalf("%s: the reply ends with Next:\n%s", mode, first)
		}
		item := reItem.FindString(first)
		if again, err := e.Start(ctx, StartInput{Project: repo, Item: item}); err != nil || strings.Count(again, stepsTitle) != 1 {
			t.Fatalf("%s: resumed on the same server: %v\n%s", mode, err, again)
		}
		if second, err := e.Start(ctx, in); err != nil || strings.Count(second, stepsTitle) != 1 {
			t.Fatalf("%s: a second item on the same server: %v\n%s", mode, err, second)
		}
		other := newEngine(t, e.Home)
		if b, err := other.Start(ctx, StartInput{Project: repo, Item: item, Takeover: true}); err != nil || strings.Count(b, stepsTitle) != 1 {
			t.Fatalf("%s: resumed in a new conversation: %v\n%s", mode, err, b)
		}
	}
}

func TestOnlyBuildAndDebugGetTheSteps(t *testing.T) {
	t.Parallel()
	repo := crewRepoWithRole(t)
	for _, mode := range []string{"answer", "design"} {
		b, err := newEngine(t, t.TempDir()).Start(ctx, StartInput{Project: repo, Request: "x", Mode: mode, Risk: "routine", Reason: "r"})
		if err != nil || strings.Contains(b, stepsTitle) {
			t.Fatalf("%s: %v\n%s", mode, err, b)
		}
	}
	// ship_next leads a spec run, so neither the intake nor a part has them.
	spec := specRepo(t)
	e := newEngine(t, t.TempDir())
	_, b := specIntake(t, e, spec)
	if strings.Contains(b, stepsTitle) {
		t.Fatalf("the intake:\n%s", b)
	}
	planned(t, e, spec, true)
	if p, err := e.Start(ctx, StartInput{Project: spec, Spec: "docs/shop.md"}); err != nil || strings.Contains(p, stepsTitle) {
		t.Fatalf("a part: %v\n%s", err, p)
	}
}

// An item that turns into a Build later never had them from ship_start.
func TestAnItemThatBecomesABuildGetsTheSteps(t *testing.T) {
	t.Parallel()
	repo := crewRepoWithRole(t)
	e := newEngine(t, t.TempDir())
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "x", Mode: "answer", Risk: "routine", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.Record(ctx, RecordInput{Item: reItem.FindString(b), Kind: "mode", Mode: "build", Text: "the user wants it built"})
	if err != nil || strings.Count(out, stepsTitle) != 1 {
		t.Fatalf("answer to build: %v\n%s", err, out)
	}
}

func TestAnApprovedDesignGetsTheSteps(t *testing.T) {
	t.Parallel()
	repo := shopRepo(t)
	e := newEngine(t, t.TempDir())
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "a design", Mode: "design", Risk: "routine", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	item := reItem.FindString(b)
	write(t, repo, "docs/d.md", "# d\n")
	for _, in := range []RecordInput{
		{Kind: "design", Text: "docs/d.md"},
		{Kind: "criteria", Criteria: []Criterion{{ID: "AC1", Expect: "x", Check: "true"}}},
		{Kind: "plan", Steps: []Step{{Title: "x"}}},
		{Kind: "design_approval", Source: "user_chat", Text: "yes, build it"},
	} {
		in.Item = item
		if _, err := e.Record(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	r, handoff, err := e.Finish(ctx, FinishInput{Item: item})
	if err != nil || r.Status != statusDesignApproved || strings.Count(RenderFinish(r, handoff), stepsTitle) != 1 {
		t.Fatalf("%v %+v\n%s", err, r, handoff)
	}
}
