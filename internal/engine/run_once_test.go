package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/evidence"
)

// One run per command and version of the files. In the retest 85 of 193 runs
// repeated a command on files nobody had touched.

// countedRun is a run whose checks all call count.sh, which notes each start outside the
// repository; the returned function gives the starts since it was last called.
func countedRun(t *testing.T, charter string, role bool, parts ...obj) (*conductFx, func() int) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "starts")
	f := newConductWith(t, charter, role, parts, map[string]string{"count.sh": "#!/bin/sh\necho x >>" + log + "\nexec ./check.sh \"$@\"\n"})
	seen := 0
	return f, func() int {
		b, _ := os.ReadFile(log)
		n := strings.Count(string(b), "x")
		defer func() { seen = n }()
		return n - seen
	}
}

const countDone = `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[{"name":"alpha","command":"./count.sh a.txt alpha"}]%s}`

// shared is a part with one task whose three criteria have one check.
func shared(risk string) obj {
	p := twoParts()[0]
	c := "./count.sh a.txt alpha"
	p["tasks"] = []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", c, 1), ac("AC2", c, 1), ac("AC3", c, 1))}
	if risk != "" {
		p["risk"] = risk
	}
	return p
}

func ranOnce(t *testing.T, starts func() int, want int, what string) {
	t.Helper()
	if n := starts(); n != want {
		t.Fatalf("%s: the check started %d times, want %d", what, n, want)
	}
}

func TestM310TheLeadsCheckRunsOncePerVersionOfTheFiles(t *testing.T) {
	t.Parallel()
	f, starts := countedRun(t, fmt.Sprintf(countDone, ""), false, shared(""))
	if r := f.next(t, NextInput{}); r.Action != "do" {
		t.Fatalf("%+v", r)
	}
	item := partItem(t, f, "P1")
	if out, err := f.e.RunCriteria(ctx, item, "red"); err != nil || !strings.Contains(out, "has a valid RED") {
		t.Fatalf("%v\n%s", err, out)
	}
	ranOnce(t, starts, 1, "the failing run")
	st := stateOf(t, f.e, item)
	for _, c := range st.Criteria {
		if red := statusOf(st, c, "", nil).red; red == nil || red.Criterion != c.ID {
			t.Fatalf("%s has no RED of its own: %+v", c.ID, red)
		}
	}
	// A failing run is never the proof that the work is done, though the files are the same.
	if r := f.next(t, NextInput{Done: "T1"}); r.Action != "do" || !strings.Contains(r.Do, "Your checks fail") {
		t.Fatalf("%+v", r)
	}
	ranOnce(t, starts, 1, "done, with nothing written")
	write(t, f.repo, "a.txt", "alpha\n")
	if r := f.next(t, NextInput{Done: "T1"}); r.Action != "done" {
		t.Fatalf("%+v", r)
	}
	// Once for the Lead's done, whatever the number of criteria. Then SHIP ticks the task in
	// the plan file, which is a change to the project: once more for the finish, whose
	// result the charter's done check shares.
	ranOnce(t, starts, 2, "the Lead's done, the part's finish and the charter's done check")
	if n, runs := stateOf(t, f.e, item).ran(), len(stateOf(t, f.e, item).Runs); n != 4 || runs <= n {
		t.Fatalf("%d runs on the budget, %d results", n, runs)
	}
}

func TestM310TheBuildersCheckRunsOncePerVersionOfTheFiles(t *testing.T) {
	t.Parallel()
	f, starts := countedRun(t, parallelCharter, true, shared(""))
	r := f.next(t, NextInput{})
	pk := reTk.FindString(r.Invoke[0].Message)
	ranOnce(t, starts, 1, "SHIP's own look at the files before the work, for three criteria")
	if _, err := f.b.BuilderPacket(ctx, pk); err != nil {
		t.Fatal(err)
	}
	run := func(crit, purpose, want string) {
		t.Helper()
		out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: crit, Purpose: purpose})
		if err != nil || strings.Count(out, want) == 0 {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	run("AC1", "red", "valid RED")
	run("all", "red", "AC3 `./count.sh a.txt alpha`: fail (0/1 tests passed): valid RED")
	ranOnce(t, starts, 1, "the failing run, asked for twice")
	run("all", "green", "fail")
	ranOnce(t, starts, 1, "a failing run is no pass")
	f.writeAs(t, pk, "a.txt", "alpha\n")
	run("all", "green", "AC3 `./count.sh a.txt alpha`: pass (1/1 tests passed): GREEN")
	run("AC2", "green", "GREEN")
	ranOnce(t, starts, 1, "the passing run, asked for twice")
	f.writeAs(t, pk, "a.txt", "alpha beta\n")
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "x"}); err == nil || !strings.Contains(err.Error(), "no GREEN on your worktree as it is now") {
		t.Fatalf("a pass on other files: %v", err)
	}
	run("all", "green", "GREEN")
	ranOnce(t, starts, 1, "after a change")
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "x"}); err != nil {
		t.Fatal(err)
	}
	a := stateOf(t, f.e, partItem(t, f, "P1")).Crew.attempt(pk)
	n := 0
	for _, r := range a.Runs {
		if r.Reused == "" {
			n++
		}
	}
	if n != 4 {
		t.Fatalf("%d runs on the attempt's limit: %+v", n, a.Runs)
	}
	if r = f.next(t, NextInput{}); r.Action != "done" {
		t.Fatalf("%+v", r)
	}
	ranOnce(t, starts, 2, "once on the merged code, once in the checkout")
}

func TestM310FinishChecksAreReusedWhileTheReviewIsPending(t *testing.T) {
	t.Parallel()
	f, starts := countedRun(t, fmt.Sprintf(countDone, `,"review":"on"`), false, shared("sensitive"))
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	f.e.recordShipCall(mustPid(t, f.e, f.repo), &hookInput{ConversationID: "c2"}, "ship_next", nil, false)
	r := f.next(t, NextInput{Done: "T1", Disclosures: "none"})
	if r.Action != "invoke" || r.Invoke[0].Agent != "ship-reviewer" {
		t.Fatalf("%+v", r)
	}
	starts() // the check, and the runs that show it fails without the work
	pk := rePacketRef.FindString(r.Invoke[0].Message)
	if _, err := reviewer(f.e).ReviewPacketText(ctx, pk); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if r = f.next(t, NextInput{WaitS: 1}); r.Action != "wait" {
			t.Fatalf("%+v", r)
		}
	}
	if _, err := reviewer(f.e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "fine"}); err != nil {
		t.Fatal(err)
	}
	if r = f.next(t, NextInput{}); r.Action != "ask" || !strings.Contains(r.Ask, "(pass)") {
		t.Fatalf("%+v", r)
	}
	ranOnce(t, starts, 0, "nothing changed while the review was out")
	// A change counts at once: for the accept, and for the next finish.
	item := partItem(t, f, "P1")
	write(t, f.repo, "a.txt", "nothing\n")
	if _, err := owner(f.e).Decide(ctx, item, "review-accept", "", "fine"); err == nil {
		t.Fatal("accepted files nobody checked")
	}
	r = f.next(t, NextInput{})
	ranOnce(t, starts, 1, "after a change")
	if r.Action != "do" || !strings.Contains(r.Do, "is fail on the current snapshot") {
		t.Fatalf("%+v", r)
	}
	r = f.next(t, NextInput{})
	ranOnce(t, starts, 1, "a check that fails runs again at the next finish")
	if r.Action != "do" {
		t.Fatalf("%+v", r)
	}
}

// What must not be reused: another version of the files or another environment, a run that
// changed the files, an earlier pass that a later failure took back, and a RED as a GREEN.
func TestM310OnlyTheNewestPassOnTheseFilesIsReused(t *testing.T) {
	t.Parallel()
	red := evidence.Record{ID: "r", CommandKey: "k", Snapshot: "s", Env: "e", Purpose: "red", Criterion: "AC1", Verdict: evidence.Fail, Exit: 1, Source: "engine",
		Tests: evidence.Tests{Parsed: true, Selected: 1, Failed: 1}}
	pass := red
	pass.ID, pass.Purpose, pass.Verdict, pass.Exit, pass.Tests = "p", "done", evidence.Pass, 0, evidence.Tests{Parsed: true, Selected: 1}
	with := func(r evidence.Record, f func(*evidence.Record)) evidence.Record { f(&r); return r }
	fail := with(red, func(r *evidence.Record) { r.ID, r.Purpose = "f", "green" })
	for name, x := range map[string]struct {
		runs    []evidence.Record
		changed string
		red     bool
		want    string
	}{
		"a pass":                {[]evidence.Record{pass}, "", false, "p"},
		"a failing run":         {[]evidence.Record{red}, "", true, "r"},
		"a RED as a GREEN":      {[]evidence.Record{red}, "", false, ""},
		"a GREEN as a RED":      {[]evidence.Record{pass}, "", true, ""},
		"a failed GREEN as RED": {[]evidence.Record{fail}, "", true, ""},
		"taken back":            {[]evidence.Record{pass, fail}, "", false, ""},
		"other files":           {[]evidence.Record{with(pass, func(r *evidence.Record) { r.Snapshot = "s2" })}, "", false, ""},
		"another environment":   {[]evidence.Record{with(pass, func(r *evidence.Record) { r.Env = "e2" })}, "", false, ""},
		"another command":       {[]evidence.Record{with(pass, func(r *evidence.Record) { r.CommandKey = "k2" })}, "", false, ""},
		"it changed the files":  {[]evidence.Record{pass}, "p", false, ""},
		"not SHIP's run":        {[]evidence.Record{with(pass, func(r *evidence.Record) { r.Source = "lead" })}, "", false, ""},
		"a run to try it":       {[]evidence.Record{with(pass, func(r *evidence.Record) { r.Purpose = "check" })}, "", false, ""},
		"a setup step":          {[]evidence.Record{with(pass, func(r *evidence.Record) { r.Purpose = "setup" })}, "", false, ""},
		"without the work":      {[]evidence.Record{with(pass, func(r *evidence.Record) { r.Derived = derivedWeak })}, "", false, ""},
		"no test in it":         {[]evidence.Record{with(red, func(r *evidence.Record) { r.Tests = evidence.Tests{} })}, "", true, ""},
	} {
		got := ""
		if r := reusable(x.runs, map[string]bool{x.changed: true}, "k", "s", "e", x.red); r != nil {
			got = r.ID
		}
		if got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
}
