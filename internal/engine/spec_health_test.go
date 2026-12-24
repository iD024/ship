package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/spec"
)

func TestM36LineCheckWordLists(t *testing.T) {
	t.Parallel()
	for _, l := range []string{"When the user taps add the cart shows the item", "If the card is declined the page displays an error", "Given an empty cart checkout is rejected, it returns 400"} {
		if !lineTrigger.MatchString(l) || !lineResult.MatchString(l) {
			t.Errorf("%q should have a trigger and a result", l)
		}
	}
	for _, l := range []string{"Items can be added", "The cart shows items", "When the user taps add"} {
		if lineTrigger.MatchString(l) && lineResult.MatchString(l) {
			t.Errorf("%q should miss a trigger or a result", l)
		}
	}
	for _, v := range []string{"shows", "displays", "returns", "saves", "stores", "creates", "sends", "opens", "exits", "prints", "writes", "rejects", "navigates", "contains", "is", "are", "has"} {
		if !lineResult.MatchString("x " + v + " y") {
			t.Errorf("verb %q missing", v)
		}
	}
	p := spec.Plan{Parts: []spec.Part{{ID: "P1", Accept: []string{"When it runs it prints ok", "When it runs it prints ok too", "no trigger"}, Tasks: []spec.Task{{ID: "T1", Criteria: []spec.TaskCriterion{
		{ID: "A", Check: "true", Covers: []int{1}}, {ID: "B", Check: "  ", Covers: []int{2}}, {ID: "C", Check: "true", Covers: []int{3}}}}}}}}
	var got []bool
	for _, l := range acceptLines(p) {
		got = append(got, l.Testable)
	}
	if len(got) != 3 || !got[0] || got[1] || got[2] {
		t.Fatalf("testable needs trigger, result and a criterion with a check: %v", got)
	}
}

// intakeWith records parts (with tasks) on a fresh intake of the no-marker shop spec.
func intakeWith(t *testing.T, e *Engine, repo string, parts []obj) string {
	t.Helper()
	item, _ := specIntake(t, e, repo)
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, parts), Context: []string{"S2"}}); err != nil {
		t.Fatal(err)
	}
	return item
}

func finishPlanText(t *testing.T, e *Engine, item string) string {
	t.Helper()
	designAndYes(t, e, item)
	r, handoff, err := e.Finish(ctx, FinishInput{Item: item, Summary: "planned"})
	if err != nil || r.Status != StAnswered {
		t.Fatalf("finish: %v %+v", err, r)
	}
	return RenderFinish(r, handoff)
}

func gapJSON(t *testing.T, gs ...spec.Gap) json.RawMessage { return rawJSON(t, gs) }

func TestM36GapsBecomeQuestionsOrAssumptions(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	item := intakeWith(t, e, repo, []obj{crewPart()})
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "gap", Gaps: gapJSON(t,
		spec.Gap{ID: "G1", Line: 1, Kind: "error_path", Text: "What if the cart is full?", Recommended: "refuse the 11th item", ChangesBuild: true},
		spec.Gap{ID: "G2", Line: 2, Kind: "state", Text: "Empty cart", Recommended: "show a hint", ChangesBuild: false})})
	if err != nil || !strings.Contains(out, "Gaps now: 2 (1 asked, 1 assumed)") {
		t.Fatalf("record gaps: %v\n%s", err, out)
	}
	st := stateOf(t, e, item)
	q := st.SpecPlan.Question("Q901")
	if q == nil || q.Assume != "refuse the 11th item" || q.Line != 0 || q.Text != "L1: What if the cart is full?" || st.SpecPlan.Question("Q902") != nil {
		t.Fatalf("G1 is question Q901 with an assumption, G2 is none: %+v", st.SpecPlan.Questions)
	}
	if open := openQuestions(st); len(open) != 1 || open[0] != "Q901" {
		t.Fatalf("the gap question joins the batch: %v", open)
	}
	// A re-recorded gap replaces: G1 no longer changes the build, so its question goes.
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "gap", Gaps: gapJSON(t, spec.Gap{ID: "G1", Kind: "error_path", Text: "Full cart", Recommended: "refuse", ChangesBuild: false})}); err != nil {
		t.Fatal(err)
	}
	if st = stateOf(t, e, item); len(st.SpecPlan.Gaps) != 2 || st.SpecPlan.Question("Q901") != nil {
		t.Fatalf("replaced: %+v %+v", st.SpecPlan.Gaps, st.SpecPlan.Questions)
	}
	if out, err := e.Record(ctx, RecordInput{Item: item, Kind: "gap", Gaps: gapJSON(t, spec.Gap{ID: "G3", Kind: "nope", Text: "x"})}); err != nil || !strings.Contains(out, `recorded as "other"`) {
		t.Fatalf("bad kind is mapped with a note: %v %s", err, out)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "gap", Gaps: gapJSON(t, spec.Gap{ID: "G3", Kind: "other", Text: ""})}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "gap"}); err == nil || !strings.Contains(err.Error(), `{"gaps":[`) {
		t.Fatalf("no gaps: %v", err)
	}
	finishPlanText(t, e, item)

	// The assumptions reach the design file, the part briefing and the task packet.
	data, _ := os.ReadFile(filepath.Join(repo, "docs/ship/shop-design.md"))
	if !strings.Contains(string(data), "## Assumed by SHIP\n- G1: Full cart -> refuse\n- G2 (line 2): Empty cart -> show a hint\n") {
		t.Fatalf("design file:\n%s", data)
	}
	part, briefing := startPartItem(t, e, repo)
	if !strings.Contains(briefing, "Assumed by SHIP G2 (line 2): Empty cart -> show a hint") {
		t.Fatalf("briefing:\n%s", briefing)
	}
	h, _ := e.open(part, false, false)
	if c, _, _ := h.packetSpecContext(Task{ID: "T1"}); !strings.Contains(strings.Join(c, "\n"), "Assumed by SHIP: G2 (line 2): Empty cart -> show a hint") {
		t.Fatalf("packet constraints: %v", c)
	}
}

func TestM36GapFromFileMatchesInline(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	item := intakeWith(t, e, repo, []obj{crewPart()})
	writeJSON(t, repo, ".ship/intake/gap.json", obj{"gaps": []spec.Gap{{ID: "G1", Line: 1, Kind: "data", Text: "Where is the cart stored?", Recommended: "memory", ChangesBuild: true}}})
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "gap", File: ".ship/intake/gap.json"}); err != nil {
		t.Fatalf("gap from file: %v", err)
	}
	if q := stateOf(t, e, item).SpecPlan.Question("Q901"); q == nil || q.Assume != "memory" {
		t.Fatalf("question: %+v", q)
	}
	write(t, repo, ".ship/intake/bad.json", `{"gaps": [`)
	_, err := e.Record(ctx, RecordInput{Item: item, Kind: "gap", File: ".ship/intake/bad.json"})
	if err == nil || !strings.Contains(err.Error(), `"changes_build"`) {
		t.Fatalf("malformed file shows a gap example: %v", err)
	}
}

func TestM36HealthLineAndRewrites(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	p := crewPart()
	p["accept"] = []string{"When the user adds an item the cart shows it", "Items can be listed"}
	item := intakeWith(t, e, repo, []obj{p})
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "gap", Gaps: gapJSON(t,
		spec.Gap{ID: "G1", Kind: "other", Line: 2, Text: "vague", Recommended: "When the user lists items, the page shows them in order", ChangesBuild: false},
		spec.Gap{ID: "G2", Kind: "data", Text: "storage", Recommended: "memory", ChangesBuild: true},
		spec.Gap{ID: "G3", Kind: "platform", Text: "versions", Recommended: "latest", ChangesBuild: false})}); err != nil {
		t.Fatal(err)
	}
	out := finishPlanText(t, e, item)
	want := "Spec health: 1 of 2 lines testable · 3 gaps (1 asked, 2 assumed) · preset none"
	if !strings.Contains(out, want) {
		t.Fatalf("want %q in:\n%s", want, out)
	}
	if !strings.Contains(out, `L2 "Items can be listed": not testable as written; suggested rewrite: When the user lists items, the page shows them in order`) {
		t.Fatalf("rewrite shown next to the line:\n%s", out)
	}
	if got := healthLine(spec.Plan{Preset: "flutter-app", Parts: []spec.Part{{Accept: []string{"x"}}}}); got != "Spec health: 0 of 1 lines testable · 0 gaps (0 asked, 0 assumed) · preset flutter-app (4 floor checks)" {
		t.Fatal(got)
	}
}

func TestM36ManualLinesNeedNoCriterion(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	p := crewPart()
	p["accept"] = []string{"Items can be added", "The logo looks friendly"}
	tasks := p["tasks"].([]obj)
	tasks[1]["criteria"] = []obj{ac("AC2", "./check.sh b.txt beta")}
	item := intakeWith(t, e, repo, []obj{p})
	designAndYes(t, e, item)
	if r, _, _ := e.Finish(ctx, FinishInput{Item: item}); r.Status == StAnswered || !strings.Contains(strings.Join(r.Missing, "\n"), "accept line 2") {
		t.Fatalf("uncovered line refuses: %+v", r)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", Manual: []int{2}}); err != nil {
		t.Fatal(err)
	}
	finishPlanText(t, e, item)
	if got := manualLines(stateOf(t, e, item).SpecPlan); len(got) != 1 || got[0] != "P1 #2: The logo looks friendly" {
		t.Fatalf("manual lines for the report: %v", got)
	}
}

func TestM36PresetDetection(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{"flutter-app": "flutter-app", "web-app": "web-app", "api": "api", "cli": "cli", "generic": "generic"} {
		if got := DetectPreset(filepath.Join("testdata", "presets", name)); got.Name != want {
			t.Errorf("%s detected as %q", name, got.Name)
		}
	}
	web := filepath.Join("testdata", "presets", "web-app")
	var cmds []string
	for _, c := range presetChecks(web, DetectPreset(web)) {
		cmds = append(cmds, c.Command)
	}
	if strings.Join(cmds, ",") != "npm run lint,npm run test" {
		t.Fatalf("web-app proposes only the scripts that exist: %v", cmds)
	}
	for _, p := range allPresets() {
		if n := len(presetText(p)); n > 800 {
			t.Errorf("preset %s text is %d bytes", p.Name, n)
		}
		if p.SpecialistChecks == nil || len(p.SpecialistChecks) != 0 {
			t.Errorf("preset %s: specialist_checks must be []", p.Name)
		}
	}
	if len(allPresets()) != 5 {
		t.Fatalf("%d presets", len(allPresets()))
	}
	if _, err := resolvePreset("x", "bogus"); err == nil {
		t.Fatal("an unknown charter preset is refused")
	}
	if p, _ := resolvePreset("testdata/presets/api", "none"); p.Name != "none" {
		t.Fatal("none turns it off")
	}
	if p, _ := resolvePreset("testdata/presets/api", "cli"); p.Name != "cli" {
		t.Fatal("a name forces it")
	}
}

func TestM36PresetFloorCoverageAndSkip(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, `{"schema":"ship.charter/1","done_checks":[]}`, false)
	write(t, repo, "pubspec.yaml", "name: a\nflutter:\n  uses-material-design: true\n")
	sh(t, repo, "git add -A && git commit -qm flutter")
	e := newEngine(t, t.TempDir())
	p := crewPart()
	item := intakeWith(t, e, repo, []obj{p})
	st := stateOf(t, e, item)
	if st.SpecPlan.Preset != "flutter-app" || len(st.SpecPlan.DoneChecks) != 2 || st.SpecPlan.DoneChecks[0].Command != "flutter analyze" {
		t.Fatalf("preset chosen and its done checks proposed: %+v", st.SpecPlan)
	}
	if !strings.Contains(intakeText(st), "preset floor items not covered") || !strings.Contains(intakeText(st), "F-tap") {
		t.Fatalf("checklist:\n%s", intakeText(st))
	}
	if n := strings.Count(gapChecklist(st.SpecPlan), "\n"); n > 6 {
		t.Fatalf("checklist is %d lines", n+1)
	}
	if !strings.Contains(intakeText(st), "Preset flutter-app. Floor") {
		t.Fatalf("the intake shows the preset floor:\n%s", intakeText(st))
	}
	designAndYes(t, e, item)
	r, _, _ := e.Finish(ctx, FinishInput{Item: item})
	if r.Status == StAnswered || !strings.Contains(strings.Join(r.Missing, "\n"), "floor F-tap (") {
		t.Fatalf("an uncovered floor id refuses: %+v", r)
	}
	// The owner skips F-boot, F-tap and F-text; F-states is covered by a criterion.
	tasks := p["tasks"].([]obj)
	tasks[0]["criteria"].([]obj)[0]["floor"] = []string{"F-states"}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, []obj{p})}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"F-boot", "F-tap", "F-text"} {
		if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: id, Text: "Skip it, no tap rules"}); err != nil {
			t.Fatalf("skip %s: %v", id, err)
		}
	}
	yes(t, e, item)
	r, handoff, err := e.Finish(ctx, FinishInput{Item: item})
	if err != nil || r.Status != StAnswered {
		t.Fatalf("covered or skipped floor passes: %v %+v", err, r)
	}
	if out := RenderFinish(r, handoff); !strings.Contains(out, "F-states (every screen") || !strings.Contains(out, "): P1/T1") || !strings.Contains(out, "F-tap (tap targets pass androidTapTargetGuideline in a widget test): skipped by owner") {
		t.Fatalf("summary lists the floor with owners:\n%s", out)
	}
}

func TestM36JustBuildItKeepsTheFloor(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, `{"schema":"ship.charter/1","done_checks":[]}`, false)
	write(t, repo, "pubspec.yaml", "name: a\nflutter:\n  uses-material-design: true\n")
	e := newEngine(t, t.TempDir())
	item := intakeWith(t, e, repo, []obj{crewPart()})
	designAndYes(t, e, item) // "yes, build it" is a decision with no ref
	if r, _, _ := e.Finish(ctx, FinishInput{Item: item}); r.Status == StAnswered {
		t.Fatalf("the one yes waives no floor item: %+v", r)
	}
	if probs := floorProblems(spec.Plan{Preset: "flutter-app"}, []Note{{Kind: "decision", Source: "lead", Ref: "F-tap", Text: "skip"}}); len(probs) != 4 {
		t.Fatalf("only the owner's words waive a floor id: %v", probs)
	}
}

// The agent can send a part again, and take every mark back with an empty list.
func TestManualMarksFollowAResentPartAndCanBeCleared(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	first := spec.Part{ID: "P1", Title: "One", Goal: "g", Sections: []string{"S2"}, Accept: []string{"it runs"}}
	second := spec.Part{ID: "P2", Title: "Two", Goal: "g", Sections: []string{"S3"}, Accept: []string{"the tone is right"}}
	rec := func(in RecordInput) {
		t.Helper()
		in.Item, in.Kind = item, "spec"
		if _, err := e.Record(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	rec(RecordInput{Parts: rawJSON(t, []spec.Part{first, second}), Manual: []int{2}})
	first.Accept = []string{"it runs", "it stops"}
	rec(RecordInput{Parts: rawJSON(t, []spec.Part{first})})
	if got := manualLines(intakeState(t, e, item).SpecPlan); len(got) != 1 || !strings.Contains(got[0], "the tone is right") {
		t.Fatalf("the mark moved to another line: %v", got)
	}
	write(t, repo, "docs/ship/clear.json", `{"manual":[]}`)
	rec(RecordInput{File: "docs/ship/clear.json"})
	if got := manualLines(intakeState(t, e, item).SpecPlan); len(got) != 0 {
		t.Fatalf("an empty list clears the marks: %v", got)
	}
}

// A refused part leaves the plan shorter than the file it came in, so the file's numbers
// would mark other lines.
func TestManualMarksWaitForARefusedPart(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	bad := spec.Part{ID: "P1", Title: "", Goal: "g", Sections: []string{"S2"}, Accept: []string{"it runs"}}
	good := spec.Part{ID: "P2", Title: "Two", Goal: "g", Sections: []string{"S3"}, Accept: []string{"it stops", "the tone is right"}}
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, []spec.Part{bad, good}), Manual: []int{3}})
	if err != nil || !strings.Contains(out, "manual: not recorded") || !strings.Contains(out, "P2 1-2; a part you add starts at 3") {
		t.Fatalf("%v\n%s", err, out)
	}
	bad.Title = "One"
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, []spec.Part{bad}), Manual: []int{2}}); err != nil {
		t.Fatal(err)
	}
	if got := manualLines(intakeState(t, e, item).SpecPlan); len(got) != 1 || !strings.Contains(got[0], "the tone is right") {
		t.Fatalf("%v", got)
	}
}
