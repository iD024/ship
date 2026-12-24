package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/diagnose"
	"github.com/iD024/ship/internal/trace"
)

// busyRun is a run like the one whose bundle stopped half-way: thousands of rows that all
// differ, a warning now and then, and a day later the end.
func busyRun(runs, warnEvery int) *diagnose.Input {
	t0 := time.Date(2026, 12, 20, 18, 30, 0, 0, time.UTC)
	in := &diagnose.Input{Root: "/nonexistent", Scope: "spec docs/spec.md", Items: []diagnose.Item{{ID: "it_1", Status: "building"}}}
	add := func(at time.Time, l trace.Line) {
		l.TS, l.Item = at, "it_1"
		in.Lines = append(in.Lines, diagnose.Line{Line: l})
	}
	word := func(i int) string { return strings.Repeat(string(rune('a'+i%26)), 3+i%7) + string(rune('a'+i/26%26)) }
	add(t0, trace.Line{Kind: "call", Tool: "ship_start", AnswerFirst: "THE-START"})
	for i := 0; i < runs; i++ {
		at := t0.Add(time.Duration(i+1) * 10 * time.Second)
		id, cmd := fmt.Sprintf("run_%d", i), "npx vitest run components/"+word(i)+".test.tsx"
		add(at, trace.Line{Kind: "run", Event: "start", RunID: id, Command: cmd})
		add(at.Add(time.Second), trace.Line{Kind: "run", Event: "end", RunID: id, Command: cmd, Text: "pass", MS: 900})
		if warnEvery > 0 && i%warnEvery == 0 {
			add(at.Add(2*time.Second), trace.Line{Kind: "git", Event: "refused", Error: true, Text: "WARNING-" + word(i) + fmt.Sprint(i)})
		}
	}
	add(t0.Add(43*time.Hour), trace.Line{Kind: "gate", Event: "finish", Decision: "verified THE-END"})
	return in
}

func timelineOf(t *testing.T, bundle string) string {
	t.Helper()
	i := strings.Index(bundle, "## Timeline")
	if i < 0 {
		t.Fatal("no timeline")
	}
	return bundle[i:]
}

func TestM310BundleKeepsStartEndAndEveryWarning(t *testing.T) {
	out := bundleText("/nonexistent", busyRun(1500, 100))
	if len(out) > bundleMax {
		t.Fatalf("bundle %d bytes", len(out))
	}
	tl := timelineOf(t, out)
	for _, w := range []string{"THE-START", "THE-END", "components/aaaa.test.tsx"} {
		if !strings.Contains(tl, w) {
			t.Fatalf("%s is missing from the timeline:\n%s", w, tl[max(0, len(tl)-600):])
		}
	}
	if n := strings.Count(tl, "WARNING-"); n != 15 {
		t.Fatalf("want all 15 warnings, got %d", n)
	}
	if strings.Contains(tl, "truncated") {
		t.Fatal("the timeline was cut")
	}
	if !strings.Contains(tl, "Shortened to fit") || !strings.Contains(tl, "ship timeline") {
		t.Fatalf("a shortened timeline says so and where the whole one is:\n%s", tl[:600])
	}
	if !strings.Contains(tl, "runs passed") {
		t.Fatal("folded rows are counted")
	}
}

// More warnings than fit: repeats become one line with a count, still nothing cut silently.
func TestM310BundleFoldsRepeatedWarnings(t *testing.T) {
	in := busyRun(1500, 0)
	t0 := in.Lines[0].TS
	for i := 0; i < 1200; i++ {
		in.Lines = append(in.Lines, diagnose.Line{Line: trace.Line{TS: t0.Add(time.Duration(i)*10*time.Second + 5*time.Second), Item: "it_1", Kind: "git", Event: "refused", Error: true,
			Text: fmt.Sprintf("object %d is missing: %s", i, strings.Repeat("the same long reason ", 5))}})
	}
	out := bundleText("/nonexistent", in)
	tl := timelineOf(t, out)
	if len(out) > bundleMax || !strings.Contains(tl, "THE-START") || !strings.Contains(tl, "THE-END") {
		t.Fatalf("%d bytes, start %v end %v", len(out), strings.Contains(tl, "THE-START"), strings.Contains(tl, "THE-END"))
	}
	if !strings.Contains(tl, "similar") {
		t.Fatal("repeated warnings are not folded")
	}
}

// Even when nothing folds, the middle goes, with a line that says what is left out.
func TestM310BundleNeverCutsSilently(t *testing.T) {
	out := bundleText("/nonexistent", busyRun(2500, 1))
	tl := timelineOf(t, out)
	if len(out) > bundleMax || !strings.Contains(tl, "THE-START") || !strings.Contains(tl, "THE-END") {
		t.Fatalf("%d bytes, start %v end %v", len(out), strings.Contains(tl, "THE-START"), strings.Contains(tl, "THE-END"))
	}
	if !strings.Contains(tl, "left out") {
		t.Fatal("the cut is not named")
	}
}

func TestM310TruncatedSectionSaysHowMuch(t *testing.T) {
	s := truncateBytes(strings.Repeat("0123456789\n", 100), 300, false)
	if len(s) > 300 || !strings.Contains(s, "more lines") {
		t.Fatalf("%q", s)
	}
}

// A test that is written first has to fail. Listed among the real failures (run 3), it made a
// healthy part look broken.
func TestM310BundleKeepsExpectedFailuresApart(t *testing.T) {
	in := &diagnose.Input{Root: "/nonexistent", Items: []diagnose.Item{{ID: "it_1", Part: "P1"}, {ID: "it_3", Part: "P3"}}, Failures: []diagnose.Failure{
		{Item: "it_3", Command: "node --test test/search.test.js", Criterion: "AC3", Purpose: "red", Verdict: "error", Exit: 1, Tail: "ERR_MODULE_NOT_FOUND site/js/search.js"},
		{Item: "it_1", Command: "npm run typecheck", Criterion: "AC4", Purpose: "green", Verdict: "fail", Exit: 2, Tail: "error TS2591: Cannot find name 'process'"},
		{Item: "it_1", Command: "npm run check-data", Purpose: "done", Verdict: "fail", Exit: 1, Tail: "Cannot find module"},
	}}
	sec := bundleSection(t, bundleText("/nonexistent", in), "Failing run output")
	real, expected, ok := strings.Cut(sec, "### Expected to fail")
	if !ok {
		t.Fatalf("no part for expected failures:\n%s", sec)
	}
	for _, w := range []string{"P1", "npm run typecheck", "check of AC4", "exit 2", "TS2591", "npm run check-data", "done check"} {
		if !strings.Contains(real, w) {
			t.Errorf("real failures lack %q:\n%s", w, real)
		}
	}
	if strings.Contains(real, "search.test.js") || !strings.Contains(expected, "P3 AC3") || !strings.Contains(expected, "search.test.js") || strings.Contains(expected, "typecheck") {
		t.Errorf("mixed up:\n%s", sec)
	}
	in.Failures = in.Failures[:1]
	if sec := bundleSection(t, bundleText("/nonexistent", in), "Failing run output"); !strings.HasPrefix(sec, "No check failed that should have passed.") {
		t.Errorf("%s", sec)
	}
	in.Failures = nil
	if sec := bundleSection(t, bundleText("/nonexistent", in), "Failing run output"); strings.TrimSpace(sec) != "(none)" {
		t.Errorf("%q", sec)
	}
}

func bundleSection(t *testing.T, bundle, title string) string {
	t.Helper()
	_, rest, ok := strings.Cut(bundle, "## "+title+"\n\n")
	if !ok {
		t.Fatalf("no section %s", title)
	}
	body, _, _ := strings.Cut(rest, "\n\n## ")
	return body
}

// "ship 0.3.10" was true of four different builds in one week.
func TestM310BundleNamesTheBuild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	sec := bundleSection(t, bundleText("/nonexistent", &diagnose.Input{}), "Versions")
	if want := fmt.Sprintf("sha256 %x", sha256.Sum256(data)); !strings.Contains(sec, want) || !strings.Contains(sec, "commit") {
		t.Errorf("want %s and a commit line:\n%s", want, sec)
	}
	bi := &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "3af918eecdca423e0e3e12d759c6793566079eba"}, {Key: "vcs.modified", Value: "true"}}}
	if got := buildCommit(bi); got != "commit 3af918eecdca423e0e3e12d759c6793566079eba, with changes that weren't committed" {
		t.Errorf("%q", got)
	}
	bi.Settings[1].Value = "false"
	if got := buildCommit(bi); got != "commit 3af918eecdca423e0e3e12d759c6793566079eba" {
		t.Errorf("%q", got)
	}
	if got := buildCommit(&debug.BuildInfo{}); got != "commit not recorded in this binary" {
		t.Errorf("%q", got)
	}
}

func longRun(n int) *diagnose.Input {
	t0 := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	in := &diagnose.Input{Root: "/nonexistent", Scope: "item it_1", Items: []diagnose.Item{{ID: "it_1", Status: "building"}}}
	for i := 0; i < n; i++ {
		l := trace.Line{TS: t0.Add(time.Duration(i) * time.Second), Kind: "call", Tool: "ship_record", Item: "it_1", Text: "Recorded decision"}
		if i%50 == 0 { // a different row now and then, so runs are broken
			l.Tool, l.Text = "ship_run", fmt.Sprintf("check %d", i)
			_ = l.Text
		}
		in.Lines = append(in.Lines, diagnose.Line{Line: l})
	}
	return in
}

func TestM39BundleKeepsWholeRunAndFoldsRepeats(t *testing.T) {
	in := longRun(4000)
	out := bundleText("/nonexistent", in)
	if strings.Contains(out, "(truncated") {
		t.Fatal("timeline was cut off")
	}
	if !strings.Contains(out, "× ") {
		t.Fatal("repeated rows not folded")
	}
	if len(out) > bundleMax {
		t.Fatalf("bundle %d bytes", len(out))
	}
	// The first and last rows of the run are both there.
	tl := out[strings.Index(out, "## Timeline"):]
	t0 := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	for _, i := range []int{0, 3950, 3999} {
		if !strings.Contains(tl, t0.Add(time.Duration(i)*time.Second).Local().Format("15:04:05")) {
			t.Fatalf("row %d missing from the timeline", i)
		}
	}
	_ = tl
}

func TestM39FoldTimeline(t *testing.T) {
	rows := strings.Join([]string{
		"10:00:00  lead     ship_record → Recorded decision",
		"10:00:01  lead     ship_record → Recorded decision",
		"10:00:02  lead     ship_record → Recorded decision",
		"--- Sun 21 Dec 2026 ---",
		"10:00:03  lead     ship_run → check 1",
		"10:00:04  lead     ship_run → check 2",
	}, "\n")
	got := foldTimeline(rows, false)
	if !strings.Contains(got, "10:00:00  lead     3 × ship_record → Recorded decision (until 10:00:02)") || !strings.Contains(got, "check 1") || !strings.Contains(got, "check 2") {
		t.Fatalf("strict fold:\n%s", got)
	}
	got = foldTimeline(rows, true)
	if !strings.Contains(got, "2 × similar rows, first: ship_run → check 1") {
		t.Fatalf("loose fold:\n%s", got)
	}
	// A varied run still fits: nothing is lost silently under the budget.
	var b strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&b, "10:%02d:00  lead     call %d\n", i%60, i)
	}
	if out := fitTimeline(b.String(), 1<<20); strings.Contains(out, "truncated") || strings.Count(out, "\n") != 99 {
		t.Fatalf("fit changed a roomy timeline")
	}
}
