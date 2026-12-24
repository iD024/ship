package engine

import (
	"strings"
	"testing"
)

// Outside a spec the Lead builds every task itself, also where the Builders are installed
// and the plan has tasks that could run at once. Only ship_next drives Builders, and it
// runs only specs, so nothing SHIP says may offer a crew here.
func TestPlanOutsideASpecIsBuiltByTheLead(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"build", "debug"} {
		repo := crewRepoWithRole(t)
		e := newEngine(t, t.TempDir())
		briefing, err := e.Start(ctx, StartInput{Project: repo, Request: "two parts", Mode: mode, Risk: "routine", Reason: "callers"})
		if err != nil {
			t.Fatal(err)
		}
		item := reItem.FindString(briefing)
		tasks := append(crewTasks(), Task{ID: "t0", Title: "Wire both", Criteria: []string{"AC4"}, Writes: []string{"e.txt"}})
		tasks[0].DependsOn = []string{"t2"} // t1 waits for t2
		crit := append(crewCriteria(),
			Criterion{ID: "AC3", Expect: "c.txt says gamma", Check: "./check.sh c.txt gamma", ExpectRed: true},
			Criterion{ID: "AC4", Expect: "e.txt says eps", Check: "./check.sh e.txt eps", ExpectRed: true})
		plan, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crit, Tasks: tasks})
		if err != nil {
			t.Fatal(err)
		}
		has(t, plan, "Plan: 3 task(s). Build them yourself, in this order:\n1. t2 Beta\n2. t1 Alpha (after t2)\n3. t0 Wire both\n",
			"Criteria no task owns: AC3.", briefTitle)
		resumed, err := e.Start(ctx, StartInput{Project: repo, Item: item})
		if err != nil {
			t.Fatal(err)
		}
		handoff, err := e.Handoff(ctx, item)
		if err != nil {
			t.Fatal(err)
		}
		next := NextAction(stateOf(t, e, item), policyOf(t, repo), "")
		if !strings.HasPrefix(next, "Write a failing test for AC1") {
			t.Fatalf("%s: next: %s", mode, next)
		}
		for name, text := range map[string]string{"briefing": briefing, "plan": plan, "resume": resumed, "handoff": handoff, "next": next} {
			for _, no := range []string{"Crew", "crew", "Builder", "ship_wave", "ship_next", "wave", "Lead first"} {
				if strings.Contains(text, no) {
					t.Errorf("%s: the %s says %q:\n%s", mode, name, no, text)
				}
			}
		}
		if _, err := owner(e).Decide(ctx, item, "go-solo", "", "x"); err == nil {
			t.Errorf("%s: there is no crew to stop", mode)
		}
		if _, err := owner(e).Decide(ctx, item, "retry-task", "t1", "x"); err == nil {
			t.Errorf("%s: there is no Builder to start again", mode)
		}
	}
}
