package spec

import "testing"

func TestM36InterfaceOwners(t *testing.T) {
	o, _ := Parse([]byte("# A\nx\n"))
	mk := func(id string, prod, cons []string, deps ...string) Task {
		k := task(id)
		k.Produces, k.Consumes, k.DependsOn = prod, cons, deps
		return k
	}
	// Owned and earlier: fine.
	problems(t, partWith(mk("T1", []string{"Cart"}, nil), mk("T2", nil, []string{"Cart"}, "T1")), o, true, "")
	// Transitive dependency counts.
	problems(t, partWith(mk("T1", []string{"Cart"}, nil), mk("T2", nil, nil, "T1"), mk("T3", nil, []string{"Cart"}, "T2")), o, true, "")
	// Nobody produces it.
	problems(t, partWith(mk("T1", nil, []string{"Cart"})), o, true, `task T1 consumes "Cart", which no task produces`)
	// Produced by a task that does not run before.
	problems(t, partWith(mk("T1", []string{"Cart"}, nil), mk("T2", nil, []string{"Cart"})), o, true, "does not run before")
	// Produced twice, anywhere in the plan.
	a, b := part("P1"), part("P2")
	a.Tasks = []Task{mk("T1", []string{"Cart"}, nil)}
	b.Tasks = []Task{mk("T9", []string{"Cart"}, nil)}
	problems(t, Plan{Parts: []Part{a, b}}, o, true, `"Cart" is produced by two tasks, P1/T1 and P2/T9`)
	// A producer in a part this one depends on counts; an unrelated part does not.
	c := part("P2", "P1")
	c.Tasks = []Task{mk("T2", nil, []string{"Cart"})}
	problems(t, Plan{Parts: []Part{{ID: "P1", Title: "t", Goal: "g", Sections: []string{"S1"}, Tasks: []Task{mk("T1", []string{"Cart"}, nil)}}, c}}, o, true, "")
	c.DependsOn = nil
	problems(t, Plan{Parts: []Part{{ID: "P1", Title: "t", Goal: "g", Sections: []string{"S1"}, Tasks: []Task{mk("T1", []string{"Cart"}, nil)}}, c}}, o, true, "does not run before")
	// Only the final plan is held to it.
	problems(t, partWith(mk("T1", nil, []string{"Cart"})), o, false, "")
}

func TestM36GapsSetupManual(t *testing.T) {
	o, _ := Parse([]byte("# A\nx\n"))
	g := Gap{ID: "G1", Kind: "state", Text: "empty cart", Recommended: "show a hint", ChangesBuild: true}
	pl := partWith(task("T1"))
	pl.Gaps = []Gap{g}
	problems(t, pl, o, true, "")
	for _, c := range []struct {
		mut  func(*Gap)
		want string
	}{
		{func(g *Gap) { g.Kind = "weird" }, "kind must be one of"},
		{func(g *Gap) { g.ID = "X1" }, "gap id"},
		{func(g *Gap) { g.Recommended = "" }, "changes_build needs"},
		{func(g *Gap) { g.Text = "" }, "text must be"},
	} {
		x := g
		c.mut(&x)
		pl.Gaps = []Gap{x}
		problems(t, pl, o, false, c.want)
	}
	pl.Gaps = nil
	for i := 0; i < 31; i++ {
		pl.Gaps = append(pl.Gaps, Gap{ID: "G1", Kind: "other", Text: "x"})
	}
	problems(t, pl, o, false, "at most 30")

	// Merge: a re-recorded gap replaces, others stay.
	m := Merge(Plan{Gaps: []Gap{g, {ID: "G2", Kind: "data", Text: "b"}}}, Plan{Gaps: []Gap{{ID: "G1", Kind: "data", Text: "new"}}})
	if len(m.Gaps) != 2 || m.Gaps[0].Text != "new" {
		t.Fatalf("gaps: %+v", m.Gaps)
	}

	// Setup shape.
	sp := partWith(task("T1"))
	sp.Parts[0].Setup = []SetupCmd{{Command: ""}}
	problems(t, sp, o, false, "setup: each command")
	sp.Parts[0].Setup = nil
	sp.Parts[0].Tasks[0].Pre = []SetupCmd{{Command: "x", TimeoutS: -1}}
	problems(t, sp, o, false, "task T1: pre")

	// Manual lines are exempt from criterion coverage, numbered across the parts.
	a, b := part("P1"), part("P2")
	a.Accept, b.Accept = []string{"one"}, []string{"two", "three"}
	a.Tasks, b.Tasks = []Task{task("T1", 1)}, []Task{task("T2", 1)}
	mp := Plan{Parts: []Part{a, b}}
	problems(t, mp, o, true, "accept line 2")
	mp.Manual = []int{3}
	problems(t, mp, o, true, "")
	mp.Manual = []int{4}
	problems(t, mp, o, true, "manual: line 4")
}
