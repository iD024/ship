package engine

import (
	"strings"
	"testing"

	"github.com/iD024/ship/internal/policy"
)

// The crew line of a spec part whose tasks aren't known yet, the charter's team limits and
// the handoff's crew block.
func TestPartCrewLine(t *testing.T) {
	t.Parallel()
	c, err := policy.Parse([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	// Not opted in: no line at all.
	if l := partCrewLine(crewRepo(t), c); l != "" {
		t.Fatalf("a repo without SHIP's roles got %q", l)
	}
	// Opted in by 0.2.x (Reviewer only): unavailable, with the fix.
	r := crewRepo(t)
	write(t, r, ".agents/agents/ship-reviewer.md", "x")
	if l := partCrewLine(r, c); l != "Crew: unavailable (the Builder role isn't installed; the user runs `ship connect antigravity --project "+r+"`)." {
		t.Fatalf("reviewer only: %q", l)
	}
	// Opted in by 0.3.0: available, with the cost.
	r = crewRepoWithRole(t)
	if l := partCrewLine(r, c); l != "Crew: the tasks come from the plan; 2+ independent ones writing 4+ files (up to 2 Builders at once, each a separate model run)." {
		t.Fatalf("available: %q", l)
	}
	c.Team.Parallel = "off"
	if l := partCrewLine(r, c); !strings.HasPrefix(l, "Crew: off (team.parallel is off)") {
		t.Fatalf("off: %q", l)
	}
}

// Raising max_builders to 3 before a part starts doesn't start its crew until the owner
// approves the charter.
func TestCrewMaxBuildersNeedsApproval(t *testing.T) {
	t.Parallel()
	repo := crewRepoWithRole(t)
	write(t, repo, "e.txt", "old\n")
	write(t, repo, "f.txt", "old\n")
	crit := append(crewCriteria(), Criterion{ID: "AC3", Expect: "e says eps", Check: "./check.sh e.txt eps", ExpectRed: true})
	tasks := append(crewTasks(), Task{ID: "t3", Title: "Eps", Criteria: []string{"AC3"}, Writes: []string{"e.txt", "f.txt"}})
	f := newCrew(t, repo, crit, tasks)
	charter := strings.Replace(read(t, repo, ".ship/charter.json"), `"team":{`, `"team":{"max_builders":3,`, 1)
	write(t, repo, ".ship/charter.json", charter)
	if run, _ := f.e.RunCriteria(ctx, f.item, "red"); !strings.Contains(run, "approve-charter") {
		t.Fatalf("runs aren't blocked: %s", run)
	}
	if r := f.next(t, NextInput{}); r.Action != "ask" || !strings.Contains(r.Ask, "approve-charter") || f.state(t).Crew != nil {
		t.Fatalf("ship_next isn't blocked: %+v", r)
	}
	if _, err := owner(f.e).Decide(ctx, f.item, "approve-charter", "", "three is fine"); err != nil {
		t.Fatal(err)
	}
	f.e = New(f.e.Home, "lead")
	quickNext(f.e)
	if _, err := f.e.Start(ctx, StartInput{Project: repo, Item: f.item, Takeover: true}); err != nil {
		t.Fatal(err)
	}
	// The part keeps the layout it started with, two at once; the next part gets three.
	if pk := invoked(t, f.next(t, NextInput{})); len(pk) != 2 {
		t.Fatalf("layout after approval: %v", pk)
	}
	l, _, err := LayoutPlan(tasks, crit, nil, policyOf(t, repo).Team.Builders())
	if err != nil || len(l.Waves) != 1 || len(l.Waves[0]) != 3 {
		t.Fatalf("three to a wave: %v %+v", err, l.Waves)
	}
}

// The handoff shows the crew and each task's state.
func TestHandoffCrewBlock(t *testing.T) {
	t.Parallel()
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	if hb := RenderHandoff(f.state(t), policyOf(t, f.repo)); !strings.Contains(hb, "Crew: planned, not started.") {
		t.Fatalf("planned:\n%s", hb)
	}
	pk := invoked(t, f.next(t, NextInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	hb := RenderHandoff(f.state(t), policyOf(t, f.repo))
	for _, want := range []string{"Crew: wave 1 of 1 running.", "- t1 Alpha: reported, attempt 1 (a.txt)", "- t2 Beta: attempt 1 open (" + pk["t2"]} {
		if !strings.Contains(hb, want) {
			t.Fatalf("handoff lacks %q:\n%s", want, hb)
		}
	}
}
