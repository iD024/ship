package engine

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/spec"
)

// 0.3.5 fix: a client that can't send objects in an array may send each element, or the
// whole array, as a JSON string. Both decode; unknown fields are still refused.
func TestM35StrictJSONAcceptsEncodedElements(t *testing.T) {
	want := []spec.DoneCheck{{Name: "test", Command: "flutter test"}, {Name: "lint", Command: "flutter analyze"}}
	for _, raw := range []string{
		`[{"name":"test","command":"flutter test"},{"name":"lint","command":"flutter analyze"}]`,
		`["{\"name\":\"test\",\"command\":\"flutter test\"}","{\"name\":\"lint\",\"command\":\"flutter analyze\"}"]`,
		`"[{\"name\":\"test\",\"command\":\"flutter test\"},{\"name\":\"lint\",\"command\":\"flutter analyze\"}]"`,
	} {
		var got []spec.DoneCheck
		if err := strictJSON(json.RawMessage(raw), &got); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
			t.Fatalf("%s: got %+v", raw, got)
		}
	}
	for _, raw := range []string{`["{\"name\":\"t\",\"command\":\"x\",\"bogus\":1}"]`, `[true]`, `"not json"`} {
		var got []spec.DoneCheck
		if err := strictJSON(json.RawMessage(raw), &got); err == nil {
			t.Fatalf("%s: accepted %+v", raw, got)
		}
	}
}

// 0.3.5 fix: `ship record` run through ship_run was refused because the MCP session
// held the item's lease. ship_run now hands its session to the command
// (SHIP_SESSION), and a CLI with that session writes as the same holder.
func TestM35RunHandsItsSessionToTheCommand(t *testing.T) {
	repo, home := fixture(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "build", "routine")
	out := run(t, e, item, `echo "session=$SHIP_SESSION"`, "explore", "")
	if !strings.Contains(out.Tail, "session="+e.Session) {
		t.Fatalf("command didn't get the session:\n%s", out.Tail)
	}
	// The same session from another process (the CLI) records while e holds the lease.
	cli := New(home, "lead")
	cli.Session = e.Session
	if _, err := cli.Record(ctx, RecordInput{Item: item, Kind: "note", Text: "from ship record"}); err != nil {
		t.Fatalf("same session refused: %v", err)
	}
	// Any other session is still refused.
	other := New(home, "lead")
	var held *record.LeaseHeldError
	if _, err := other.Record(ctx, RecordInput{Item: item, Kind: "note", Text: "x"}); !errors.As(err, &held) {
		t.Fatalf("other session: %v", err)
	}
	// And e keeps writing after the CLI did.
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "note", Text: "back in MCP"}); err != nil {
		t.Fatalf("holder after CLI write: %v", err)
	}
}

// 0.3.5 fix: a Builder whose check writes tool output (.dart_tool/, build/) and a
// lockfile is accepted: the output is ignored, and the lockfile belongs to the task
// that writes its manifest. Another task's stray lockfile is still refused.
func TestM35BuilderReportIgnoresToolOutput(t *testing.T) {
	repo, home := crewRepo(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "build", "standard")
	tasks := []Task{
		{ID: "t1", Title: "Scaffold", Criteria: []string{"AC1"}, Writes: []string{"a.txt", "pubspec.yaml"}},
		{ID: "t2", Title: "Beta", Criteria: []string{"AC2"}, Writes: []string{"b.txt"}},
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crewCriteria(), Tasks: tasks}); err != nil {
		t.Fatal(err)
	}
	pk := issuePackets(t, e, item)
	b := New(home, ActorBuilder)
	tool := func(wt string) { // what `flutter test` leaves behind
		for f, s := range map[string]string{".dart_tool/package_config.json": "{}", "build/unit_test_assets/x": "gen", "pubspec.lock": "packages: {}\n"} {
			write(t, wt, f, s)
		}
	}
	p := pk["t1"]
	wt := taskWorktree(repo, item, "t1")
	b.BuilderPacket(ctx, p)
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC1", Purpose: "red"})
	b.BuilderWrite(ctx, p, "pubspec.yaml", "name: app\n")
	b.BuilderWrite(ctx, p, "a.txt", "alpha\n")
	tool(wt)
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC1"})
	write(t, wt, ".dart_tool/package_config.json", `{"changed":true}`) // the cache moves on after the run
	out, err := b.BuilderReport(ctx, BuilderReportInput{Packet: p, Summary: "scaffold"})
	if err != nil || !strings.Contains(out, "Report accepted for t1") {
		t.Fatalf("t1: %s %v", out, err)
	}
	h, _ := e.open(item, false, false)
	if got := strings.Join(h.st.Crew.Current("t1").Report.Files, ","); got != "a.txt,pubspec.lock,pubspec.yaml" {
		t.Fatalf("t1 files %s", got)
	}

	p = pk["t2"]
	wt = taskWorktree(repo, item, "t2")
	b.BuilderPacket(ctx, p)
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC2", Purpose: "red"})
	b.BuilderWrite(ctx, p, "b.txt", "beta\n")
	write(t, wt, ".dart_tool/package_config.json", "{}")
	write(t, wt, "pubspec.lock", "packages: {}\n")
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC2"})
	if _, err := b.BuilderReport(ctx, BuilderReportInput{Packet: p, Summary: "beta"}); err == nil || !strings.Contains(err.Error(), "Files outside this task: pubspec.lock") || strings.Contains(err.Error(), ".dart_tool") {
		t.Fatalf("t2: %v", err)
	}
}

// 0.3.5 fix: on ship-bench, ship_start(spec) said "3/3 parts done, verified" after a
// commit had deleted the app, and the Lead told the user it was built. A complete spec
// whose files are gone from the checkout says so and names the commit that removed them.
func TestM35CompleteSpecNoticesDeletedCode(t *testing.T) {
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	for _, id := range []string{"p1", "p2", "p3"} {
		b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
		if err != nil {
			t.Fatal(err)
		}
		item := reItem.FindString(b)
		write(t, repo, "src/"+id+".txt", id+"\n")
		if r := verifyPart(t, e, item); r.Status != StVerified && r.Status != StChecked {
			t.Fatalf("%s: %+v", id, r)
		}
	}
	sh(t, repo, "git add -A && git commit -qm 'build the shop'")
	msg, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.Contains(msg, "spec is complete") || strings.Contains(msg, "missing") {
		t.Fatalf("intact: %v\n%s", err, msg)
	}
	sh(t, repo, "git rm -q -r src && git commit -qm 'chore: start over'")
	msg, err = e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"3/3 parts done", "3 of the 3 files", "src/p1.txt", "chore: start over", "replan=true), a fresh plan whose parts start again at P1"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("missing %q in:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "Tell the user what was built") {
		t.Fatalf("still reports it as built:\n%s", msg)
	}
}

// 0.3.5 fix (second ship-bench run): Gemini copied the shorthand of the intake's
// instruction (parts=[{id:"P1",title,goal,…}]) into its arguments, and 8 records were
// refused before it wrote real JSON. The examples SHIP shows are valid JSON that the
// engine accepts as they are.
func TestM35IntakeExamplesAreValidJSON(t *testing.T) {
	s := &State{SpecSrc: &specSource{Bytes: 1000}}
	for name, text := range map[string]string{"next": intakeNext(s), "format": spec.Format} {
		i := strings.Index(text, `parts=[`)
		if i < 0 {
			t.Fatalf("%s: no parts example:\n%s", name, text)
		}
		var parts []spec.Part
		d := json.NewDecoder(strings.NewReader(text[i+len("parts="):]))
		d.DisallowUnknownFields()
		if err := d.Decode(&parts); err != nil || len(parts) != 1 || len(parts[0].Tasks) != 1 || len(parts[0].Tasks[0].Criteria) != 1 {
			t.Fatalf("%s: example isn't valid JSON for spec.Part (%v):\n%s", name, err, text)
		}
	}
}

// A refusal for arguments that arrived as bare strings or true says the call's JSON was
// malformed, instead of only quoting Go's decoder.
func TestM35MalformedSpecArgsSayWhy(t *testing.T) {
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	for _, raw := range []string{`["{command:","name:","npm test","}"]`, `[true]`} {
		_, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", DoneChecks: json.RawMessage(raw)})
		if err == nil || !strings.Contains(err.Error(), "not JSON objects") {
			t.Fatalf("%s: %v", raw, err)
		}
	}
}

// The intake records its design before it asks, so the one message the user sees shows
// the proposed design and plan with the questions, and "just build it" can be the yes.
func TestM35IntakeAsksWithTheProposedDesign(t *testing.T) {
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	recordSpec(t, e, item, shopParts, []string{"S2"}, shopQuestion)
	if next := intakeNext(intakeState(t, e, item)); !strings.HasPrefix(next, "Record the design now") {
		t.Fatalf("design comes before the questions:\n%s", next)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	next := intakeNext(intakeState(t, e, item))
	for _, want := range []string{"proposed design and plan", "docs/ship/shop-design.md", "docs/ship/shop-plan.md", "Q1", "just build it", "no ref"} {
		if !strings.Contains(next, want) {
			t.Fatalf("missing %q in:\n%s", want, next)
		}
	}
	// "just build it": the answer, then the same words as the yes, then finish.
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: "Q1", Text: "just build it"}); err != nil {
		t.Fatal(err)
	}
	yes(t, e, item)
	if r := finish(t, e, item); r.Status != StAnswered {
		t.Fatalf("%+v", r)
	}
}

// The ship-bench "fresh start" resumed an empty intake from an earlier conversation
// (its finish had been refused and the Lead had moved on). An intake with nothing in it
// whose session is gone is closed and a new one starts; one with a plan, or one held by
// this session, is resumed.
func TestM35StaleEmptyIntakeIsReplaced(t *testing.T) {
	repo := specRepo(t)
	home := t.TempDir()
	old := newEngine(t, home)
	stale, _ := specIntake(t, old, repo)
	if _, err := old.Record(ctx, RecordInput{Item: stale, Kind: "blocker", Text: "tool schema bug"}); err != nil {
		t.Fatal(err)
	}
	// The same session asking again resumes it.
	if b, _ := old.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"}); reItem.FindString(b) != stale {
		t.Fatalf("same session:\n%s", b)
	}
	expire(t, old, stale)
	e := newEngine(t, home)
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	fresh := reItem.FindString(b)
	if fresh == stale || !strings.Contains(b, "Closed "+stale) {
		t.Fatalf("not replaced:\n%s", b)
	}
	if st := intakeState(t, e, stale); st.Status != StCancelled {
		t.Fatalf("old intake %s", st.Status)
	}
	// An intake with a plan is work: a new session resumes it.
	recordSpec(t, e, fresh, shopParts, []string{"S2"}, shopQuestion)
	expire(t, e, fresh)
	e2 := newEngine(t, home)
	if b, _ := e2.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"}); reItem.FindString(b) != fresh {
		t.Fatalf("planned intake not resumed:\n%s", b)
	}
}

// expire ends e's lease on item, as a closed conversation's would after 30 minutes.
func expire(t *testing.T, e *Engine, item string) {
	t.Helper()
	h, err := e.open(item, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.log.Release(h.w); err != nil {
		t.Fatal(err)
	}
}

// 0.3.5 fix (third ship-bench run): "build again from scratch" after the code was deleted
// replanned with parts P4–P6, because a kept id kept its finished item. A replan while the
// built files are gone is a fresh plan: earlier parts don't carry over, ids restart at P1.
func TestM35ReplanAfterDeletedCodeStartsFresh(t *testing.T) {
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	for _, id := range []string{"p1", "p2", "p3"} {
		b, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
		write(t, repo, "src/"+id+".txt", id+"\n")
		verifyPart(t, e, reItem.FindString(b))
	}
	sh(t, repo, "git add -A && git commit -qm build && git rm -q -r src && git commit -qm 'start over'")
	if msg, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"}); strings.Contains(msg, "new part ids") || !strings.Contains(msg, "replan=true") {
		t.Fatalf("notice:\n%s", msg)
	}
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Replan: true})
	if err != nil {
		t.Fatal(err)
	}
	intake := reItem.FindString(b)
	if !strings.Contains(b, "Fresh plan") || strings.Contains(b, "Previous plan") {
		t.Fatalf("fresh intake:\n%s", b)
	}
	recordSpec(t, e, intake, shopParts, []string{"S2"}, []obj{{"id": "Q1", "text": "Max items?", "line": 8, "assume": "ten"}})
	designAndYes(t, e, intake)
	r, handoff, err := e.Finish(ctx, FinishInput{Item: intake})
	if err != nil || r.Status != StAnswered {
		t.Fatalf("%v %+v", err, r)
	}
	if out := RenderFinish(r, handoff); strings.Contains(out, "verified") {
		t.Fatalf("old parts carried over:\n%s", out)
	}
	c, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.Contains(c, "Spec part P1 of docs/shop.md (0/3 parts done)") {
		t.Fatalf("%v\n%s", err, c)
	}
}

// 0.3.5 fix (third ship-bench run): every check ran ./gradlew, which didn't exist, and
// Builders can't make it (they write text files only: no generator commands, no binary
// wrapper jar, no executable bit). The Builder's RED was a "command not found", and the
// Lead dropped the crew. ship_wave now refuses to start until the checks' scripts exist
// and are executable, and says how to make them.
func TestM35WaveNeedsTheChecksScripts(t *testing.T) {
	repo := crewRepoWithRole(t)
	crit := []Criterion{{ID: "AC1", Expect: "a.txt says alpha", Check: "./gradlew :app:testDebugUnitTest --tests A", ExpectRed: true}, crewCriteria()[1]}
	tasks := []Task{{ID: "t1", Title: "Alpha", Criteria: []string{"AC1"}, Writes: []string{"a.txt", "gradlew"}}, crewTasks()[1]}
	f := newCrew(t, repo, crit, tasks)
	_, err := f.e.Wave(ctx, WaveInput{Item: f.item})
	if err == nil || !strings.Contains(err.Error(), "./gradlew") || !strings.Contains(err.Error(), "gradle wrapper") {
		t.Fatalf("want a refusal naming ./gradlew: %v", err)
	}
	write(t, repo, "gradlew", "#!/bin/sh\nexec ./check.sh a.txt alpha\n") // not executable yet
	if _, err := f.e.Wave(ctx, WaveInput{Item: f.item}); err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Fatalf("non-executable script: %v", err)
	}
	sh(t, repo, "chmod +x gradlew")
	if out := f.wave(t, WaveInput{}); !strings.Contains(out, "Wave 1 of 1 started") {
		t.Fatalf("%s", out)
	}
}

// 0.3.5 fix (ship-bench P7): the regression guard reran the checks of P1–P3, parts of an
// older plan whose code had been deleted, and refused P7 for 9 missing test files. Only
// parts of the current plan are guarded.
func TestM35GuardOnlyCurrentPlanParts(t *testing.T) {
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	b, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	p1 := reItem.FindString(b)
	write(t, repo, "src/p1.txt", "p1\n")
	setCriterion(t, e, p1, Criterion{ID: "AC1", Expect: "p1 exists", Check: "grep -q p1 src/p1.txt"})
	run(t, e, p1, "grep -q p1 src/p1.txt", "green", "AC1")
	if r := finish(t, e, p1); r.Status != StVerified && r.Status != StChecked {
		t.Fatalf("p1 %+v", r)
	}
	// A new plan (another stack) without P1; P1's code changes beyond its check.
	write(t, repo, "src/p1.txt", "rewritten\n")
	r, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Replan: true})
	if err != nil {
		t.Fatal(err)
	}
	intake := reItem.FindString(r)
	recordSpec(t, e, intake, []obj{{"id": "P4", "title": "Cart again", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"}}},
		[]string{"S2"}, []obj{{"id": "Q1", "text": "Max items?", "line": 8, "assume": "ten"}})
	designAndYes(t, e, intake)
	if res, _, err := e.Finish(ctx, FinishInput{Item: intake}); err != nil || res.Status != StAnswered {
		t.Fatalf("%v %+v", err, res)
	}
	c, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	p4 := reItem.FindString(c)
	if res := verifyPart(t, e, p4); res.Status != StVerified && res.Status != StChecked {
		t.Fatalf("P4 refused for a part of the old plan: %+v", res.Missing)
	}
}

// 0.3.5 fix (ship-bench P4 and P7): both parts lost their crew because the first task
// needed a command (gradle wrapper, flutter create, removing leftovers) that Builders
// can't run, and the Lead's only way out was solo=true, which takes the whole part. The
// crew's start line says that setup is the Lead's, before ship_wave.
func TestM35CrewStartSaysSetupIsTheLeads(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	for _, c := range crewCriteria() {
		run(t, f.e, f.item, c.Check, "red", c.ID)
	}
	n := NextAction(f.state(t), policyOf(t, f.repo), "")
	for _, want := range []string{"start the crew: ship_wave", "flutter create", "before ship_wave", "solo"} {
		if !strings.Contains(n, want) {
			t.Fatalf("missing %q in:\n%s", want, n)
		}
	}
}
