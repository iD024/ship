package spec

import (
	"strings"
	"testing"
)

// Tasks, constraints, done checks.

func partWith(tasks ...Task) Plan {
	p := part("P1")
	p.Tasks = tasks
	return Plan{Parts: []Part{p}}
}

func TestValidateTaskFormat(t *testing.T) {
	o, _ := Parse([]byte("# A\nx\n"))
	mut := func(f func(*Task)) Plan { tk := task("T1"); f(&tk); return partWith(tk) }
	problems(t, partWith(task("T1")), o, false, "")
	problems(t, mut(func(k *Task) { k.ID = "1x" }), o, false, "task id")
	problems(t, mut(func(k *Task) { k.Title = "" }), o, false, "title")
	problems(t, mut(func(k *Task) { k.Title = strings.Repeat("x", 81) }), o, false, "title")
	problems(t, mut(func(k *Task) { k.Writes = nil }), o, false, "writes")
	problems(t, mut(func(k *Task) { k.Criteria = nil }), o, false, "criteri")
	problems(t, mut(func(k *Task) { k.Criteria[0].ID = "bad id" }), o, false, "criterion id")
	problems(t, mut(func(k *Task) { k.Criteria[0].Check = "" }), o, false, "check")
	problems(t, mut(func(k *Task) { k.Criteria[0].Expect = "" }), o, false, "expect")
	problems(t, partWith(task("T1"), task("T1")), o, false, "task T1 appears twice")
	// A criterion id is unique within the part, also across tasks.
	a, b := task("T1"), task("T2")
	b.Criteria[0].ID = a.Criteria[0].ID
	problems(t, partWith(a, b), o, false, "criterion ACT1 appears twice")
}

func TestValidateTasksFinal(t *testing.T) {
	o, _ := Parse([]byte("# A\nx\n"))
	p := part("P1")
	p.Tasks = nil
	problems(t, Plan{Parts: []Part{p}}, o, true, "part P1: needs at least one task")
	problems(t, Plan{Parts: []Part{p}}, o, false, "")
	k := task("T1")
	k.DependsOn = []string{"T9"}
	problems(t, partWith(k), o, true, "task T1 depends_on T9")
	a, b := task("T1"), task("T2")
	a.DependsOn, b.DependsOn = []string{"T2"}, []string{"T1"}
	problems(t, partWith(a, b), o, true, "task cycle: T1 -> T2 -> T1")
	withAccept := func(accept []string, tasks ...Task) Plan {
		pp := partWith(tasks...)
		pp.Parts[0].Accept = accept
		return pp
	}
	problems(t, withAccept([]string{"one", "two"}, task("T1", 1)), o, true, "accept line 2")
	problems(t, withAccept([]string{"one"}, task("T1", 1)), o, true, "")
	problems(t, withAccept([]string{"one"}, task("T1", 1, 2)), o, true, "covers 2")
	problems(t, withAccept([]string{"one"}, task("T1", 0)), o, true, "covers 0")
	problems(t, withAccept([]string{"one"}, task("T1")), o, true, "accept line 1")
}

func TestValidateConstraintsAndDoneChecks(t *testing.T) {
	o, _ := Parse([]byte("# A\nx\n"))
	with := func(f func(*Plan)) Plan { p := partWith(task("T1")); f(&p); return p }
	problems(t, with(func(p *Plan) { p.Constraints = []string{"Go 1.27", "stdlib only"} }), o, false, "")
	problems(t, with(func(p *Plan) { p.Constraints = make([]string, 21) }), o, false, "at most 20")
	problems(t, with(func(p *Plan) { p.Constraints = []string{""} }), o, false, "constraint")
	problems(t, with(func(p *Plan) { p.Constraints = []string{strings.Repeat("x", 201)} }), o, false, "constraint")
	problems(t, with(func(p *Plan) { p.DoneChecks = []DoneCheck{{Name: "test", Command: "go test ./..."}} }), o, false, "")
	problems(t, with(func(p *Plan) { p.DoneChecks = []DoneCheck{{Name: "", Command: "x"}} }), o, false, "done check")
	problems(t, with(func(p *Plan) { p.DoneChecks = []DoneCheck{{Name: "t", Command: ""}} }), o, false, "done check")
}

func TestMergeCarriesConstraintsAndDoneChecks(t *testing.T) {
	a := Plan{Parts: []Part{part("P1")}, Constraints: []string{"A"}, DoneChecks: []DoneCheck{{Name: "t", Command: "x"}}}
	m := Merge(a, Plan{Parts: []Part{part("P2")}})
	if len(m.Constraints) != 1 || len(m.DoneChecks) != 1 {
		t.Fatalf("kept when the new plan has none: %+v", m)
	}
	m = Merge(a, Plan{Constraints: []string{"B", "C"}, DoneChecks: []DoneCheck{{Name: "u", Command: "y"}}})
	if len(m.Constraints) != 2 || m.DoneChecks[0].Name != "u" {
		t.Fatalf("replaced when new is non-empty: %+v", m)
	}
}

func TestFormatShowsTaskShape(t *testing.T) {
	for _, w := range []string{`"tasks":[{"id":`, `"covers":[`, `"constraints":[`, `"done_checks":[`, `"writes":[`} {
		if !strings.Contains(Format, w) {
			t.Fatalf("Format lacks %q:\n%s", w, Format)
		}
	}
	if !strings.Contains(Format, `{"parts":[{"id":`) {
		t.Fatal("prefix kept")
	}
}
