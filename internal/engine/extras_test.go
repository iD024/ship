package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/spec"
)

func decide(e *Engine, item, ref, words string) (string, error) {
	return e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: ref, Text: words})
}

// withExtras is an intake whose plan is ready for the yes, with two extras offered.
func withExtras(t *testing.T) (*Engine, string, obj) {
	t.Helper()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	part := twoParts()[0]
	item := intakeWith(t, e, repo, []obj{part})
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Extras: rawJSON(t, []obj{
		{"id": "E1", "text": "An \"Undo\" after Remove"}, {"id": "E2", "text": "A search field"}})})
	if err != nil || strings.Contains(out, "NOT RECORDED") {
		t.Fatalf("%v\n%s", err, out)
	}
	return e, item, part
}

// addExtra puts extra id in the plan, as one more accept line of part.
func addExtra(t *testing.T, e *Engine, item, id string, part obj) {
	t.Helper()
	more := obj{}
	for k, v := range part {
		more[k] = v
	}
	n := len(part["accept"].([]string)) + 1
	more["accept"] = append(append([]string{}, part["accept"].([]string)...), "Undo brings an item back")
	task := obj{}
	for k, v := range part["tasks"].([]obj)[0] {
		task[k] = v
	}
	task["criteria"] = append(append([]obj{}, task["criteria"].([]obj)...), ac("AC9", "./check.sh a.txt undo", n))
	more["tasks"] = []obj{task}
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Parts: rawJSON(t, []obj{more}),
		Extras: rawJSON(t, []obj{{"id": id, "text": "An \"Undo\" after Remove", "lines": []string{"P1:" + string(rune('0'+n))}}})})
	if err != nil || strings.Contains(out, "NOT RECORDED") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestExtrasAreOfferedAndAPlainYesLeavesThemOut(t *testing.T) {
	t.Parallel()
	e, item, _ := withExtras(t)
	ask := intakeNext(stateOf(t, e, item))
	for _, want := range []string{`1. An "Undo" after Remove 2. A search field`, "a plain yes builds without them", `ref="E1 yes"`} {
		if !strings.Contains(ask, want) {
			t.Errorf("the offer lacks %q:\n%s", want, ask)
		}
	}
	if _, err := decide(e, item, "", "yes"); err != nil {
		t.Fatal(err)
	}
	finish(t, e, item)
	st := stateOf(t, e, item)
	design, _ := os.ReadFile(filepath.Join(st.Root, st.SpecFiles.Design.Path))
	if len(st.SpecPlan.Parts[0].Accept) != 1 || !strings.Contains(string(design), "- Offered, not picked: A search field") {
		t.Fatalf("%+v\n%s", st.SpecPlan.Parts[0].Accept, design)
	}
}

func TestAPickedExtraIsPlannedWithOneAnswer(t *testing.T) {
	t.Parallel()
	e, item, part := withExtras(t)
	const words = "yes, with 1"
	// Not before it is in the plan, and nothing half recorded.
	_, err := decide(e, item, "E1 yes", words)
	if err == nil || !strings.Contains(err.Error(), "the owner picked E1") || specYes(stateOf(t, e, item)) != nil {
		t.Fatalf("%v", err)
	}
	addExtra(t, e, item, "E1", part)
	next := intakeNext(stateOf(t, e, item))
	if !strings.Contains(next, "don't ask again") || !strings.Contains(next, `ref="E1 yes"`) || strings.Contains(next, "search field") {
		t.Fatalf("asked twice: %s", next)
	}
	// Nothing the owner didn't pick gets in with their yes.
	for _, ref := range []string{"", "yes"} {
		if _, err := decide(e, item, ref, "yes"); err == nil || !strings.Contains(err.Error(), "the plan has E1") {
			t.Fatalf("ref %q: %v", ref, err)
		}
	}
	if _, err := decide(e, item, "E3 yes", words); err == nil || !strings.Contains(err.Error(), "no extra E3") {
		t.Fatalf("%v", err)
	}
	if _, err := decide(e, item, "e1 yes", words); err != nil {
		t.Fatal(err)
	}
	finish(t, e, item)
	st := stateOf(t, e, item)
	design, _ := os.ReadFile(filepath.Join(st.Root, st.SpecFiles.Design.Path))
	if !strings.Contains(string(design), "- Picked by the owner: An \"Undo\" after Remove\n- Offered, not picked: A search field") {
		t.Fatalf("%s", design)
	}
	// An edit of the plan file keeps them.
	tamper(t, st.Root, func(p *spec.Plan) { p.Constraints = append(p.Constraints, "one more") })
	if _, err := e.Start(ctx, StartInput{Project: st.Root, Spec: st.Spec}); err != nil {
		t.Fatal(err)
	}
	if st = stateOf(t, e, item); len(st.SpecPlan.Constraints) != 1 || len(st.SpecPlan.Extras) != 2 {
		t.Fatalf("%+v", st.SpecPlan)
	}
}

func TestTheReportCountsExtrasApart(t *testing.T) {
	t.Parallel()
	e, item, part := withExtras(t)
	quickNext(e)
	addExtra(t, e, item, "E1", part)
	if _, err := decide(e, item, "E1 yes", "yes, with 1"); err != nil {
		t.Fatal(err)
	}
	finish(t, e, item)
	inNewConversation(e)
	f := &conductFx{e: e, repo: stateOf(t, e, item).Root}
	f.build(t, f.next(t, NextInput{}).Invoke[0], map[string]string{"a.txt": "alpha undo\n"})
	r := f.next(t, NextInput{WaitS: 60})
	for _, want := range []string{"Proven by checks: 1 of the spec's 1 lines, and 1 of 1 for the extras.", "Undo brings an item back (extra)", "Extras the owner picked:\n- An \"Undo\" after Remove"} {
		if !strings.Contains(r.Report, want) {
			t.Errorf("lacks %q:\n%s", want, r.Report)
		}
	}
}

func TestBadExtrasAreRefusedAlone(t *testing.T) {
	t.Parallel()
	e, item, _ := withExtras(t)
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Extras: rawJSON(t, []obj{
		{"id": "E3", "text": "Fine"}, {"id": "E4", "text": "One too many"}, {"id": "X1", "text": "bad id"}, {"id": "E2", "text": "x", "lines": []string{"P1"}}, {"id": "E5", "text": "Unseen", "lines": []string{"P1:1"}}})})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"at most 3", `extra id "X1"`, `lines names "P1"`, "the owner hasn't seen it"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	if x := stateOf(t, e, item).SpecPlan.Extras; len(x) != 3 || x[1].Text != "A search field" {
		t.Fatalf("%+v", x)
	}
}

// The design may not take one of the page rules away, and the Builder is told so.
func TestPageRulesStandAboveTheDesign(t *testing.T) {
	t.Parallel()
	ui, plan := string(assets.UIBrief), string(assets.PlanSteps)
	for text, in := range map[string]string{"count as criteria: only the spec or the owner": ui, "fixes the words": ui, "marks the field that is wrong": ui, "`extras`": plan} {
		if !strings.Contains(in, text) {
			t.Errorf("%q is missing", text)
		}
	}
}

func TestTheOwnersLookIsRecorded(t *testing.T) {
	t.Parallel()
	parts := twoParts()[:1]
	parts[0]["accept"] = []string{"Items can be added", "The page looks tidy"}
	parts[0]["tasks"] = []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./check.sh a.txt alpha", 1, 2))}
	f := newConduct(t, parallelCharter, true, parts)
	r := f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	if _, err := decide(f.e, item, "looks-good", "looks good"); err == nil {
		t.Fatal("judged before it was built")
	}
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	r = f.next(t, NextInput{WaitS: 60})
	if r.Action != "done" || !strings.Contains(r.Report, "Needs your eyes") || !strings.Contains(r.Report, "Proven by checks: 1 of the spec's 2 lines.") ||
		!strings.Contains(r.Next, "one question") || !strings.Contains(r.Next, chatCall(item, "commit")+`, then the same with ref="looks-good"`) {
		t.Fatalf("%+v", r)
	}
	if _, err := decide(f.e, item, "looks-good", "looks good"); err != nil {
		t.Fatal(err)
	}
	r = f.next(t, NextInput{})
	if strings.Contains(strings.ToLower(r.Report), "needs your eyes") || !strings.Contains(r.Report, `The owner looked at these and said "looks good"`) || strings.Contains(r.Next, "looks-good") || !strings.Contains(r.Next, chatCall(item, "commit")) {
		t.Fatalf("%+v", r)
	}
}
