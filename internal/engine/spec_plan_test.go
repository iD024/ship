package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
)

// The intake brainstorms, records a design and a plan with tasks, asks
// for one yes, and the engine writes the design and plan files.

const testDesign = "# Design\n\n## Stack\nGo, stdlib only.\n\n## Data model\nA cart is a list of items.\n"

// withTasks gives every part that has no tasks one task that writes src/<id>.txt and
// whose single criterion covers every accept line.
func withTasks(parts []obj) []obj {
	out := make([]obj, len(parts))
	for i, p := range parts {
		q := obj{}
		for k, v := range p {
			q[k] = v
		}
		if _, ok := q["tasks"]; !ok {
			var covers []int
			if acc, ok := q["accept"].([]string); ok {
				for n := range acc {
					covers = append(covers, n+1)
				}
			}
			id := strings.ToLower(q["id"].(string))
			q["tasks"] = []obj{{"id": "T1", "title": "Build " + id, "writes": []string{"src/" + id + ".txt"},
				"criteria": []obj{{"id": "AC1", "expect": "it works", "check": "true", "covers": covers}}}}
		}
		out[i] = q
	}
	return out
}

// designAndYes records the design and the user's one yes on an intake.
func designAndYes(t *testing.T, e *Engine, item string) {
	t.Helper()
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", Text: testDesign}); err != nil {
		t.Fatalf("design: %v", err)
	}
	yes(t, e, item)
}

func yes(t *testing.T, e *Engine, item string) {
	t.Helper()
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Text: "yes, build it"}); err != nil {
		t.Fatalf("yes: %v", err)
	}
}

// finishIntake records design and the yes, then finishes.
func finishIntake(t *testing.T, e *Engine, item string) *FinishResult {
	t.Helper()
	designAndYes(t, e, item)
	return finish(t, e, item)
}

func intakeState(t *testing.T, e *Engine, item string) *State {
	t.Helper()
	h, err := e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	return h.st
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// planBlock extracts the machine-readable block of a plan file.
func planBlock(t *testing.T, text string) spec.Plan {
	t.Helper()
	i := strings.LastIndex(text, "```json\n")
	if i < 0 {
		t.Fatalf("no json block in:\n%s", text)
	}
	body := text[i+len("```json\n"):]
	j := strings.Index(body, "\n```")
	if j < 0 {
		t.Fatalf("unclosed json block")
	}
	var p spec.Plan
	if err := json.Unmarshal([]byte(body[:j]), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRecordPlanOnIntakeIsTheSpecHandler(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Parts: rawJSON(t, withTasks(shopParts[:1])), Context: []string{"S2"}})
	if err != nil || !strings.Contains(out, "Plan now: 1 parts") {
		t.Fatalf("kind=plan on an intake records parts: %v\n%s", err, out)
	}
	if got := intakeState(t, e, item).SpecPlan.Parts[0].Tasks; len(got) != 1 || got[0].Criteria[0].Covers[0] != 1 {
		t.Fatalf("tasks kept: %+v", got)
	}
	_, err = e.Record(ctx, RecordInput{Item: item, Kind: "plan", Steps: []Step{{ID: "S1", Title: "x"}}})
	if err == nil || !strings.Contains(err.Error(), "intake") {
		t.Fatalf("steps on an intake are refused: %v", err)
	}
}

func TestRecordSpecConstraintsAndDoneChecks(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	in := RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, withTasks(shopParts[:1])),
		Constraints: []string{"Go 1.27, stdlib only", "tests: go test ./..."},
		DoneChecks:  rawJSON(t, []obj{{"name": "test", "command": "go test ./..."}, {"name": "vet", "command": "go vet ./...", "cwd": "."}})}
	if _, err := e.Record(ctx, in); err != nil {
		t.Fatal(err)
	}
	p := intakeState(t, e, item).SpecPlan
	if len(p.Constraints) != 2 || len(p.DoneChecks) != 2 || p.DoneChecks[1].Cwd != "." {
		t.Fatalf("plan: %+v", p)
	}
	// A later record without them keeps them; with them replaces.
	recordSpec(t, e, item, shopParts[1:2], nil, nil)
	if p = intakeState(t, e, item).SpecPlan; len(p.Constraints) != 2 || len(p.DoneChecks) != 2 {
		t.Fatalf("kept: %+v", p)
	}
	for name, bad := range map[string]RecordInput{
		"unknown field":   {Item: item, Kind: "spec", DoneChecks: json.RawMessage(`[{"name":"a","command":"b","x":1}]`)},
		"empty command":   {Item: item, Kind: "spec", DoneChecks: rawJSON(t, []obj{{"name": "a", "command": ""}})},
		"too many":        {Item: item, Kind: "spec", Constraints: make([]string, 21)},
		"long constraint": {Item: item, Kind: "spec", Constraints: []string{strings.Repeat("x", 201)}},
	} {
		if out, err := e.Record(ctx, bad); err != nil || !strings.HasPrefix(out, "NOT RECORDED") {
			t.Errorf("%s: want a NOT RECORDED reply, got %v %q", name, err, out)
		}
	}
	// Constraints alone are a valid record.
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", Constraints: []string{"one"}}); err != nil {
		t.Fatal(err)
	}
}

func TestRecordDesignOnIntake(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", Text: testDesign})
	if err != nil || !strings.Contains(out, "Recorded design") {
		t.Fatalf("%v\n%s", err, out)
	}
	d := intakeState(t, e, item).SpecDesign
	if d == nil || d.Text != strings.TrimSpace(testDesign) || d.SHA != sum([]byte(strings.TrimSpace(testDesign))) {
		t.Fatalf("design folded into state: %+v", d)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", Text: " "}); err == nil {
		t.Fatal("an empty design is refused")
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", Text: strings.Repeat("x", 24<<10+1)}); err == nil || !strings.Contains(err.Error(), "24 KiB") {
		t.Fatalf("an oversized design: %v", err)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", Text: strings.Repeat("x", 24<<10)}); err != nil {
		t.Fatalf("24 KiB is allowed: %v", err)
	}
	// Elsewhere kind=design still means a design document path in Design mode.
	b := start(t, e, repo, "build", "routine")
	if _, err := e.Record(ctx, RecordInput{Item: b, Kind: "design", Text: "docs/x.md"}); err == nil || strings.Contains(err.Error(), "intake") {
		t.Fatalf("a build item keeps the Design-mode rule: %v", err)
	}
}

func TestIntakeFinishNeedsTasksDesignAndTheYes(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	// Parts without tasks.
	recordSpec(t, e, item, []obj{shopParts[0]}, []string{"S2"}, shopQuestion) // auto-fills tasks, so record bare parts by hand
	bare := obj{"id": "P2", "title": "Checkout", "goal": "g", "sections": []string{"S4"}, "accept": []string{"Pay by card"}}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, []obj{bare})}); err != nil {
		t.Fatal(err)
	}
	r := finish(t, e, item)
	requireMissing(t, r, "part P2: needs at least one task")
	// Tasks that leave an accept line uncovered.
	uncovered := obj{"id": "P2", "title": "Checkout", "goal": "g", "sections": []string{"S4"}, "accept": []string{"Pay by card", "Refund"},
		"tasks": []obj{{"id": "T1", "title": "Pay", "writes": []string{"src/pay.txt"}, "criteria": []obj{{"id": "AC1", "expect": "pays", "check": "true", "covers": []int{1}}}}}}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, []obj{uncovered})}); err != nil {
		t.Fatal(err)
	}
	requireMissing(t, finish(t, e, item), "accept line 2 is covered by no criterion")
	recordSpec(t, e, item, []obj{{"id": "P2", "title": "Checkout", "goal": "g", "sections": []string{"S4"}, "accept": []string{"Pay by card"}}}, nil, nil)
	r = finish(t, e, item)
	requireMissing(t, r, "No design is recorded")
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	// The user's answer to a question is not the yes; neither is the Lead's own call.
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: "Q1", Text: "ten"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "lead", Text: "go"}); err != nil {
		t.Fatal(err)
	}
	r = finish(t, e, item)
	requireMissing(t, r, "the user's yes")
	if out := RenderFinish(r, ""); !strings.Contains(out, "source=user_chat") {
		t.Fatalf("the refusal says how to record it:\n%s", out)
	}
	yes(t, e, item)
	if r = finish(t, e, item); r.Status != StAnswered {
		t.Fatalf("%+v", r)
	}
}

func TestYesGoesStaleAfterPlanOrDesignChange(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	recordSpec(t, e, item, shopParts, []string{"S2"}, []obj{{"id": "Q1", "text": "x", "line": 8, "assume": "ten"}})
	designAndYes(t, e, item)
	// A plan change after the yes.
	recordSpec(t, e, item, []obj{{"id": "P3", "title": "Reports v2", "goal": "g", "sections": []string{"S5"}}}, nil, nil)
	requireMissing(t, finish(t, e, item), "the user's yes")
	yes(t, e, item)
	// A design change after the yes.
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", Text: testDesign + "\n## More\nx\n"}); err != nil {
		t.Fatal(err)
	}
	requireMissing(t, finish(t, e, item), "the user's yes")
	yes(t, e, item)
	if r := finish(t, e, item); r.Status != StAnswered {
		t.Fatalf("%+v", r)
	}
}

func TestIntakeFinishReportsLayoutError(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	var tasks []obj
	for i := 1; i <= 7; i++ {
		id := "T" + string(rune('0'+i))
		tasks = append(tasks, obj{"id": id, "title": "Task " + id, "writes": []string{"src/" + id + ".txt"},
			"criteria": []obj{{"id": "AC" + string(rune('0'+i)), "expect": "ok", "check": "true"}}})
	}
	big := obj{"id": "P1", "title": "Big", "goal": "g", "sections": []string{"S3"}, "tasks": tasks}
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, []obj{big}), Questions: rawJSON(t, shopQuestion)})
	if err != nil || !strings.Contains(out, "part P1: ") || !strings.Contains(out, "at most 6 tasks") {
		t.Fatalf("the record answer lists the layout error: %v\n%s", err, out)
	}
	designAndYes(t, e, item)
	requireMissing(t, finish(t, e, item), "at most 6 tasks")
}

func TestIntakeFinishWritesDesignAndPlanFiles(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	in := RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, withTasks(shopParts)), Context: []string{"S2"}, Questions: rawJSON(t, []obj{{"id": "Q1", "text": "How many items?", "line": 8, "assume": "100", "blocks": []string{"P1"}}}),
		Constraints: []string{"Go only", "tests: go test ./..."},
		DoneChecks:  rawJSON(t, []obj{{"name": "test", "command": "go test ./..."}})}
	if _, err := e.Record(ctx, in); err != nil {
		t.Fatal(err)
	}
	designAndYes(t, e, item)
	r, handoff, err := e.Finish(ctx, FinishInput{Item: item, Summary: "planned"})
	if err != nil || r.Status != StAnswered {
		t.Fatalf("%v %+v", err, r)
	}
	out := RenderFinish(r, handoff)
	for _, want := range []string{
		"SPEC PLANNED. docs/shop.md: 3 parts, 1 questions.",
		"- P1 Cart [routine]",
		"1 task",
		"Constraints: 2",
		"Done checks (after the yes they gate every part",
		"test `go test ./...`",
		"SHIP never edits the charter",
		"docs/ship/shop-design.md",
		"docs/ship/shop-plan.md",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "\n"); n > 20 {
		t.Fatalf("the summary is ~10 lines, got %d:\n%s", n, out)
	}
	designPath := filepath.Join(repo, "docs/ship/shop-design.md")
	planPath := filepath.Join(repo, "docs/ship/shop-plan.md")
	design, err := os.ReadFile(designPath)
	if err != nil || !strings.Contains(string(design), "## Data model") || strings.Count(string(design), "\n") < 5 {
		t.Fatalf("design file: %v\n%s", err, design)
	}
	if first := strings.SplitN(string(design), "\n", 2)[0]; !strings.Contains(first, "SHIP") {
		t.Fatalf("one-line generated header: %q", first)
	}
	plan, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Global Constraints", "Go only", "go test ./...", "P1", "T1", "AC1", "Build p1"} {
		if !strings.Contains(string(plan), want) {
			t.Fatalf("plan file lacks %q:\n%s", want, plan)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(string(plan)), "```") {
		t.Fatalf("the plan file ends with the json block:\n%s", plan)
	}
	st := intakeState(t, e, item)
	back := planBlock(t, string(plan))
	if len(back.Parts) != 3 || len(back.Constraints) != 2 || len(back.DoneChecks) != 1 || back.Parts[0].Tasks[0].ID != "T1" {
		t.Fatalf("json block: %+v", back)
	}
	if st.SpecFiles == nil || st.SpecFiles.Design.Path != "docs/ship/shop-design.md" || st.SpecFiles.Plan.Path != "docs/ship/shop-plan.md" ||
		st.SpecFiles.Plan.SHA != sum(plan) || st.SpecFiles.Design.SHA != sum(design) {
		t.Fatalf("spec_files: %+v", st.SpecFiles)
	}
	// Finishing again is idempotent: no second event, files untouched.
	before := st.Events
	if _, _, err := e.Finish(ctx, FinishInput{Item: item}); err != nil {
		t.Fatal(err)
	}
	if st = intakeState(t, e, item); st.Events != before {
		t.Fatalf("events %d -> %d", before, st.Events)
	}
}

// tamper changes the plan file as a user would: it edits the json block.
func tamper(t *testing.T, repo string, edit func(*spec.Plan)) {
	t.Helper()
	path := filepath.Join(repo, "docs/ship/shop-plan.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p := planBlock(t, string(data))
	edit(&p)
	b, _ := json.MarshalIndent(p, "", "  ")
	text := string(data)
	i := strings.LastIndex(text, "```json\n")
	if err := os.WriteFile(path, []byte(text[:i]+"```json\n"+string(b)+"\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHandEditedPlanFileIsRevalidatedOnStart(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	intake := planned(t, e, repo, true)
	planPath := filepath.Join(repo, "docs/ship/shop-plan.md")
	orig, _ := os.ReadFile(planPath)

	// No edit: starting adds no events to the intake.
	before := intakeState(t, e, intake).Events
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	p1 := reItem.FindString(b)
	if after := intakeState(t, e, intake).Events; after != before {
		t.Fatalf("no edit, no events: %d -> %d", before, after)
	}

	// An invalid edit (unclosed json) is refused with a reason, and the file is the user's to fix.
	bad := strings.Replace(string(orig), "```json\n", "```json\n{ not json", 1)
	os.WriteFile(planPath, []byte(bad), 0o644)
	_, err = e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P3"})
	if err == nil || !strings.Contains(err.Error(), "docs/ship/shop-plan.md") || !strings.Contains(err.Error(), "git checkout") {
		t.Fatalf("an unreadable plan file: %v", err)
	}
	// A valid json block with a plan that no longer validates (a task without criteria).
	os.WriteFile(planPath, orig, 0o644)
	tamper(t, repo, func(p *spec.Plan) { p.Parts[2].Tasks[0].Criteria = nil })
	if _, err = e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P3"}); err == nil || !strings.Contains(err.Error(), "criterion") {
		t.Fatalf("an invalid plan: %v", err)
	}
	// A change to a part that already has an item is refused.
	os.WriteFile(planPath, orig, 0o644)
	tamper(t, repo, func(p *spec.Plan) { p.Parts[0].Title = "Cart renamed" })
	if _, err = e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P3"}); err == nil || !strings.Contains(err.Error(), "P1") || !strings.Contains(err.Error(), "replan") {
		t.Fatalf("part with an item: %v", err)
	}
	if intakeState(t, e, intake).Events != before {
		t.Fatal("a refused edit records nothing")
	}

	// A valid edit to a part without an item is adopted: new spec and spec_files events.
	os.WriteFile(planPath, orig, 0o644)
	verifyPart(t, e, p1)
	tamper(t, repo, func(p *spec.Plan) {
		p.Parts[2].Tasks[0].Title = "Reports, by hand"
		p.Constraints = append(p.Constraints, "added by hand")
	})
	edited, _ := os.ReadFile(planPath)
	if _, err = e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P3"}); err != nil {
		t.Fatalf("a valid edit: %v", err)
	}
	st := intakeState(t, e, intake)
	if got := st.SpecPlan.Parts[2].Tasks[0].Title; got != "Reports, by hand" || st.SpecPlan.Constraints[len(st.SpecPlan.Constraints)-1] != "added by hand" {
		t.Fatalf("plan adopted: %+v", st.SpecPlan)
	}
	if st.SpecFiles.Plan.SHA != sum(edited) {
		t.Fatalf("new sha recorded: %+v", st.SpecFiles)
	}

	// A missing file is not an edit: it is rewritten from the ledger.
	os.Remove(planPath)
	if _, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P2"}); err != nil {
		t.Fatal(err)
	}
	back, err := os.ReadFile(planPath)
	if err != nil || planBlock(t, string(back)).Parts[2].Tasks[0].Title != "Reports, by hand" {
		t.Fatalf("rewritten from the ledger: %v", err)
	}
	// The rewrite is recorded, so the next start sees no edit.
	if got := intakeState(t, e, intake).SpecFiles.Plan.SHA; got != planHash(back) {
		t.Fatalf("spec_files follows the rewrite: %s", got)
	}
	n := intakeState(t, e, intake).Events
	if _, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P2"}); err != nil {
		t.Fatal(err)
	}
	if intakeState(t, e, intake).Events != n {
		t.Fatal("no edit, no events")
	}
}

func TestSkillsForIntakeAndParts(t *testing.T) {
	t.Parallel()
	if got := skillsFor(&State{Mode: "answer", SpecRole: "intake"}, nil); strings.Join(got, ",") != "brainstorming,writing-plans" {
		t.Fatalf("intake: %v", got)
	}
	if got := skillsFor(&State{Mode: "answer", SpecRole: "intake", SpecDesign: &SpecDesign{}}, nil); len(got) != 0 {
		t.Fatalf("once the design is recorded the skills are no longer named: %v", got)
	}
	for _, s := range []*State{{Mode: "build", SpecRole: "part"}, {Mode: "build", SpecRole: "part", Criteria: []Criterion{{ID: "AC1"}}}} {
		for _, n := range skillsFor(s, nil) {
			if n == "brainstorming" {
				t.Fatalf("a spec part never gets brainstorming: %+v", s)
			}
		}
	}
	// Plain build items are unchanged.
	if got := skillsFor(&State{Mode: "build"}, nil); strings.Join(got, ",") != "brainstorming" {
		t.Fatalf("plain build: %v", got)
	}
}

func TestIntakeBriefingHasSkillsAndOverrideLine(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	_, b := specIntake(t, e, repo)
	const override = `SHIP override: the spec is the request. Read it and the repo before asking. Ask only what changes what gets built, all at once (most important first), each with your recommended answer; "just build it" accepts them all. At most 2 rounds.`
	for _, want := range []string{"Skills for this step: brainstorming", "writing-plans", override} {
		if !strings.Contains(b, want) {
			t.Fatalf("missing %q in:\n%s", want, b)
		}
	}
	if !strings.Contains(b, "ship_record(kind=plan, file=") || !strings.Contains(b, `"tasks":[`) {
		t.Fatalf("the first instruction names the task shape:\n%s", b)
	}
	if i := strings.LastIndex(b, "Next: "); len(b[i:]) > 1000 {
		t.Fatalf("the intake instruction is %d bytes; it is paid for in every briefing", len(b[i:]))
	}
	// A part never gets either skill or the override.
	planned(t, e, repo, true)
	p, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p, "brainstorming") || strings.Contains(p, "SHIP override") {
		t.Fatalf("a part briefing:\n%s", p)
	}
}

func TestIntakeNextWalksTheFlow(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	next := func() string { return NextAction(intakeState(t, e, item), policy.Charter{}, "") }
	if n := next(); !strings.Contains(n, "Read the spec") || !strings.Contains(n, "tasks") {
		t.Fatalf("no parts:\n%s", n)
	}
	recordSpec(t, e, item, shopParts, []string{"S2"}, shopQuestion)
	// 0.3.5 fix: the design is recorded before the questions, which come with it.
	if n := next(); !strings.Contains(n, "kind=design") {
		t.Fatalf("design next:\n%s", n)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	if n := next(); !strings.Contains(n, "Q1") || !strings.Contains(n, "recommended") || !strings.Contains(n, "end your turn") || !strings.Contains(n, "proposed design and plan") {
		t.Fatalf("questions come as one batch with picks and the design:\n%s", n)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: "Q1", Text: "ten"}); err != nil {
		t.Fatal(err)
	}
	if n := next(); !strings.Contains(n, "one yes") || !strings.Contains(n, "end your turn") || !strings.Contains(n, "no ref") {
		t.Fatalf("the summary and the yes:\n%s", n)
	}
	yes(t, e, item)
	if n := next(); !strings.Contains(n, "ship_finish") || strings.Contains(n, "one yes") {
		t.Fatalf("finish:\n%s", n)
	}
}

func TestPartSectionListsEveryDecidedQuestionAndFiles(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	intake, _ := specIntake(t, e, repo)
	qs := []obj{
		{"id": "Q1", "text": "How many items fit in a cart?", "line": 8, "blocks": []string{"P1"}},
		{"id": "Q2", "text": "Which database?", "assume": "SQLite, because the spec says single binary", "blocks": []string{"P2"}},
		{"id": "Q3", "text": "Which currency?", "blocks": []string{"P2"}},
		{"id": "Q4", "text": "Dark mode?", "assume": strings.Repeat("never ", 45)},
	}
	recordSpec(t, e, intake, shopParts, []string{"S2"}, qs)
	for _, r := range []RecordInput{
		{Item: intake, Kind: "decision", Source: "user_chat", Ref: "Q1", Text: "ten is fine"},
		{Item: intake, Kind: "decision", Source: "user_chat", Ref: "Q3", Text: "euros " + strings.Repeat("x", 300)},
	} {
		if _, err := e.Record(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	finishIntake(t, e, intake)
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Q1 answered by the user: ten is fine",
		"Q2 (Which database?): assumed SQLite",
		"Q3 answered by the user: euros",
		"Q4 (Dark mode?): assumed never",
		"docs/ship/shop-design.md",
		"docs/ship/shop-plan.md",
	} {
		if !strings.Contains(b, want) {
			t.Fatalf("missing %q in:\n%s", want, b)
		}
	}
	for _, line := range strings.Split(b, "\n") {
		if strings.HasPrefix(line, "Q3") || strings.HasPrefix(line, "Q4") {
			if len([]rune(line)) > 260 {
				t.Fatalf("a decided question is clipped: %q", line)
			}
		}
	}
}

func TestPartNextDoesNotReopenTheDesign(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, false) // Q1 blocks P1, so no tasks are loaded and Next asks for criteria
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P1"})
	if err != nil {
		t.Fatal(err)
	}
	next := b[strings.LastIndex(b, "Next: "):]
	if !strings.Contains(next, "design") || !strings.Contains(next, "don't ask again") || strings.Contains(next, "brainstorm") {
		t.Fatalf("the part's Next must not contradict the intake:\n%s", next)
	}
}
