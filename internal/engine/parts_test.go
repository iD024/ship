package engine

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 0.3.5 sections B, C and D: parts start with their tasks, Builders get spec context,
// an earlier part's tests rerun at a later part's finish, and the last part audits the spec.

const partsCharter = `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`

// partsRepo is the shop spec repo with a check script, optionally opted in to a crew.
func partsRepo(t *testing.T, charter string, role bool) string {
	t.Helper()
	repo := specRepo(t)
	write(t, repo, ".ship/charter.json", charter)
	write(t, repo, "check.sh", "#!/bin/sh\nif grep -q \"$2\" \"$1\" 2>/dev/null; then printf 'ok 1 - %s\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n' \"$1\"; exit 0; fi\nprintf 'not ok 1 - %s\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n' \"$1\"; exit 1\n")
	os.Chmod(filepath.Join(repo, "check.sh"), 0o755)
	write(t, repo, "docs/shop.md", strings.Replace(shopSpec, " TBD: max items.", "", 1))
	if role {
		write(t, repo, ".agents/agents/ship-builder.md", "name: ship-builder\n")
	}
	sh(t, repo, "git add -A && git commit -qm setup")
	return repo
}

func ptask(id, title string, writes []string, crit ...obj) obj {
	return obj{"id": id, "title": title, "writes": writes, "criteria": crit}
}

func ac(id, check string, covers ...int) obj {
	return obj{"id": id, "expect": id + " holds", "check": check, "covers": covers}
}

// plannedWith plans the shop spec with the given parts and finishes the intake.
func plannedWith(t *testing.T, e *Engine, repo string, parts []obj, constraints []string, questions []obj) {
	t.Helper()
	intake, _ := specIntake(t, e, repo)
	in := RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, parts), Context: []string{"S2"}, Constraints: constraints}
	if questions != nil {
		in.Questions = rawJSON(t, questions)
	}
	if _, err := e.Record(ctx, in); err != nil {
		t.Fatalf("record plan: %v", err)
	}
	designAndYes(t, e, intake)
	if r, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil || r.Status != StAnswered {
		t.Fatalf("finish intake: %v %+v", err, r)
	}
}

func crewPart() obj {
	t1 := ptask("T1", "Alpha", []string{"a.txt", "c.txt"}, ac("AC1", "./check.sh a.txt alpha", 1))
	t1["produces"] = []string{"Alpha()"}
	t1["design"] = []string{"Data model", "No such section"}
	t2 := ptask("T2", "Beta", []string{"b.txt", "d.txt"}, ac("AC2", "./check.sh b.txt beta", 2))
	return obj{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added", "Items can be listed"}, "tasks": []obj{t1, t2}}
}

func startPartItem(t *testing.T, e *Engine, repo string) (item, briefing string) {
	t.Helper()
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	return reItem.FindString(b), b
}

func stateOf(t *testing.T, e *Engine, item string) *State {
	t.Helper()
	h, err := e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	return h.st
}

func TestM35PartStartsWithTasksAndCrew(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	plannedWith(t, e, repo, []obj{crewPart()}, []string{"Go stdlib only"}, nil)
	item, b := startPartItem(t, e, repo)
	for _, want := range []string{"Plan: 2 task(s) in 1 wave(s).", "Crew: available.", "ship_next(project)"} {
		if !strings.Contains(b, want) {
			t.Fatalf("missing %q in:\n%s", want, b)
		}
	}
	if strings.Contains(b, "Build it yourself with this brief") {
		t.Fatalf("a crew's Builders get the brief, not the Lead:\n%s", b)
	}
	if strings.Contains(b, "Record acceptance criteria with ship_record") {
		t.Fatalf("criteria are already recorded:\n%s", b)
	}
	st := stateOf(t, e, item)
	if len(st.Criteria) != 2 || !st.Criteria[0].ExpectRed || st.Criteria[1].ID != "AC2" {
		t.Fatalf("criteria: %+v", st.Criteria)
	}
	if len(st.Tasks) != 2 || !st.CrewPlanned || st.Tasks[0].Produces[0] != "Alpha()" || st.Tasks[0].Design[0] != "Data model" {
		t.Fatalf("tasks: %+v planned=%v", st.Tasks, st.CrewPlanned)
	}
	// Resuming does not load or print the plan again.
	again, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || strings.Contains(again, "Plan: 2 task(s)") || !strings.Contains(again, "ship_next(project)") {
		t.Fatalf("resume: %v\n%s", err, again)
	}
}

func TestM35PartSoloWhenParallelOffGetsBriefOnce(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"off"}}`, true)
	e := newEngine(t, t.TempDir())
	plannedWith(t, e, repo, []obj{crewPart()}, nil, nil)
	_, b := startPartItem(t, e, repo)
	for _, want := range []string{"Plan: 2 task(s)", "Crew: unavailable (team.parallel is off)", "Build it yourself with this brief:", "Write a failing test for AC1"} {
		if !strings.Contains(b, want) {
			t.Fatalf("missing %q in:\n%s", want, b)
		}
	}
	if strings.Contains(b, "Crew: available.") {
		t.Fatalf("solo:\n%s", b)
	}
	again, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if strings.Contains(again, "Build it yourself with this brief") {
		t.Fatalf("the brief is shown once:\n%s", again)
	}
}

func TestM35PartLoadsTasksAfterTheQuestionIsAnswered(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	plannedWith(t, e, repo, []obj{crewPart()}, nil, []obj{{"id": "Q1", "text": "How many items?", "line": 8, "blocks": []string{"P1"}}})
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P1"})
	if err != nil {
		t.Fatal(err)
	}
	item := reItem.FindString(b)
	if len(stateOf(t, e, item).Criteria) != 0 || strings.Contains(b, "Plan: 2 task(s)") {
		t.Fatalf("a blocked part loads nothing yet:\n%s", b)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: "Q1", Text: "ten"}); err != nil {
		t.Fatal(err)
	}
	again, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.Contains(again, "Plan: 2 task(s)") || !strings.Contains(again, "ship_next(project)") {
		t.Fatalf("after the answer: %v\n%s", err, again)
	}
	if st := stateOf(t, e, item); len(st.Criteria) != 2 || len(st.Tasks) != 2 {
		t.Fatalf("loaded: %+v", st)
	}
}

func TestM35PacketCarriesConstraintsDesignRangeAndSpecLines(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	home := t.TempDir()
	e := newEngine(t, home)
	plannedWith(t, e, repo, []obj{crewPart()}, []string{"Go stdlib only", "tests run with go test"}, nil)
	item, _ := startPartItem(t, e, repo)
	quickNext(e)
	f := &crewFixture{e: e, b: New(home, ActorBuilder), item: item, repo: repo}
	pk := invoked(t, f.next(t, NextInput{}))
	got, err := f.b.BuilderPacket(ctx, pk["T1"])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## Global constraints\n- Go stdlib only\n- tests run with go test",
		"## Read only these design lines\n- docs/ship/shop-design.md:8-9 (Data model)",
		"## Spec lines your criteria cover\n- Items can be added",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "No such section") || strings.Contains(got, "Items can be listed") {
		t.Fatalf("only found sections and covered lines:\n%s", got)
	}
	// The line numbers point at the written file.
	data, _ := os.ReadFile(filepath.Join(repo, "docs/ship/shop-design.md"))
	if ls := strings.Split(string(data), "\n"); ls[7] != "## Data model" {
		t.Fatalf("line 8 of the design file is %q", ls[7])
	}
	// A non-spec item has no spec context.
	h, _ := e.open(start(t, e, repo, "build", "routine"), false, false)
	if c, r, s := h.packetSpecContext(Task{ID: "x"}); c != nil || r != nil || s != nil {
		t.Fatalf("non-spec: %v %v %v", c, r, s)
	}
}

// twoPartSpec plans P1 (a.txt) then P2 (b.txt, c.txt; standard risk, so CHECKED with review off).
func twoPartSpec(t *testing.T, e *Engine, repo string) {
	t.Helper()
	p1 := obj{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"},
		"tasks": []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./check.sh a.txt alpha", 1))}}
	p2 := obj{"id": "P2", "title": "Checkout", "goal": "Pay", "sections": []string{"S4"}, "depends_on": []string{"P1"}, "risk": "standard",
		"accept": []string{"Pay by card", "Receipt shown"},
		"tasks":  []obj{ptask("T1", "Beta", []string{"b.txt", "c.txt"}, ac("AC1", "./check.sh b.txt beta", 1), ac("AC2", "./check.sh c.txt gamma", 2))}}
	plannedWith(t, e, repo, []obj{p1, p2}, nil, nil)
}

func buildPart(t *testing.T, e *Engine, repo, item string, files [][2]string, crit [][2]string) {
	t.Helper()
	for _, c := range crit {
		if r := run(t, e, item, c[1], "red", c[0]); r.Evidence.Verdict != "fail" {
			t.Fatalf("red %s: %+v", c[0], r.Evidence)
		}
	}
	for _, f := range files {
		write(t, repo, f[0], f[1])
	}
	for _, c := range crit {
		if r := run(t, e, item, c[1], "green", c[0]); r.Evidence.Verdict != "pass" {
			t.Fatalf("green %s: %+v", c[0], r.Evidence)
		}
	}
}

func finishText(t *testing.T, e *Engine, item string) (*FinishResult, string) {
	t.Helper()
	r, handoff, err := e.Finish(ctx, FinishInput{Item: item, Summary: "done"})
	if err != nil {
		t.Fatal(err)
	}
	return r, RenderFinish(r, handoff)
}

func TestM35RegressionGuardRefusesAPartThatBreaksAnEarlierOne(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	twoPartSpec(t, e, repo)
	p1, _ := startPartItem(t, e, repo)
	buildPart(t, e, repo, p1, [][2]string{{"a.txt", "alpha\n"}}, [][2]string{{"AC1", "./check.sh a.txt alpha"}})
	if r, out := finishText(t, e, p1); r.Status != StVerified {
		t.Fatalf("p1:\n%s", out)
	}
	p2, _ := startPartItem(t, e, repo)
	buildPart(t, e, repo, p2, [][2]string{{"b.txt", "beta\n"}, {"c.txt", "gamma\n"}, {"a.txt", "broken\n"}},
		[][2]string{{"AC1", "./check.sh b.txt beta"}, {"AC2", "./check.sh c.txt gamma"}})
	r, out := finishText(t, e, p2)
	want := "Earlier part P1 (" + p1 + ") AC1 fails now: `./check.sh a.txt alpha` – this part broke it. Fix it, then finish again."
	if len(r.Missing) == 0 || !strings.Contains(strings.Join(r.Missing, "\n"), want) {
		t.Fatalf("want %q in:\n%s", want, out)
	}
	write(t, repo, "a.txt", "alpha\n")
	run(t, e, p2, "./check.sh b.txt beta", "green", "AC1")
	run(t, e, p2, "./check.sh c.txt gamma", "green", "AC2")
	if r, out := finishText(t, e, p2); r.Status != StChecked || len(r.Missing) > 0 {
		t.Fatalf("after the fix:\n%s", out)
	}
}

func TestM35LastPartShowsSpecAuditAndCommit(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	twoPartSpec(t, e, repo)
	p1, _ := startPartItem(t, e, repo)
	buildPart(t, e, repo, p1, [][2]string{{"a.txt", "alpha\n"}}, [][2]string{{"AC1", "./check.sh a.txt alpha"}})
	_, out1 := finishText(t, e, p1)
	if strings.Contains(out1, "SPEC VERIFIED") || strings.Contains(out1, "SPEC CHECKED") {
		t.Fatalf("not the last part:\n%s", out1)
	}
	p2, _ := startPartItem(t, e, repo)
	buildPart(t, e, repo, p2, [][2]string{{"b.txt", "beta\n"}, {"c.txt", "gamma\n"}},
		[][2]string{{"AC1", "./check.sh b.txt beta"}, {"AC2", "./check.sh c.txt gamma"}})
	r, out := finishText(t, e, p2)
	if r.Status != StChecked {
		t.Fatalf("p2:\n%s", out)
	}
	for _, want := range []string{"SPEC CHECKED, NOT REVIEWED", "Commit: ship commit --spec docs/shop.md"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	for _, re := range []string{`P1 #1 ← AC1 \(run ev_\w+\)`, `P2 #1 ← AC1 \(run ev_\w+\)`, `P2 #2 ← AC2 \(run ev_\w+\)`} {
		if !regexp.MustCompile(re).MatchString(out) {
			t.Fatalf("missing %s in:\n%s", re, out)
		}
	}
}

func TestM35SpecAuditMapsEveryLineACriterionCovers(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	p := obj{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added", "Items can be listed"},
		"tasks": []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./check.sh a.txt alpha", 1, 2))}}
	plannedWith(t, e, repo, []obj{p}, nil, nil)
	p1, _ := startPartItem(t, e, repo)
	buildPart(t, e, repo, p1, [][2]string{{"a.txt", "alpha\n"}}, [][2]string{{"AC1", "./check.sh a.txt alpha"}})
	_, out := finishText(t, e, p1)
	for _, re := range []string{`SPEC VERIFIED`, `P1 #1 ← AC1 \(run ev_\w+\)`, `P1 #2 ← AC1 \(run ev_\w+\)`} {
		if !regexp.MustCompile(re).MatchString(out) {
			t.Fatalf("missing %s in:\n%s", re, out)
		}
	}
}

func TestM35KeepGoingTextDefaultAndPause(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		charter string
		want    string
		not     string
	}{
		{partsCharter, "spec=docs/shop.md). Don't wait for the user.", "Stop here"},
		{`{"schema":"ship.charter/1","preset":"none","done_checks":[],"spec":{"pause_between_parts":true}}`, "Stop here: tell the user one line; they continue with /ship continue.", "ship_next("},
	} {
		repo := partsRepo(t, tc.charter, false)
		e := newEngine(t, t.TempDir())
		twoPartSpec(t, e, repo)
		p1, _ := startPartItem(t, e, repo)
		buildPart(t, e, repo, p1, [][2]string{{"a.txt", "alpha\n"}}, [][2]string{{"AC1", "./check.sh a.txt alpha"}})
		_, out := finishText(t, e, p1)
		if !strings.Contains(out, tc.want) || strings.Contains(out, tc.not) || !strings.Contains(out, "Next part: P2 Checkout") {
			t.Fatalf("%s:\n%s", tc.charter, out)
		}
		if strings.Contains(out, "new conversation keeps context small") {
			t.Fatalf("old wording:\n%s", out)
		}
	}
}

func TestM35PartFinishPrintsAResumePointerNotTheHandoff(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	twoPartSpec(t, e, repo)
	p1, _ := startPartItem(t, e, repo)
	// Refused first: still no full handoff.
	_, refused := finishText(t, e, p1)
	if strings.Contains(refused, "# Handoff") || !strings.Contains(refused, "Full handoff: ship_status(item, full=true)") {
		t.Fatalf("refused:\n%s", refused)
	}
	buildPart(t, e, repo, p1, [][2]string{{"a.txt", "alpha\n"}}, [][2]string{{"AC1", "./check.sh a.txt alpha"}})
	_, out := finishText(t, e, p1)
	if strings.Contains(out, "# Handoff") || strings.Contains(out, "Nothing: start a new item") {
		t.Fatalf("no full handoff:\n%s", out)
	}
	for _, want := range []string{"Item " + p1 + " (part P1 of docs/shop.md): verified.", "Full handoff: ship_status(item, full=true)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	// A repeated finish of the finished part prints the same pointer.
	_, again := finishText(t, e, p1)
	if strings.Contains(again, "# Handoff") || !strings.Contains(again, "Full handoff: ship_status(item, full=true)") {
		t.Fatalf("repeat:\n%s", again)
	}
}

func TestM35TerminalPartNextActionIsTheSpecsNextStep(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	twoPartSpec(t, e, repo)
	p1, _ := startPartItem(t, e, repo)
	buildPart(t, e, repo, p1, [][2]string{{"a.txt", "alpha\n"}}, [][2]string{{"AC1", "./check.sh a.txt alpha"}})
	finishText(t, e, p1)
	h, _ := e.open(p1, false, false)
	next := NextAction(h.st, h.charter, "")
	if strings.Contains(next, "Nothing") || !strings.Contains(next, "ship_next(project="+repo+", spec=docs/shop.md)") {
		t.Fatalf("next: %s", next)
	}
	h.charter.Spec.PauseBetweenParts = true
	if next := NextAction(h.st, h.charter, ""); !strings.Contains(next, "/ship continue") || strings.Contains(next, "Nothing") {
		t.Fatalf("paused next: %s", next)
	}
}
