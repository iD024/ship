package engine

import (
	"regexp"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
)

// 0.3.10, round 4: the final report of the third shop run. Its records were right and
// what it said about them was not.

// sharedByABuilder is a part whose two criteria have one check and that a Builder built,
// taken to the final report.
func sharedByABuilder(t *testing.T) (*conductFx, NextResult) {
	t.Helper()
	p := twoParts()[0]
	c := "./check.sh a.txt alpha"
	p["accept"] = []string{"Items can be added", "Items can be removed"}
	p["tasks"] = []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", c, 1), ac("AC2", c, 2))}
	f := newConduct(t, parallelCharter, true, []obj{p})
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	return f, f.next(t, NextInput{})
}

// The finish runs a command once for all criteria that have it and records it for the
// first. The report looked for a run of each criterion's own and said NOT PROVEN.
func TestM310ReportProvesEveryCriterionOfASharedCheck(t *testing.T) {
	t.Parallel()
	f, d := sharedByABuilder(t)
	for _, re := range []string{`SPEC VERIFIED`, `P1 #1 ← AC1: `, `P1 #2 ← AC2: `} {
		if !regexp.MustCompile(re).MatchString(d.Report) {
			t.Fatalf("missing %q in:\n%s", re, d.Report)
		}
	}
	out, err := f.e.Handoff(ctx, partItem(t, f, "P1"))
	if err != nil {
		t.Fatal(err)
	}
	has(t, out, "GREEN AC1 (", "GREEN AC2 (")
}

// Only a pass on the files the part finished with is proof.
func TestM310ReportStillSaysNotProven(t *testing.T) {
	t.Parallel()
	f, _ := sharedByABuilder(t)
	item := partItem(t, f, "P1")
	for name, change := range map[string]func(s *State){
		"it failed after it had passed": func(s *State) {
			r := *provenBy(s, "AC2")
			r.ID, r.Verdict, r.Exit = "ev_LATER", evidence.Fail, 1
			s.Runs = append(s.Runs, r)
			s.RunSeq[r.ID] = 1 << 30
		},
		"it never ran":                     func(s *State) { s.Runs = nil },
		"it ran on other files only":       func(s *State) { s.LastFinish.Snapshot = "sn_other" },
		"its command was changed later":    func(s *State) { s.CriterionSeq["AC2"] = 1 << 30 },
		"the part has never been finished": func(s *State) { s.LastFinish = nil },
		"only the run without the part's code passed": func(s *State) {
			for i := range s.Runs {
				s.Runs[i].Derived = derivedWeak
			}
		},
	} {
		s := stateOf(t, f.e, item)
		if provenBy(s, "AC2") == nil {
			t.Fatal("proven before the change")
		}
		change(s)
		if r := provenBy(s, "AC2"); r != nil {
			t.Errorf("%s, and %s is still given as its proof", name, r.ID)
		}
	}
}

// A line that two criteria cover is proven by both or says which one is missing.
func TestM310ReportNamesTheCriterionThatIsMissing(t *testing.T) {
	t.Parallel()
	p := twoParts()[0]
	p["tasks"] = []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./check.sh a.txt alpha", 1), ac("AC2", "./lint.sh", 1))}
	f := newConduct(t, parallelCharter, true, []obj{p})
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha fixed\n"})
	st := stateOf(t, f.e, partItem(t, f, "P1"))
	v := f.e.specViewOf(st.Project, st.Spec)
	_, plan, _ := v.planFor(st)
	s := v.parts["P1"]
	s.LastFinish = &FinishResult{Snapshot: "sn_x"}
	_, rel, _ := within(s.Root, "")
	s.Runs = []evidence.Record{{ID: "ev_A", Source: "engine", Criterion: "AC1", Purpose: "green", Snapshot: "sn_x", Verdict: evidence.Pass, CommandKey: evidence.CommandKey("./check.sh a.txt alpha", rel)}}
	s.RunSeq["ev_A"] = 1 << 30
	has(t, specAudit(v, plan, policy.Charter{}, "P1", s.LastFinish, nil), "P1 #1 ← AC1, AC2 NOT PROVEN: ")
}

// The plan listed the handover part third and it was built last; the report quoted the
// checks of the plan's last part as the current ones.
func TestM310ReportQuotesTheChecksOfThePartBuiltLast(t *testing.T) {
	t.Parallel()
	ps := twoParts()
	delete(ps[1], "depends_on")
	ps[0]["depends_on"] = []string{"P2"}
	f := newConduct(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[{"name":"beta","command":"./check.sh b.txt beta"}]}`, false, ps)
	r := f.next(t, NextInput{})
	if !strings.HasPrefix(r.Step, "P2 ") {
		t.Fatalf("P2 comes first: %+v", r)
	}
	write(t, f.repo, "b.txt", "beta\n")
	if r = f.next(t, NextInput{Done: "T1"}); !strings.HasPrefix(r.Step, "P1 ") {
		t.Fatalf("%+v", r)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	d := f.next(t, NextInput{Done: "T1"})
	line := func(part string) string {
		for _, l := range stateOf(t, f.e, partItem(t, f, part)).LastFinish.Proof {
			if s, ok := strings.CutPrefix(l, "done check beta: pass on current snapshot "); ok {
				return s
			}
		}
		t.Fatalf("%s has no done check", part)
		return ""
	}
	has(t, d.Report, "done check beta: pass on the files of P1, the part finished last "+line("P1"))
	if strings.Contains(d.Report, line("P2")) {
		t.Fatalf("P2's run is not the current one:\n%s", d.Report)
	}
}

// Where a check first passed follows the order the parts were built in as well.
func TestM310FirstPassFollowsTheOrderBuilt(t *testing.T) {
	t.Parallel()
	ps := twoParts()
	delete(ps[1], "depends_on")
	ps[0]["depends_on"] = []string{"P2"}
	f := newConduct(t, `{"schema":"ship.charter/1","preset":"none"}`, false, ps)
	f.next(t, NextInput{})
	write(t, f.repo, "b.txt", "beta\n")
	f.next(t, NextInput{Done: "T1"})
	write(t, f.repo, "a.txt", "alpha\n")
	f.next(t, NextInput{Done: "T1"})
	st := stateOf(t, f.e, partItem(t, f, "P1"))
	v := f.e.specViewOf(st.Project, st.Spec)
	_, plan, _ := v.planFor(st)
	plan.DoneChecks = []spec.DoneCheck{{Name: "beta", Command: "./check.sh b.txt beta"}}
	for _, id := range []string{"P1", "P2"} { // both parts have a pass of it
		s := v.parts[id]
		key, _ := ratchetKey(s.Root, plan.DoneChecks[0])
		s.Runs = append(s.Runs, evidence.Record{ID: "ev_" + id, Source: "engine", Verdict: evidence.Pass, CommandKey: key})
	}
	if fp := v.firstPasses(plan, st.run()); len(fp) != 1 || fp[0].Part != "P2" {
		t.Fatalf("%+v", fp)
	}
}

// The third run ended "not reviewed" and the owner had not been told before the yes that
// it would, nor that this was a default and not a setting of theirs.
func TestM310ThePlanSaysWhichPartsAreReviewed(t *testing.T) {
	t.Parallel()
	part := func(id, risk, file string) obj {
		p := barePart("grep -q alpha " + file)
		p["id"], p["risk"] = id, risk
		p["tasks"] = []obj{ptask("T"+id[1:], "Alpha", []string{file}, ac("AC1", "grep -q alpha "+file, 1))}
		return p
	}
	routine, standard := part("P1", "routine", "a.txt"), part("P2", "standard", "b.txt")
	named, byPath := part("P3", "sensitive", "c.txt"), part("P4", "routine", ".github/workflows/ci.yml")
	for name, c := range map[string]struct {
		charter string
		parts   []obj
		want    []string
		not     string
	}{
		"no setting": {"", []obj{routine, standard, named, byPath}, []string{
			"P3 and P4 get an independent review, and then need the owner's OK.",
			`P2 won't be reviewed and ends as "checked", not "verified", because standard parts aren't reviewed by default. To have it reviewed, make a file .ship/charter.json with {"review": "on"} in it before your yes.`,
			`The routine parts aren't reviewed: they end as "verified" when their checks pass.`}, ""},
		"turned off": {`{"schema":"ship.charter/1","review":"off"}`, []obj{routine, standard}, []string{"No part gets an independent review.", `because .ship/charter.json has "review": "off". To have it reviewed, put "review": "on" in .ship/charter.json before your yes.`}, "by default"},
		"turned on":  {`{"schema":"ship.charter/1","review":"on"}`, []obj{routine, standard, named}, []string{"P2 and P3 get an independent review; P3 then needs the owner's OK too."}, "won't be reviewed"},
		"routine":    {"", []obj{routine}, []string{`No part gets an independent review: all are routine and end as "verified" when their checks pass.`}, "charter.json before"},
	} {
		repo := bareSpec(t)
		if c.charter != "" {
			write(t, repo, ".ship/charter.json", c.charter)
		}
		e := fastConduct(newEngine(t, connectedHome(t, Version)))
		intake := bareIntake(t, e, repo, c.parts...)
		if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
			t.Fatal(name, err)
		}
		ask := intakeNext(stateOf(t, e, intake))
		has(t, ask, c.want...)
		if c.not != "" && strings.Contains(ask, c.not) {
			t.Fatalf("%s: says %q:\n%s", name, c.not, ask)
		}
	}
}

// What the plan tells the owner to do works, also in a folder without git and charter.
func TestM310ReviewsTurnedOnBeforeTheYes(t *testing.T) {
	noGitIdentity(t)
	repo := bareSpec(t)
	e := fastConduct(newEngine(t, connectedHome(t, Version)))
	p := barePart("grep -q alpha a.txt")
	p["risk"] = "standard"
	intake := bareIntake(t, e, repo, p)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	write(t, repo, ".ship/charter.json", `{"review": "on"}`)
	yes(t, e, intake)
	if r, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil || r.Status != StAnswered {
		t.Fatalf("finish: %v %+v", err, r)
	}
	inNewConversation(e)
	f := &conductFx{e: e, repo: repo}
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	if r = f.next(t, NextInput{}); r.Action != "invoke" || r.Invoke[0].Agent != "ship-reviewer" {
		t.Fatalf("the standard part must be reviewed now: %+v", r)
	}
	if st := stateOf(t, e, partItem(t, f, "P1")); st.Risk != "standard" || finished(st) {
		t.Fatalf("risk %s, status %s", st.Risk, st.Status)
	}
}

func TestM310ReportSaysWhyAPartWasNotReviewed(t *testing.T) {
	t.Parallel()
	for charter, want := range map[string]string{
		`{"schema":"ship.charter/1","preset":"none"}`:                "Standard parts aren't reviewed by default.",
		`{"schema":"ship.charter/1","preset":"none","review":"off"}`: `.ship/charter.json has "review": "off".`,
	} {
		p := twoParts()[0]
		p["risk"] = "standard"
		f := newConduct(t, charter, false, []obj{p})
		f.next(t, NextInput{})
		write(t, f.repo, "a.txt", "alpha\n")
		d := f.next(t, NextInput{Done: "T1"})
		has(t, d.Report, "SPEC CHECKED, NOT REVIEWED. Every part's checks passed, but P1 had no independent review. "+want)
		proof := strings.Join(stateOf(t, f.e, partItem(t, f, "P1")).LastFinish.Proof, "\n")
		if byDefault := !strings.Contains(charter, `"off"`); byDefault == strings.Contains(proof, `"off"`) {
			t.Fatalf("%s\n%s", charter, proof)
		}
	}
}

// "The page looks tidy" was given as proven by a test that read the CSS file.
func TestM310LinesForTheOwnersEyes(t *testing.T) {
	t.Parallel()
	for _, l := range []string{
		"On a phone 360 pixels wide, the cards sit in one column, nothing scrolls sideways and the page looks tidy.",
		"The logo looks friendly", "The layout is visually balanced", "The form feels simple", "The text is easy to read on a phone",
		"The page looks clean and modern.", "The empty state is pleasant", "The menu is intuitive",
	} {
		if !needsEyes(l) {
			t.Errorf("a person must judge: %q", l)
		}
	}
	for _, l := range []string{
		"When npm run import runs on the supplied files, site/data/plants.json contains 13 plants and site/img/ contains 12 images.",
		"When the quantity would go above the plant's stock, it stays at the stock level.",
		"The total is the subtotal plus the delivery fee.",
		"On a phone 360 pixels wide, the cards sit in one column and nothing scrolls sideways.",
		"When an id is given, it looks up the plant.", "The date looks like 2026-12-24.", "When the build is done, git status is clean.",
		"The cache is clean after a restart.", "The first run is fine without a network.", "The heading appears right after the logo.",
		"The contrast of all text is at least 4.5:1.", "When the name is too long, it appears in full in the title.",
		"The error looks the same on both pages.", "It returns a good match first.", "npm run lint prints \"All good\".",
		"The page shows \"Looks good!\" after saving.", "`go mod tidy` leaves go.mod unchanged.", "The form shows 'This is easy to use'.",
	} {
		if needsEyes(l) {
			t.Errorf("a check can judge: %q", l)
		}
	}
}

func TestM310ReportListsWhatNeedsTheOwnersEyes(t *testing.T) {
	t.Parallel()
	p := twoParts()[0]
	p["accept"] = []string{"When an item is added, the list shows it", "On a phone the list looks tidy", "The logo is the right one"}
	p["tasks"] = []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./check.sh a.txt alpha", 1, 2))}
	repo := partsRepo(t, parallelCharter, true)
	e := fastConduct(newEngine(t, t.TempDir()))
	intake, _ := specIntake(t, e, repo)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, []obj{p}), Context: []string{"S2"}, Manual: []int{3}}); err != nil {
		t.Fatal(err)
	}
	designAndYes(t, e, intake)
	if r, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil || r.Status != StAnswered {
		t.Fatalf("finish intake: %v %+v", err, r)
	}
	inNewConversation(e)
	f := &conductFx{e: e, repo: repo}
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	d := f.next(t, NextInput{})
	for _, re := range []string{`SPEC VERIFIED`, `P1 #1 ← AC1: `, `P1 #2 ← needs your eyes; AC1 passed: On a phone the list looks tidy\n`, `P1 #3 ← needs your eyes: The logo is the right one\n`,
		`Needs your eyes \(a test can't judge these\):\n- P1 #2: On a phone the list looks tidy\n- P1 #3: The logo is the right one\n`} {
		if !regexp.MustCompile(re).MatchString(d.Report) {
			t.Fatalf("missing %q in:\n%s", re, d.Report)
		}
	}
	if strings.Contains(d.Report, "NOT PROVEN") || strings.Count(d.Report, "Needs your eyes") != 1 {
		t.Fatal(d.Report)
	}
	has(t, d.Next, "needs their eyes")
}

// The runs of a part are all of them: a Builder's own were left out of the spec's table.
