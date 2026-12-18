package spec

import (
	"strings"
	"testing"
)

const sample = `Intro text before any heading.

# Title
overview

## Payments
pay text
### Refunds
refund text
## Orders
order text
` + "```" + `
# not a heading
TODO inside a fence
` + "```" + `
~~~md
## also not a heading
~~~
Setext heading
==============
tail TBD here
`

func TestParseSectionsAndRanges(t *testing.T) {
	o, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range o.Sections {
		got = append(got, s.ID+"|"+s.Path+"|"+itoa3(s.Start, s.End))
	}
	want := []string{
		"S0|(preamble)|1-2",
		"S1|Title|3-21",
		"S2|Title > Payments|6-9",
		"S3|Title > Payments > Refunds|8-9",
		"S4|Title > Orders|10-21",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sections:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if o.Lines != 21 || len(o.SHA) != 64 {
		t.Fatalf("lines %d sha %q", o.Lines, o.SHA)
	}
	// A section's hash covers its own lines only: Payments stops at the Refunds heading.
	p, r := o.Find("S2"), o.Find("S3")
	if p.Hash == r.Hash || len(p.Hash) != 16 {
		t.Fatalf("hashes %q %q", p.Hash, r.Hash)
	}
}

func itoa3(a, b int) string {
	return strings.TrimSpace(strings.Join([]string{pad(a), pad(b)}, "-"))
}
func pad(n int) string {
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

func TestParseMarkersIgnoreFences(t *testing.T) {
	o, _ := Parse([]byte(sample))
	if len(o.Markers) != 1 || o.Markers[0].Line != 21 || !strings.Contains(o.Markers[0].Text, "tail TBD") {
		t.Fatalf("markers: %+v", o.Markers)
	}
	all := "a [NEEDS CLARIFICATION: x]\nb TBD\nc TODO\nd ???\ne (?)\nf TBDX\n"
	o, _ = Parse([]byte(all))
	if len(o.Markers) != 5 {
		t.Fatalf("want 5 markers (TBDX is not one): %+v", o.Markers)
	}
	long := "# H\n" + "TODO " + strings.Repeat("x", 300) + "\n"
	o, _ = Parse([]byte(long))
	if len([]rune(o.Markers[0].Text)) != 120 {
		t.Fatalf("marker text is clipped to 120: %d", len(o.Markers[0].Text))
	}
}

func TestParseFenceLengthAndCRLF(t *testing.T) {
	doc := "# A\r\n````\r\n```\r\n# inner\r\n````\r\n## B\r\n"
	o, _ := Parse([]byte(doc))
	if len(o.Sections) != 2 || o.Sections[1].Title != "B" || o.Sections[1].Start != 6 {
		t.Fatalf("a longer fence is closed only by an equal or longer one: %+v", o.Sections)
	}
	lf, _ := Parse([]byte(strings.ReplaceAll(doc, "\r\n", "\n")))
	if lf.Sections[0].Hash != o.Sections[0].Hash || lf.Lines != o.Lines {
		t.Fatalf("CRLF and LF agree: %+v vs %+v", o.Sections[0], lf.Sections[0])
	}
}

func TestParseNoPreambleAndClosingHashes(t *testing.T) {
	o, _ := Parse([]byte("\n\n# Top ##\ntext\n#NoSpace\n####### seven\n"))
	if len(o.Sections) != 1 || o.Sections[0].ID != "S1" || o.Sections[0].Title != "Top" {
		t.Fatalf("%+v", o.Sections)
	}
	if o, _ := Parse(nil); len(o.Sections) != 0 || o.Lines != 0 {
		t.Fatalf("empty: %+v", o)
	}
}

func TestHashIgnoresTrailingWhitespace(t *testing.T) {
	a, _ := Parse([]byte("# A\nx\n"))
	b, _ := Parse([]byte("# A  \nx \t\n"))
	if a.Sections[0].Hash != b.Sections[0].Hash {
		t.Fatal("trailing whitespace changes nothing")
	}
}

func TestDrift(t *testing.T) {
	old, _ := Parse([]byte("# A\none\n## B\ntwo\n## C\nthree\n"))
	now, _ := Parse([]byte("# A\none\n## B\nTWO\n## D\nnew\n"))
	d := Drift(old, now)
	if d["S2"] != "changed" || d["S3"] != "removed" || len(d) != 2 {
		t.Fatalf("drift: %v", d)
	}
	if len(Drift(old, old)) != 0 {
		t.Fatal("same file, no drift")
	}
}

func part(id string, deps ...string) Part {
	return Part{ID: id, Title: "t " + id, Goal: "g", Sections: []string{"S1"}, DependsOn: deps, Tasks: []Task{task("T1")}}
}

// task is a minimal valid task with one criterion covering the given accept lines.
func task(id string, covers ...int) Task {
	return Task{ID: id, Title: "do " + id, Writes: []string{"src/" + id + ".go"},
		Criteria: []TaskCriterion{{ID: "AC" + id, Expect: "works", Check: "true", Covers: covers}}}
}

func TestMergeUpsertsAndKeepsOrder(t *testing.T) {
	a := Plan{Parts: []Part{part("P1"), part("P2")}, Context: []string{"S1"}, Questions: []Question{{ID: "Q1", Text: "x"}}}
	p2 := part("P2")
	p2.Title = "new"
	b := Plan{Parts: []Part{p2, part("P3")}, Questions: []Question{{ID: "Q1", Text: "y"}, {ID: "Q2", Text: "z"}}}
	m := Merge(a, b)
	if len(m.Parts) != 3 || m.Parts[1].Title != "new" || m.Parts[2].ID != "P3" || m.Parts[0].Risk != "routine" {
		t.Fatalf("parts: %+v", m.Parts)
	}
	if len(m.Questions) != 2 || m.Questions[0].Text != "y" || len(m.Context) != 1 {
		t.Fatalf("questions/context: %+v", m)
	}
	if got := Merge(a, Plan{Context: []string{"S2"}}).Context; len(got) != 1 || got[0] != "S2" {
		t.Fatalf("context replaced when new is non-empty: %v", got)
	}
}

func problems(t *testing.T, p Plan, o Outline, final bool, want string) {
	t.Helper()
	got := strings.Join(Validate(p, o, final), "\n")
	if want == "" && got != "" || want != "" && !strings.Contains(got, want) {
		t.Fatalf("want %q in problems:\n%s", want, got)
	}
}

func TestValidateFormat(t *testing.T) {
	o, _ := Parse([]byte("# A\nx\n"))
	ok := Plan{Parts: []Part{part("P1")}}
	problems(t, ok, o, true, "")
	bad := func(mut func(*Part)) Plan { p := part("P1"); mut(&p); return Plan{Parts: []Part{p}} }
	problems(t, bad(func(p *Part) { p.ID = "X1" }), o, false, "part id")
	problems(t, bad(func(p *Part) { p.Title = "" }), o, false, "title")
	problems(t, bad(func(p *Part) { p.Title = strings.Repeat("x", 81) }), o, false, "title")
	problems(t, bad(func(p *Part) { p.Goal = strings.Repeat("x", 401) }), o, false, "goal")
	problems(t, bad(func(p *Part) { p.Sections = nil }), o, false, "sections")
	problems(t, bad(func(p *Part) { p.Sections = []string{"two"} }), o, false, "not an id")
	problems(t, bad(func(p *Part) { p.Accept = make([]string, 13) }), o, false, "at most 12")
	problems(t, bad(func(p *Part) { p.Accept = []string{strings.Repeat("x", 301)} }), o, false, "accept line")
	problems(t, bad(func(p *Part) { p.Risk = "huge" }), o, false, "risk")
	problems(t, bad(func(p *Part) { p.DependsOn = []string{"nope"} }), o, false, "depends_on")
	problems(t, Plan{Parts: []Part{part("P1"), part("P1")}}, o, false, "twice")
	problems(t, Plan{Questions: []Question{{ID: "Q1", Text: ""}}}, o, false, "text")
	problems(t, Plan{Questions: []Question{{ID: "Z", Text: "x"}}}, o, false, "question id")
	problems(t, Plan{Questions: []Question{{ID: "Q1", Text: "x", Assume: strings.Repeat("x", 301)}}}, o, false, "assume")
	problems(t, Plan{Questions: []Question{{ID: "Q1", Text: "x", Blocks: []string{"q"}}}}, o, false, "blocks")
	problems(t, Plan{Context: []string{"zzz"}}, o, false, "context")
	// Not final: unknown sections and missing parts are fine until the end.
	problems(t, Plan{Parts: []Part{{ID: "P1", Title: "t", Goal: "g", Sections: []string{"S9"}}}}, o, false, "")
}

func TestValidateFinal(t *testing.T) {
	o, _ := Parse([]byte("# A\nx\n## B\nTBD later\n"))
	problems(t, Plan{}, o, true, "no parts")
	p := Plan{Parts: []Part{{ID: "P1", Title: "t", Goal: "g", Sections: []string{"S9"}, DependsOn: []string{"P7"}}}}
	problems(t, p, o, true, "section S9 is not in the spec outline")
	problems(t, p, o, true, "P7, which is not a part")
	problems(t, Plan{Parts: []Part{part("P1")}, Questions: []Question{{ID: "Q1", Text: "x", Blocks: []string{"P4"}}}}, o, true, "P4, which is not a part")
	problems(t, Plan{Parts: []Part{part("P1")}, Context: []string{"S8"}}, o, true, "context section S8")
	problems(t, Plan{Parts: []Part{part("P1")}}, o, true, "line 4 has an open marker")
	covered := Plan{Parts: []Part{part("P1")}, Questions: []Question{{ID: "Q1", Text: "x", Line: 4}}}
	problems(t, covered, o, true, "")
	cyc := Plan{Parts: []Part{part("P1", "P2"), part("P2", "P3"), part("P3", "P1")}, Questions: covered.Questions}
	problems(t, cyc, o, true, "P1 -> P2 -> P3 -> P1")
	problems(t, Plan{Parts: []Part{part("P1", "P1")}, Questions: covered.Questions}, o, true, "P1 -> P1")
	var many Plan
	for i := 1; i <= 41; i++ {
		many.Parts = append(many.Parts, part("P"+pad(i)))
	}
	many.Questions = covered.Questions
	problems(t, many, o, true, "too many")
}

func TestValidateContextShare(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Big\n")
	for i := 0; i < 50; i++ {
		b.WriteString("line\n")
	}
	b.WriteString("# Small\n")
	for i := 0; i < 49; i++ {
		b.WriteString("line\n")
	}
	o, _ := Parse([]byte(b.String()))
	if o.Lines <= 80 {
		t.Fatalf("fixture is %d lines", o.Lines)
	}
	p := Plan{Parts: []Part{part("P1")}, Context: []string{"S1"}}
	problems(t, p, o, true, "context sections cover")
	p.Context = []string{"S2"}
	problems(t, p, o, true, "context sections cover") // S2 is 50 lines of 101: also over
	short, _ := Parse([]byte("# A\nx\n"))
	problems(t, Plan{Parts: []Part{part("P1")}, Context: []string{"S1"}}, short, true, "") // short spec: no cap
}

func state(m map[string]string) func(string) PartState {
	return func(id string) PartState {
		s, ok := m[id]
		if !ok {
			return PartState{}
		}
		return PartState{Item: "it_" + id, Status: s}
	}
}

func never(string) bool { return false }

func TestReadyByDependencyStatus(t *testing.T) {
	p := Plan{Parts: []Part{part("P1"), part("P2", "P1"), part("P3", "P2")}}
	cases := []struct {
		name   string
		st     map[string]string
		next   string
		blocks map[string]string
	}{
		{"nothing started", nil, "P1", map[string]string{"P2": "P1", "P3": "P2"}},
		{"open item is resumed", map[string]string{"P1": "active"}, "P1", map[string]string{"P2": "P1", "P3": "P2"}},
		{"verified", map[string]string{"P1": "verified"}, "P2", map[string]string{"P3": "P2"}},
		{"checked", map[string]string{"P1": "checked"}, "P2", nil},
		{"reviewed", map[string]string{"P1": "reviewed"}, "P2", nil},
		{"exception", map[string]string{"P1": "closed_with_exception"}, "P2", nil},
		{"ready for review counts as done", map[string]string{"P1": "ready_for_review"}, "P2", nil},
		{"cancelled stops dependents", map[string]string{"P1": "cancelled"}, "", map[string]string{"P2": "P1 cancelled", "P3": "P2"}},
		{"blocked dependency stops dependents; it is resumed", map[string]string{"P1": "blocked"}, "P1", map[string]string{"P2": "P1 blocked", "P3": "P2"}},
		{"all done", map[string]string{"P1": "verified", "P2": "verified", "P3": "verified"}, "", nil},
	}
	for _, c := range cases {
		next, blocked := Ready(p, state(c.st), never)
		if next != c.next {
			t.Errorf("%s: next %q, want %q", c.name, next, c.next)
		}
		for id, want := range c.blocks {
			if got := strings.Join(blocked[id], ","); !strings.HasPrefix(got, want) {
				t.Errorf("%s: %s blocked by %q, want %q", c.name, id, got, want)
			}
		}
	}
}

func TestReadySkipsQuestionBlockedParts(t *testing.T) {
	p := Plan{
		Parts:     []Part{part("P1"), part("P2"), part("P3")},
		Questions: []Question{{ID: "Q1", Text: "x", Blocks: []string{"P1"}}, {ID: "Q2", Text: "y", Assume: "use A", Blocks: []string{"P2"}}},
	}
	next, blocked := Ready(p, state(nil), never)
	if next != "P2" || strings.Join(blocked["P1"], ",") != "Q1" || len(blocked["P2"]) != 0 {
		t.Fatalf("an assumption decides Q2; Q1 blocks P1: next %q blocked %v", next, blocked)
	}
	next, _ = Ready(p, state(nil), func(q string) bool { return q == "Q1" })
	if next != "P1" {
		t.Fatalf("answered Q1 unblocks P1: %q", next)
	}
	if got := Unanswered(p, "P1", never); len(got) != 1 || got[0] != "Q1" {
		t.Fatalf("unanswered: %v", got)
	}
}

func TestParseStripsBOMAfterSHA(t *testing.T) {
	plain, _ := Parse([]byte("# Title\nbody\n"))
	bom, err := Parse([]byte("\ufeff# Title\nbody\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(bom.Sections) != 1 || bom.Sections[0].ID != "S1" || bom.Sections[0].Title != "Title" {
		t.Fatalf("BOM heading must be S1: %+v", bom.Sections)
	}
	if bom.SHA == plain.SHA {
		t.Fatal("sha covers the raw bytes, BOM included")
	}
}

func TestUnclosedFenceWarnsWithoutNeedingAQuestion(t *testing.T) {
	o, _ := Parse([]byte("# A\ntext\n```\ncode\n## Hidden\nTODO later\n"))
	if len(o.Warnings) != 1 || o.Warnings[0].Line != 3 || !strings.Contains(o.Warnings[0].Text, "unclosed code fence") {
		t.Fatalf("warnings: %+v", o.Warnings)
	}
	if len(o.Markers) != 0 {
		t.Fatalf("a warning is not a marker: %+v", o.Markers)
	}
	plan := Plan{Parts: []Part{{ID: "P1", Title: "t", Goal: "g", Sections: []string{"S1"}, Risk: "routine"}}}
	for _, p := range Validate(plan, o, true) {
		if strings.Contains(p, "marker") || strings.Contains(p, "fence") {
			t.Fatalf("warning must not demand a question: %s", p)
		}
	}
}
