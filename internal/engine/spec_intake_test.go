package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Spec intake. Line numbers below: S1 Shop 1-14, S2 Stack 4-6, S3 Cart 7-9 (the
// marker is on line 8), S4 Checkout 10-12, S5 Reports 13-14.
const shopSpec = "# Shop\nOverview.\n\n## Stack\nGo only.\n\n## Cart\nAdd items. TBD: max items.\n\n## Checkout\nPay by card.\n\n## Reports\nWeekly report.\n"

func specRepo(t *testing.T) string {
	t.Helper()
	repo := fixture(t)
	write(t, repo, "docs/shop.md", shopSpec)
	write(t, repo, ".ship/charter.json", `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`)
	return repo
}

func rawJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type obj = map[string]any

var shopParts = []obj{
	{"id": "P1", "title": "Cart", "goal": "Add items to a cart", "sections": []string{"S3"}, "accept": []string{"Items can be added"}},
	{"id": "P2", "title": "Checkout", "goal": "Pay by card", "sections": []string{"S4"}, "depends_on": []string{"P1"}, "risk": "standard", "accept": []string{"Pay by card"}},
	{"id": "P3", "title": "Reports", "goal": "Weekly report", "sections": []string{"S5"}, "depends_on": []string{"P1"}},
}

func specIntake(t *testing.T, e *Engine, repo string) (item, briefing string) {
	t.Helper()
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	return reItem.FindString(b), b
}

func recordSpec(t *testing.T, e *Engine, item string, parts []obj, context []string, questions []obj) string {
	t.Helper()
	in := RecordInput{Item: item, Kind: "spec", Context: context}
	if parts != nil {
		in.Parts = rawJSON(t, withTasks(parts))
	}
	if questions != nil {
		in.Questions = rawJSON(t, questions)
	}
	out, err := e.Record(ctx, in)
	if err != nil {
		t.Fatalf("record spec: %v", err)
	}
	return out
}

var shopQuestion = []obj{{"id": "Q1", "text": "How many items fit in a cart?", "line": 8, "blocks": []string{"P1"}}}

// planned builds a finished intake. With answered, Q1 is answered on the intake.
func planned(t *testing.T, e *Engine, repo string, answered bool) (intake string) {
	t.Helper()
	intake, _ = specIntake(t, e, repo)
	recordSpec(t, e, intake, shopParts, []string{"S2"}, shopQuestion)
	if answered {
		if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "decision", Source: "user_chat", Ref: "Q1", Text: "ten is fine"}); err != nil {
			t.Fatal(err)
		}
	}
	designAndYes(t, e, intake)
	r, handoff, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"})
	if err != nil || r.Status != StAnswered {
		t.Fatalf("finish intake: %v %+v", err, r)
	}
	if out := RenderFinish(r, handoff); !strings.HasPrefix(out, "SPEC PLANNED.") {
		t.Fatalf("headline:\n%s", out)
	}
	return intake
}

// verifyPart gives a part item a trivially proven criterion and finishes it.
func verifyPart(t *testing.T, e *Engine, item string) *FinishResult {
	t.Helper()
	setCriterion(t, e, item, Criterion{ID: "AC1", Expect: "ok", Check: "true"})
	run(t, e, item, "true", "green", "AC1")
	return finish(t, e, item)
}

func TestSpecIntakeStartReturnsOutline(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, b := specIntake(t, e, repo)
	for _, want := range []string{
		"SHIP item " + item + " — answer / routine",
		"Request: Build from spec docs/shop.md",
		"Why this mode and risk: spec intake",
		"S3  ## Cart  L7–9  (",
		"S1  # Shop  L1–14",
		"Open markers (1)",
		"L8: Add items. TBD: max items.",
		"ship_record(kind=plan, file=",
		"Then record the design, then ask.",
	} {
		if !strings.Contains(b, want) {
			t.Fatalf("missing %q in:\n%s", want, b)
		}
	}
	next := b[strings.LastIndex(b, "Next: "):]
	if len(next) > 1000 {
		t.Fatalf("the intake instruction is %d bytes; it is paid for in every briefing", len(next))
	}
	if strings.Contains(b, "Done checks") || strings.Contains(b, "Likely files") {
		t.Fatalf("an intake is read-only and needs no file map:\n%s", b)
	}
	// Starting again resumes the open intake instead of making a second.
	again, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.Contains(again, item) {
		t.Fatalf("resume: %v\n%s", err, again)
	}
	items, _ := e.ListItems(e.projectIDForTest(t, repo))
	if len(items) != 1 {
		t.Fatalf("one item, got %d", len(items))
	}
}

func (e *Engine) projectIDForTest(t *testing.T, repo string) string {
	t.Helper()
	pid, err := projectIDAt(repo)
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func TestSpecStartRefusals(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	outside := t.TempDir()
	write(t, outside, "secret.md", "# secret\n")
	write(t, outside, "notes.txt", "x")
	write(t, repo, "docs/notes.txt", "# x\n")
	write(t, repo, "docs/big.md", "# Big\n"+strings.Repeat("x", 513<<10))
	os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(repo, "docs", "link.md"))
	os.Symlink(filepath.Join(repo, "docs", "notes.txt"), filepath.Join(repo, "docs", "txtlink.md"))
	os.MkdirAll(filepath.Join(repo, "docs", "dir.md"), 0o755)
	for _, c := range []struct{ path, want string }{
		{"docs/missing.md", "does not exist"},
		{filepath.Join(outside, "secret.md"), "outside the project"},
		{"../" + filepath.Base(outside) + "/secret.md", "outside the project"},
		{"docs/link.md", "outside the project"},
		{"docs/notes.txt", "must be a Markdown file"},
		{"docs/txtlink.md", "must be a Markdown file"},
		{"docs/big.md", "limit is 512 KB"},
		{"docs/dir.md", "not a regular file"},
	} {
		_, err := e.Start(ctx, StartInput{Project: repo, Spec: c.path})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q, got %v", c.path, c.want, err)
		}
	}
	if _, err := e.Start(ctx, StartInput{Project: repo, Spec: "DOCS/SHOP.MD"}); err == nil {
		// case-sensitive filesystems don't have it; that's a plain "does not exist".
		t.Log("filesystem is case-insensitive")
	}
	// An uppercase extension is fine.
	write(t, repo, "docs/UP.MD", "# Up\n")
	if _, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/UP.MD"}); err != nil {
		t.Fatalf("an uppercase .MD is accepted: %v", err)
	}
	if _, err := e.Start(ctx, StartInput{Project: repo, Part: "P1", Request: "x", Mode: "build", Risk: "routine", Reason: "r"}); err == nil {
		t.Fatal("part without spec is refused")
	}
}

func TestRecordSpecMergesAndRefusesBadFormat(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	out := recordSpec(t, e, item, shopParts[:1], []string{"S2"}, nil)
	if !strings.Contains(out, "Plan now: 1 parts, 0 questions, 1 context") || !strings.Contains(out, "Still needed before ship_finish") || !strings.Contains(out, "line 8 has an open marker") {
		t.Fatalf("first record:\n%s", out)
	}
	retitled := obj{"id": "P1", "title": "Cart v2", "goal": "g", "sections": []string{"S3"}}
	out = recordSpec(t, e, item, []obj{retitled, shopParts[1]}, nil, shopQuestion)
	if !strings.Contains(out, "Plan now: 2 parts, 1 questions, 1 context") || strings.Contains(out, "open marker") {
		t.Fatalf("second record merges by id:\n%s", out)
	}
	h, err := e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if p := h.st.SpecPlan; len(p.Parts) != 2 || p.Parts[0].Title != "Cart v2" || p.Parts[0].Risk != "routine" || len(p.Context) != 1 {
		t.Fatalf("merged plan: %+v", p)
	}
	events := h.st.Events
	for name, in := range map[string]RecordInput{
		"bad id":        {Item: item, Kind: "spec", Parts: rawJSON(t, []obj{{"id": "X", "title": "t", "goal": "g", "sections": []string{"S1"}}})},
		"unknown field": {Item: item, Kind: "spec", Parts: rawJSON(t, []obj{{"id": "P9", "title": "t", "goal": "g", "sections": []string{"S1"}, "bogus": 1}})},
		"not a list":    {Item: item, Kind: "spec", Parts: json.RawMessage(`"P1"`)},
		"empty":         {Item: item, Kind: "spec"},
		"long title":    {Item: item, Kind: "spec", Parts: rawJSON(t, []obj{{"id": "P9", "title": strings.Repeat("x", 81), "goal": "g", "sections": []string{"S1"}}})},
		"bad risk":      {Item: item, Kind: "spec", Parts: rawJSON(t, []obj{{"id": "P9", "title": "t", "goal": "g", "sections": []string{"S1"}, "risk": "huge"}})},
		"bad question":  {Item: item, Kind: "spec", Questions: rawJSON(t, []obj{{"id": "Q1", "text": ""}})},
	} {
		out, err := e.Record(ctx, in)
		if name == "empty" {
			if err == nil || !strings.Contains(err.Error(), "Format: The file is one JSON object") {
				t.Errorf("%s: want a refusal that shows the format, got %v", name, err)
			}
		} else if err != nil || !strings.HasPrefix(out, "NOT RECORDED") || !strings.Contains(out, "Example:") {
			t.Errorf("%s: want a NOT RECORDED reply with an example, got %v %q", name, err, out)
		}
	}
	h, _ = e.open(item, false, false)
	if h.st.Events != events {
		t.Fatalf("refusals record nothing: %d events became %d", events, h.st.Events)
	}
	// A kind=spec record only belongs on an intake.
	b := start(t, e, repo, "build", "routine")
	if _, err := e.Record(ctx, RecordInput{Item: b, Kind: "spec", Parts: rawJSON(t, shopParts[:1])}); err == nil || !strings.Contains(err.Error(), "only on a spec intake") {
		t.Fatalf("spec on a plain item: %v", err)
	}
	// An intake has no criteria, plan or mode change.
	for _, in := range []RecordInput{
		{Item: item, Kind: "criteria", Criteria: []Criterion{{ID: "AC1", Expect: "x", Check: "true"}}},
		{Item: item, Kind: "plan", Steps: []Step{{ID: "S1", Title: "x"}}},
		{Item: item, Kind: "mode", Mode: "build", Text: "why"},
	} {
		if _, err := e.Record(ctx, in); err == nil || !strings.Contains(err.Error(), "intake") {
			t.Errorf("%s on an intake: %v", in.Kind, err)
		}
	}
}

func TestIntakeFinishRefusedUntilPlanIsComplete(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	r := finish(t, e, item)
	requireMissing(t, r, "no parts yet")
	recordSpec(t, e, item, shopParts, []string{"S2"}, nil)
	r = finish(t, e, item)
	requireMissing(t, r, "line 8 has an open marker")
	cyc := []obj{
		{"id": "P1", "title": "Cart", "goal": "g", "sections": []string{"S3"}, "depends_on": []string{"P3"}},
	}
	recordSpec(t, e, item, cyc, nil, shopQuestion)
	r = finish(t, e, item)
	requireMissing(t, r, "dependency cycle: P1 -> P3 -> P1")
	out := RenderFinish(r, "")
	if !strings.HasPrefix(out, "NOT DONE.") || !strings.Contains(out, "ship_record(kind=plan, file=") {
		t.Fatalf("the refusal says how to fix:\n%s", out)
	}
	recordSpec(t, e, item, shopParts[:1], nil, nil)
	recordSpec(t, e, item, []obj{{"id": "P2", "title": "Checkout", "goal": "g", "sections": []string{"S9"}}}, nil, nil)
	requireMissing(t, finish(t, e, item), "section S9 is not in the spec outline")
	recordSpec(t, e, item, shopParts[1:2], nil, nil)
	if r = finishIntake(t, e, item); r.Status != StAnswered {
		t.Fatalf("a complete plan finishes: %+v", r)
	}
	// Finished: more plan records are refused, and the item is ANSWERED to older binaries.
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, shopParts[2:])}); err == nil {
		t.Fatal("a finished intake takes no more plan")
	}
}

func TestSpecPlannedResultAndStartsFirstReadyPart(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	intake, _ := specIntake(t, e, repo)
	recordSpec(t, e, intake, shopParts, []string{"S2"}, shopQuestion)
	designAndYes(t, e, intake)
	r, handoff, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"})
	if err != nil || r.Status != StAnswered {
		t.Fatal(err, r)
	}
	out := RenderFinish(r, handoff)
	for _, want := range []string{
		"SPEC PLANNED. docs/shop.md: 3 parts, 1 questions.",
		"- P1 Cart [routine]; waits on Q1",
		"- P2 Checkout [standard] after P1",
		"Open questions (no assumption, no answer yet):",
		"- Q1 (blocks P1): How many items fit in a cart?",
		"Next: unless you already asked",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "# Handoff") {
		t.Fatalf("the planned result is compact, without the nine-field handoff:\n%s", out)
	}
	// Q1 blocks P1, and P2 and P3 follow P1: nothing is ready, and the answer says why.
	msg, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.Contains(msg, "Nothing is ready: P1 waits on Q1") || !strings.Contains(msg, "Ask the user Q1") || !strings.Contains(msg, "part=P1") {
		t.Fatalf("idle: %v\n%s", err, msg)
	}
}

func TestPartStartsAsBuildItemWithBriefingSection(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	intake := planned(t, e, repo, true)
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	part := reItem.FindString(b)
	if part == "" || part == intake {
		t.Fatalf("a new part item: %s", b)
	}
	for _, want := range []string{
		"SHIP item " + part + " — build / routine",
		"Request: Spec docs/shop.md part P1: Cart. Add items to a cart",
		"Why this mode and risk: spec part P1",
		"Spec part P1 of docs/shop.md (0/3 parts done): Cart",
		"Goal: Add items to a cart",
		"- Items can be added",
		"Read only: docs/shop.md:7-9 (S3 Cart); shared context: docs/shop.md:4-6 (S2 Stack)",
		"Q1 answered by the user: ten is fine",
	} {
		if !strings.Contains(b, want) {
			t.Fatalf("missing %q in:\n%s", want, b)
		}
	}
	if strings.Contains(b, "Spec changed since intake") {
		t.Fatalf("no drift yet:\n%s", b)
	}
	if strings.Index(b, "Spec part P1") > strings.LastIndex(b, "Next: ") {
		t.Fatal("the spec section comes before Next")
	}
	// Starting again resumes the open part item.
	again, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.HasPrefix(again, "SHIP item "+part) {
		t.Fatalf("resume the open part: %v\n%s", err, again)
	}
	// Status of the item shows the section too.
	st, err := e.Status(ctx, part, "")
	if err != nil || !strings.Contains(st, "Spec part P1 of docs/shop.md") {
		t.Fatalf("status: %v\n%s", err, st)
	}
	h, _ := e.open(part, false, false)
	if h.st.Mode != "build" || h.st.Risk != "routine" || h.st.SpecRole != "part" || h.st.SpecPart != "P1" || h.st.SpecIntake != intake {
		t.Fatalf("part item state: %+v", h.st)
	}
}

func TestCriteriaGateOnQuestionBlockedPart(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, false)
	// P2 depends on P1: refused even by name.
	if _, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P2"}); err == nil || !strings.Contains(err.Error(), "depends on P1") {
		t.Fatalf("a dependency that isn't done: %v", err)
	}
	if _, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P7"}); err == nil || !strings.Contains(err.Error(), "not in the plan") {
		t.Fatalf("unknown part: %v", err)
	}
	// Naming the blocked part starts it, so the Lead can ask and record the answer on it.
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P1"})
	if err != nil || !strings.Contains(b, "Q1 OPEN") {
		t.Fatalf("start blocked part: %v\n%s", err, b)
	}
	part := reItem.FindString(b)
	crit := RecordInput{Item: part, Kind: "criteria", Criteria: []Criterion{{ID: "AC1", Expect: "ok", Check: "true"}}}
	if _, err := e.Record(ctx, crit); err == nil || !strings.Contains(err.Error(), "waits on an answer to Q1") || !strings.Contains(err.Error(), "ref=Q1") {
		t.Fatalf("criteria are refused: %v", err)
	}
	// An answer in the lead's own voice, or to a question that doesn't exist, doesn't count.
	if _, err := e.Record(ctx, RecordInput{Item: part, Kind: "decision", Source: "lead", Ref: "Q1", Text: "I assume ten"}); err == nil {
		t.Fatal("ref=Qn needs the user's words")
	}
	if _, err := e.Record(ctx, RecordInput{Item: part, Kind: "decision", Source: "user_chat", Ref: "Q7", Text: "x"}); err == nil || !strings.Contains(err.Error(), "no question Q7") {
		t.Fatalf("unknown question: %v", err)
	}
	if _, err := e.Record(ctx, crit); err == nil {
		t.Fatal("still refused")
	}
	if _, err := e.Record(ctx, RecordInput{Item: part, Kind: "decision", Source: "user_chat", Ref: "Q1", Text: "ten"}); err != nil {
		t.Fatal(err)
	}
	if out, err := e.Record(ctx, crit); err != nil || !strings.Contains(out, "Recorded criteria") {
		t.Fatalf("the answer unblocks it: %v\n%s", err, out)
	}
	// The answer is the spec's, not this item's: the other parts see Q1 as answered.
	v := e.specViewOf(e.projectIDForTest(t, repo), "docs/shop.md")
	if !v.answered("Q1") {
		t.Fatal("answered")
	}
	// A ref on an ordinary item is refused.
	plain := start(t, e, repo, "build", "routine")
	if _, err := e.Record(ctx, RecordInput{Item: plain, Kind: "decision", Source: "user_chat", Ref: "Q1", Text: "x"}); err == nil {
		t.Fatal("ref=Q1 on a plain item")
	}
	// Other refs keep working as before (they are ignored, not stored).
	if _, err := e.Record(ctx, RecordInput{Item: plain, Kind: "decision", Source: "user_chat", Ref: "whatever", Text: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestAssumeDecidesAQuestion(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	intake, _ := specIntake(t, e, repo)
	q := []obj{{"id": "Q1", "text": "How many items?", "line": 8, "assume": "100", "blocks": []string{"P1"}}}
	recordSpec(t, e, intake, shopParts, nil, q)
	r := finishIntake(t, e, intake)
	if r.Status != StAnswered || strings.Contains(r.Spec, "Open questions") || !strings.Contains(r.Spec, "Next: call ship_next(project=") {
		t.Fatalf("an assumed question isn't open:\n%s", r.Spec)
	}
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.Contains(b, "Q1 (How many items?): assumed 100") {
		t.Fatalf("%v\n%s", err, b)
	}
}

func TestPartFinishNamesNextPartAndContinueStartsIt(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	b, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	p1 := reItem.FindString(b)
	r := verifyPart(t, e, p1)
	if r.Status != StVerified {
		t.Fatalf("p1: %+v", r)
	}
	out := RenderFinish(r, "")
	for _, want := range []string{
		"VERIFIED.",
		"Spec part P1 acceptance (each must be covered by a criterion or named in disclosures):",
		"- Items can be added",
		"Spec progress: 1/3 parts done.",
		"Next part: P2 Checkout.",
		"Call ship_next(project=", "spec=docs/shop.md). Don't wait for the user.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	// continue=true with no open item starts the next ready part, in a new session.
	e2 := newEngine(t, e.Home)
	c, err := e2.Start(ctx, StartInput{Project: repo, Continue: true})
	if err != nil {
		t.Fatal(err)
	}
	p2 := reItem.FindString(c)
	if p2 == p1 || !strings.Contains(c, "Spec part P2 of docs/shop.md (1/3 parts done): Checkout") || !strings.Contains(c, "build / standard") {
		t.Fatalf("continue:\n%s", c)
	}
	// With an item open, continue still resumes it (unchanged behaviour).
	c2, err := e2.Start(ctx, StartInput{Project: repo, Continue: true})
	if err != nil || !strings.HasPrefix(c2, "SHIP item "+p2) {
		t.Fatalf("continue resumes the open item: %v\n%s", err, c2)
	}
	// Finish P2 (standard: review is off by default, so CHECKED) and then P3; the spec is complete.
	if r := verifyPart(t, e2, p2); r.Status != StChecked || !strings.Contains(RenderFinish(r, ""), "Next part: P3 Reports") {
		t.Fatalf("p2: %+v\n%s", r, RenderFinish(r, ""))
	}
	b3, err := e2.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	p3 := reItem.FindString(b3)
	r = verifyPart(t, e2, p3)
	if out := RenderFinish(r, ""); !strings.Contains(out, "The spec is complete: all 3 parts are done") {
		t.Fatalf("complete:\n%s", out)
	}
	if _, err := e2.Start(ctx, StartInput{Project: repo, Continue: true}); err == nil || !strings.Contains(err.Error(), "no open item") {
		t.Fatalf("nothing left: %v", err)
	}
	msg, err := e2.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.Contains(msg, "3/3 parts done") || !strings.Contains(msg, "spec is complete") {
		t.Fatalf("%v\n%s", err, msg)
	}
	// An explicit part that is already done says so instead of starting another item.
	msg, err = e2.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P1"})
	if err != nil || !strings.Contains(msg, "Part P1 is already verified") {
		t.Fatalf("%v\n%s", err, msg)
	}
}

func TestPartCancelledStopsDependents(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	b, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	p1 := reItem.FindString(b)
	u := New(e.Home, "user")
	if _, err := u.Decide(ctx, p1, "cancel", "", "no longer wanted"); err != nil {
		t.Fatal(err)
	}
	msg, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.Contains(msg, "P2 stopped by P1 cancelled") || !strings.Contains(msg, "replan=true") {
		t.Fatalf("%v\n%s", err, msg)
	}
	st, _ := e.Status(ctx, "", repo)
	if !strings.Contains(st, "spec docs/shop.md: 0/3 parts done") || !strings.Contains(st, "P2 stopped by P1 cancelled") {
		t.Fatalf("status line:\n%s", st)
	}
}

func TestReadyForReviewDependencyStartsWithWarning(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	// With the Reviewer on, a standard part ends READY FOR REVIEW until the owner accepts.
	write(t, repo, ".ship/charter.json", `{"schema":"ship.charter/1","preset":"none","done_checks":[],"review":"on"}`)
	intake, _ := specIntake(t, e, repo)
	parts := []obj{
		{"id": "P1", "title": "Cart", "goal": "g", "sections": []string{"S3"}, "risk": "standard"},
		{"id": "P2", "title": "Checkout", "goal": "g", "sections": []string{"S4"}, "depends_on": []string{"P1"}},
	}
	recordSpec(t, e, intake, parts, nil, []obj{{"id": "Q1", "text": "x", "line": 8, "assume": "y"}})
	finishIntake(t, e, intake)
	b, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	p1 := reItem.FindString(b)
	r := verifyPart(t, e, p1)
	if r.Status != StReadyForReview {
		t.Fatalf("p1: %+v", r)
	}
	if out := RenderFinish(r, ""); !strings.Contains(out, "awaits the owner's review") || !strings.Contains(out, "Next part: P2") {
		t.Fatalf("finish text:\n%s", out)
	}
	c, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P2"})
	if err != nil || !strings.Contains(c, "Warning: P1 is only ready for review") {
		t.Fatalf("%v\n%s", err, c)
	}
}

func TestDriftNoteAfterEditingASection(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	// Cart grows by two lines and Checkout is removed; Reports is untouched.
	write(t, repo, "docs/shop.md", strings.Replace(strings.Replace(shopSpec, "Add items. TBD: max items.", "Add items. Up to ten.\nA second line.\nAnd a third.", 1), "## Checkout\nPay by card.\n\n", "", 1))
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b, "Spec changed since intake: S3 changed.") || !strings.Contains(b, "docs/shop.md:7-11 (S3 Cart)") || !strings.Contains(b, "S2 Stack") {
		t.Fatalf("drift on P1 (current ranges):\n%s", b)
	}
	// P3's own section is unchanged; its briefing carries no drift note (once P1 is done).
	p1 := reItem.FindString(b)
	verifyPart(t, e, p1)
	write(t, repo, "docs/shop.md", strings.Replace(shopSpec, "Weekly report.", "Weekly and daily report.", 1))
	c, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P3"})
	if err != nil || !strings.Contains(c, "Spec changed since intake: S5 changed.") {
		t.Fatalf("%v\n%s", err, c)
	}
	// A removed section is named.
	write(t, repo, "docs/shop.md", "# Shop\n## Stack\nGo only.\n")
	d, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P2"})
	if err != nil || !strings.Contains(d, "S4 removed") {
		t.Fatalf("%v\n%s", err, d)
	}
	// The spec file gone: the part still starts, with the intake's ranges.
	os.Remove(filepath.Join(repo, "docs/shop.md"))
	h, _ := e.open(reItem.FindString(d), false, false)
	if s := e.specExtras(h.st)[0]; !strings.Contains(s, "can't be read now") {
		t.Fatalf("missing file:\n%s", s)
	}
}

func TestReplanKeepsDonePartsAndShowsPreviousPlan(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	b, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	p1 := reItem.FindString(b)
	verifyPart(t, e, p1)
	write(t, repo, "docs/shop.md", shopSpec+"\n## Admin\nAdmin screens.\n")
	r, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Replan: true})
	if err != nil {
		t.Fatal(err)
	}
	intake2 := reItem.FindString(r)
	for _, want := range []string{"S6  ## Admin", "Previous plan", "- P1 Cart: verified " + p1, "- P2 Checkout: not started"} {
		if !strings.Contains(r, want) {
			t.Fatalf("missing %q in:\n%s", want, r)
		}
	}
	// A second replan call while that intake is open resumes it.
	if again, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Replan: true}); err != nil || !strings.HasPrefix(again, "SHIP item "+intake2) {
		t.Fatalf("%v\n%s", err, again)
	}
	st, _ := e.Status(ctx, "", repo)
	if !strings.Contains(st, "replan intake open ("+intake2+")") {
		t.Fatalf("status:\n%s", st)
	}
	// The new plan keeps P1 and P2, drops P3 and adds P4.
	parts := []obj{shopParts[0], shopParts[1], {"id": "P4", "title": "Admin", "goal": "Admin screens", "sections": []string{"S6"}, "depends_on": []string{"P1"}}}
	recordSpec(t, e, intake2, parts, nil, []obj{{"id": "Q1", "text": "x", "line": 8, "assume": "ten"}})
	designAndYes(t, e, intake2)
	res, handoff, err := e.Finish(ctx, FinishInput{Item: intake2})
	if err != nil || res.Status != StAnswered {
		t.Fatalf("%v %+v", err, res)
	}
	out := RenderFinish(res, handoff)
	if !strings.Contains(out, "- P1 Cart [routine]; verified") || !strings.Contains(out, "- P4 Admin") {
		t.Fatalf("P1 keeps its item:\n%s", out)
	}
	// The next part is P2 (P1 stays done); the plan has no P3.
	c, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.Contains(c, "Spec part P2 of docs/shop.md (1/3 parts done)") {
		t.Fatalf("%v\n%s", err, c)
	}
}

func TestSpecStatusLineAndCLITable(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	st, _ := e.Status(ctx, "", repo)
	if strings.Contains(st, "spec ") {
		t.Fatalf("no spec yet:\n%s", st)
	}
	intake, _ := specIntake(t, e, repo)
	if st, _ := e.Status(ctx, "", repo); !strings.Contains(st, "spec docs/shop.md: intake open ("+intake+")") {
		t.Fatalf("intake line:\n%s", st)
	}
	recordSpec(t, e, intake, shopParts, nil, shopQuestion)
	finishIntake(t, e, intake)
	st, _ = e.Status(ctx, "", repo)
	if !strings.Contains(st, "spec docs/shop.md: 0/3 parts done; P1 waits on Q1") {
		t.Fatalf("status line:\n%s", st)
	}
	b, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P1"})
	p1 := reItem.FindString(b)
	e.Record(ctx, RecordInput{Item: p1, Kind: "decision", Source: "user_chat", Ref: "Q1", Text: "ten"})
	verifyPart(t, e, p1)
	st, _ = e.Status(ctx, "", repo)
	if !strings.Contains(st, "spec docs/shop.md: 1/3 parts done; next P2") {
		t.Fatalf("status line after P1:\n%s", st)
	}
	table, err := e.SpecStatus(ctx, repo, "docs/shop.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"docs/shop.md: 1/3 parts done", "P1   verified", "P2   not started", "<- next", "Q1 answered: ten", "item " + p1} {
		if !strings.Contains(table, want) {
			t.Fatalf("missing %q in:\n%s", want, table)
		}
	}
	write(t, repo, "docs/shop.md", shopSpec+"more\n")
	if table, _ = e.SpecStatus(ctx, repo, "docs/shop.md"); !strings.Contains(table, "The file changed since intake") {
		t.Fatalf("drift in the table:\n%s", table)
	}
	if out, err := e.SpecStatus(ctx, repo, "docs/none.md"); err == nil {
		t.Fatalf("missing file: %s", out)
	}
}

// A 0.3.3 reader ignores what it doesn't know: the new event kinds fall through the
// projection switch, and the new start fields are optional.
func TestOlderProjectionIgnoresSpecEvents(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	intake, _ := specIntake(t, e, repo)
	recordSpec(t, e, intake, shopParts, nil, shopQuestion)
	r := finishIntake(t, e, intake)
	if r.Status != StAnswered {
		t.Fatalf("%+v", r)
	}
	h, _ := e.open(intake, false, false)
	if h.st.Mode != "answer" || h.st.Status != StAnswered {
		t.Fatalf("an older binary sees an answered answer item: %s/%s", h.st.Mode, h.st.Status)
	}
}

func TestSpecPartsKeepNonSpecBriefingsUnchanged(t *testing.T) {
	t.Parallel()
	repo := fixture(t)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "routine")
	b, err := e.Status(ctx, item, "")
	if err != nil || strings.Contains(b, "Spec part") || strings.Contains(b, "spec=") || strings.Contains(b, "docs/") {
		t.Fatalf("a plain item mentions no spec: %v\n%s", err, b)
	}
}
