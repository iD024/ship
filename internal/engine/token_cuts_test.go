package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sharedCheck = "./check.sh a.txt alpha"

// sharedParts is one task whose three criteria share a command.
func sharedParts() []obj {
	return []obj{{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"},
		"tasks": []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", sharedCheck, 1), ac("AC2", sharedCheck), ac("AC3", sharedCheck))}}}
}

// Five criteria of one page part shared a test command, and each failed try sent its output
// five times.
func TestM40AnErrorIsSentOnce(t *testing.T) {
	t.Parallel()
	once := func(t *testing.T, text string) {
		t.Helper()
		if strings.Count(text, "not ok 1 - a.txt") != 1 {
			t.Fatalf("the output of one command, once:\n%s", text)
		}
	}
	t.Run("the Lead", func(t *testing.T) {
		t.Parallel()
		f := newConduct(t, noBuild, false, sharedParts())
		f.next(t, NextInput{})
		write(t, f.repo, "a.txt", "nothing\n")
		again := f.next(t, NextInput{Done: "T1"}).Do
		once(t, again)
		has(t, again, "AC1, AC2, AC3 (`"+sharedCheck+"`)")
		if strings.Contains(again, "How to build") || len(again) > 700 {
			t.Fatalf("the task text is in the conversation already:\n%s", again)
		}
		has(t, again, "ship_next without done")
		has(t, f.next(t, NextInput{}).Do, "How to build", "Alpha")
	})
	t.Run("a Builder", func(t *testing.T) {
		t.Parallel()
		f := newConductWith(t, autoCharter, true, sharedParts(), nil)
		_, text := f.handed(t, f.does(t, f.next(t, NextInput{}), map[string]string{"a.txt": "nothing\n"}, report("a.txt")))
		once(t, text)
	})
}

// A skill file stays in the conversation. The one who hands a part on doesn't need the ones
// for building, and what a journey checks needs no checklist besides.
func TestM40DesignSkillsOnlyWhereTheLeadNeedsThem(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, n := range []string{"taste-skill", "web-design-guidelines"} {
		write(t, home, filepath.Join(".gemini/config/skills", n, "SKILL.md"), "x\n")
	}
	brief := func(f *conductFx) string {
		t.Helper()
		b, err := f.e.Start(ctx, StartInput{Project: f.repo, Continue: true})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	page := func() []obj { // a page without journeys
		return []obj{{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"},
			"tasks": []obj{ptask("T1", "Page", []string{"page.html"}, ac("AC1", "./check.sh page.html alpha", 1))}}}
	}
	lead := newConduct(t, noBuild, false, page())
	has(t, brief(lead), "taste-skill", "web-design-guidelines")
	clicked, _ := journeyRun(t, noBuild, false)
	b := brief(clicked)
	has(t, b, "taste-skill")
	if strings.Contains(b, "web-design-guidelines") {
		t.Errorf("the page checks cover it:\n%s", b)
	}
	if b := brief(newConductWith(t, autoCharter, true, page(), nil)); strings.Contains(b, "taste-skill") {
		t.Errorf("a Builder builds the page:\n%s", b)
	}
}

func TestM40NoWrittenPageTestForWhatAJourneyShows(t *testing.T) {
	t.Parallel()
	f, _ := journeyRun(t, noBuild, false)
	has(t, f.next(t, NextInput{}).Do, "write no page test for it")
}

// The answer to "open a new conversation" is that conversation.
func TestM40ContinueDoesNotAskForAnAnswerItIs(t *testing.T) {
	t.Parallel()
	f, _, _ := installedRun(t, crewPart())
	f.next(t, NextInput{})
	b, err := f.e.Start(ctx, StartInput{Project: f.repo, Continue: true})
	if err != nil || !strings.Contains(b, "Call ship_next(") || strings.Contains(b, "asked the owner") {
		t.Fatalf("%v\n%s", err, b)
	}
}

// plannedInOneCall is an intake whose design and plan the Lead wrote as two files.
func plannedInOneCall(t *testing.T, questions []obj) (e *Engine, repo, item, reply string) {
	t.Helper()
	repo = partsRepo(t, autoCharter, true)
	e = fastConduct(newEngine(t, t.TempDir()))
	item, _ = specIntake(t, e, repo)
	write(t, repo, "docs/ship/design.md", testDesign)
	plan := obj{"parts": twoParts(), "context": []string{"S2"}}
	if questions != nil {
		plan["questions"] = questions
	}
	write(t, repo, "docs/ship/plan.json", string(rawJSON(t, plan)))
	reply, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", File: "docs/ship/plan.json"})
	if err != nil {
		t.Fatal(err)
	}
	return e, repo, item, reply
}

// recordAnswer records the owner's reply as the ship_record tool does.
func recordAnswer(t *testing.T, e *Engine, item, ref string) string {
	t.Helper()
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: ref, Text: "100, rupees, go"})
	if err != nil {
		t.Fatal(err)
	}
	done, err := e.FinishPlanned(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	return out + done
}

// Planning took nine record calls in one run, each with the whole conversation behind it.
func TestM40PlanningIsOneCallAndTheAnswerAnother(t *testing.T) {
	t.Parallel()
	e, repo, item, reply := plannedInOneCall(t, []obj{{"id": "Q1", "text": "How many items?", "line": 8, "blocks": []string{"P1"}}, {"id": "Q2", "text": "Which currency?", "line": 8, "blocks": []string{"P2"}}})
	has(t, reply, "Design:", "Plan now: 2 parts, 2 questions", `ref="Q1 Q2 yes"`)
	has(t, recordAnswer(t, e, item, "Q1 Q2 yes"), "SPEC PLANNED", "/ship continue")
	st := stateOf(t, e, item)
	if len(openQuestions(st)) != 0 || specYes(st) == nil || st.Status != StAnswered {
		t.Fatalf("%+v", st.Notes)
	}
	if _, err := os.Stat(filepath.Join(repo, "docs/ship/design.md")); err == nil {
		t.Error("the draft stays behind")
	}
	// A Lead that calls ship_finish all the same gets the same answer.
	if _, again := finishText(t, e, item); !strings.Contains(again, "SPEC PLANNED") {
		t.Errorf("%s", again)
	}
}

func TestM40AnAnswerWithoutTheYesDoesNotFinishThePlan(t *testing.T) {
	t.Parallel()
	q := []obj{{"id": "Q1", "text": "How many items?", "line": 8, "blocks": []string{"P1"}}}
	e, _, item, _ := plannedInOneCall(t, q)
	if out := recordAnswer(t, e, item, "Q1"); strings.Contains(out, "SPEC PLANNED") || stateOf(t, e, item).Status == StAnswered {
		t.Fatalf("only answered:\n%s", out)
	}
	if out := recordAnswer(t, e, item, "yes"); !strings.Contains(out, "SPEC PLANNED") {
		t.Fatalf("then the yes:\n%s", out)
	}
	e, _, item, _ = plannedInOneCall(t, q)
	if out := recordAnswer(t, e, item, ""); strings.Contains(out, "SPEC PLANNED") {
		t.Fatalf("a question is still open:\n%s", out)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: "Q1 Q7", Text: "100"}); err == nil || !strings.Contains(err.Error(), "Q7") || len(openQuestions(stateOf(t, e, item))) != 1 {
		t.Fatalf("a wrong number records nothing: %v", err)
	}
}

// One run broke its plan file while it corrected it. What is refused is sent alone, and the
// design stays.
func TestM40ARefusedPartIsSentAlone(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, autoCharter, true)
	e := fastConduct(newEngine(t, t.TempDir()))
	item, _ := specIntake(t, e, repo)
	write(t, repo, "docs/ship/design.md", testDesign)
	parts := twoParts()
	parts[1]["tasks"].([]obj)[0]["title"] = ""
	send := func(p obj) string {
		t.Helper()
		write(t, repo, "docs/ship/plan.json", string(rawJSON(t, p)))
		out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", File: "docs/ship/plan.json"})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	has(t, send(obj{"parts": parts, "context": []string{"S2"}}), "NOT RECORDED", "P2")
	if out := send(obj{"parts": twoParts()[1:]}); strings.Contains(out, "NOT RECORDED") || strings.Contains(out, "Design:") {
		t.Fatalf("%s", out)
	}
	if st := stateOf(t, e, item); len(st.SpecPlan.Parts) != 2 || st.SpecDesign == nil {
		t.Fatalf("%+v", st.SpecPlan)
	}
}

// The yes finishes the plan, so a Lead that records one more thing is told where the plan is,
// not to start a new item.
func TestM40ARecordAfterThePlanIsFinishedPointsOn(t *testing.T) {
	t.Parallel()
	e, _, item, _ := plannedInOneCall(t, nil)
	recordAnswer(t, e, item, "")
	_, err := e.Record(ctx, RecordInput{Item: item, Kind: "gap", Text: "x"})
	if err == nil {
		t.Fatal("recorded")
	}
	has(t, err.Error(), "docs/ship/shop-plan.md", "ship_next(")
	if strings.Contains(err.Error(), "start a new item") {
		t.Error(err)
	}
}

// The rules and the part's own facts go to the Lead with its first task of the part. The
// next task says where they are, and a call without done brings them all.
func TestM40LeadGetsTheBuildRulesOnceAPart(t *testing.T) {
	t.Parallel()
	f := newConduct(t, partsCharter, false, mixedPart())
	r := f.next(t, NextInput{})
	has(t, r.Do, "How to build", "Alpha")
	write(t, f.repo, "a.txt", "alpha\n")
	r = f.next(t, NextInput{Done: "T1"})
	has(t, r.Do, "b.txt", "further up", "without done")
	if r.Step != "P1 build T2" || strings.Contains(r.Do, "How to build") {
		t.Fatalf("the rules came again:\n%s", r.Do)
	}
	has(t, f.next(t, NextInput{}).Do, "How to build", "b.txt")
}
