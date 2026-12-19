package engine

import (
	"strings"
	"testing"
)

func runOfItem(t *testing.T, e *Engine, item string) *State {
	t.Helper()
	h, err := e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	return h.st
}

// The P7 blocker of the 18 Dec run: a replan opens a new run, closes the old run's
// unfinished parts as superseded, and the old run's verified parts drop out of the guard.
func TestM36NewRunSupersedesAndScopesTheGuard(t *testing.T) {
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	intake1 := planned(t, e, repo, true)
	b, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	p1 := reItem.FindString(b)
	write(t, repo, "src/p1.txt", "p1\n")
	setCriterion(t, e, p1, Criterion{ID: "AC1", Expect: "p1 exists", Check: "grep -q p1 src/p1.txt"})
	run(t, e, p1, "grep -q p1 src/p1.txt", "green", "AC1")
	if r := finish(t, e, p1); r.Status != StVerified && r.Status != StChecked {
		t.Fatalf("p1 %+v", r)
	}
	b, _ = e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	p2 := reItem.FindString(b) // started, never finished
	if got := runOfItem(t, e, p1); got.Run != intake1 {
		t.Fatalf("a part's run is its intake: %q want %q", got.Run, intake1)
	}
	write(t, repo, "src/p1.txt", "rewritten\n") // P1's check fails now
	r, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Replan: true})
	if err != nil {
		t.Fatal(err)
	}
	intake2 := reItem.FindString(r)
	if got := runOfItem(t, e, intake2); got.Run != intake2 {
		t.Fatalf("a new intake starts its own run: %q want %q", got.Run, intake2)
	}
	if st := runOfItem(t, e, p2); st.Status != StCancelled || !strings.Contains(strings.Join(noteTexts(st), " "), "superseded by run "+intake2) {
		t.Fatalf("P2 of the old run: %s %v", st.Status, noteTexts(st))
	}
	if st := runOfItem(t, e, p1); st.Status != StVerified && st.Status != StChecked {
		t.Fatalf("verified items keep their status: %s", st.Status)
	}
	parts := []obj{shopParts[0], {"id": "P4", "title": "Admin", "goal": "Admin screens", "sections": []string{"S5"}, "depends_on": []string{"P1"}}}
	recordSpec(t, e, intake2, parts, []string{"S2"}, []obj{{"id": "Q1", "text": "Max items?", "line": 8, "assume": "ten"}})
	designAndYes(t, e, intake2)
	if res, _, err := e.Finish(ctx, FinishInput{Item: intake2}); err != nil || res.Status != StAnswered {
		t.Fatalf("%v %+v", err, res)
	}
	c, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	p4 := reItem.FindString(c)
	if res := verifyPart(t, e, p4); res.Status != StVerified && res.Status != StChecked {
		t.Fatalf("P4 refused for a part of the old run: %+v", res.Missing)
	}
	if got := runOfItem(t, e, p4); got.Run != intake2 {
		t.Fatalf("P4 run %q want %q", got.Run, intake2)
	}
}

func noteTexts(st *State) []string {
	var out []string
	for _, n := range st.Notes {
		out = append(out, n.Text)
	}
	out = append(out, st.Summary)
	return out
}

// A 0.3.5 log has no spec_run: an intake is its own run and a part belongs to its intake's.
func TestM36RunOfItemsWithoutRun(t *testing.T) {
	if got := (&State{SpecRole: "intake", Item: "it_a"}).run(); got != "it_a" {
		t.Fatalf("intake: %q", got)
	}
	if got := (&State{SpecRole: "part", Item: "it_p", SpecIntake: "it_a"}).run(); got != "it_a" {
		t.Fatalf("part: %q", got)
	}
	if got := (&State{SpecRole: "part", Item: "it_p", SpecIntake: "it_a", Run: "it_r"}).run(); got != "it_r" {
		t.Fatalf("explicit: %q", got)
	}
}

// A done check that fails on the merged tree after wave 1 is reported at integration,
// before wave 2 starts.
func TestM36AfterMergeRunsDoneChecks(t *testing.T) {
	repo := crewRepoWithRole(t)
	write(t, repo, ".ship/charter.json", `{"schema":"ship.charter/1","preset":"none","done_checks":[{"name":"beta","command":"./check.sh b.txt beta"}]}`)
	sh(t, repo, "git add -A && git commit -qm charter")
	crit := append(crewCriteria(), Criterion{ID: "AC3", Expect: "c.txt says gamma", Check: "./check.sh c.txt gamma", ExpectRed: true})
	tasks := []Task{{ID: "t1", Title: "Alpha", Criteria: []string{"AC1"}, Writes: []string{"a.txt"}},
		{ID: "t3", Title: "Gamma", Criteria: []string{"AC3"}, Writes: []string{"c.txt"}},
		{ID: "t2", Title: "Beta", Criteria: []string{"AC2"}, Writes: []string{"b.txt", "d.txt"}, DependsOn: []string{"t1"}}}
	f := newCrew(t, repo, crit, tasks)
	pk := invoked(t, f.wave(t, WaveInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, pk["t3"], true, map[string]string{"c.txt": "gamma\n"})
	out := f.wave(t, WaveInput{})
	if !strings.Contains(out, "Wave 1 integrated") || !strings.Contains(out, "done check beta") || !strings.Contains(out, "fails on the merged code") {
		t.Fatalf("done check after wave 1:\n%s", out)
	}
	if i, j := strings.Index(out, "done check beta"), strings.Index(out, "Wave 2"); j >= 0 && i > j {
		t.Fatalf("reported after wave 2 started:\n%s", out)
	}
}

// Charter done checks green in this finish: earlier parts' checks are not rerun. Failing:
// they are, so the Lead sees which earlier part broke.
func TestM36RegressionRuleWithDoneChecks(t *testing.T) {
	for _, tc := range []struct {
		flag      bool
		wantRerun bool
	}{{false, false}, {true, true}} {
		repo := partsRepo(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[{"name":"d","command":"test ! -e fail.flag"}]}`, false)
		e := newEngine(t, t.TempDir())
		twoPartSpec(t, e, repo)
		p1, _ := startPartItem(t, e, repo)
		buildPart(t, e, repo, p1, [][2]string{{"a.txt", "alpha\n"}}, [][2]string{{"AC1", "./check.sh a.txt alpha"}})
		finishText(t, e, p1)
		p2, _ := startPartItem(t, e, repo)
		buildPart(t, e, repo, p2, [][2]string{{"b.txt", "beta\n"}, {"c.txt", "gamma\n"}, {"a.txt", "broken\n"}},
			[][2]string{{"AC1", "./check.sh b.txt beta"}, {"AC2", "./check.sh c.txt gamma"}})
		if tc.flag {
			write(t, repo, "fail.flag", "x\n")
		}
		_, out := finishText(t, e, p2)
		if got := strings.Contains(out, "Earlier part P1"); got != tc.wantRerun {
			t.Fatalf("done check failing=%v: rerun=%v want %v:\n%s", tc.flag, got, tc.wantRerun, out)
		}
	}
}
