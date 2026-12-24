package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/diagnose"
	"github.com/iD024/ship/internal/trace"
)

// The facts the new diagnosis rules read, taken from real runs.

func debugIn(t *testing.T, f *conductFx) *diagnose.Input {
	t.Helper()
	in, err := f.e.DebugInput(DebugScope{Project: f.repo, Spec: "docs/shop.md", Git: true})
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func debugPart(t *testing.T, in *diagnose.Input, part string) diagnose.Item {
	t.Helper()
	for _, it := range in.Items {
		if it.Part == part {
			return it
		}
	}
	t.Fatalf("no %s", part)
	return diagnose.Item{}
}

func rulesOf(in *diagnose.Input) map[int]diagnose.Finding {
	out := map[int]diagnose.Finding{}
	for _, f := range diagnose.Diagnose(in) {
		out[f.Rule] = f
	}
	return out
}

func TestM310DebugHealthyRunHasNoNewFindings(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	conductedTwoParts(t, f)
	in := debugIn(t, f)
	p1 := debugPart(t, in, "P1")
	if !p1.Finished || !p1.Commits || p1.Commit != gitOut(t, f.repo, "rev-parse", "ship/shop~1") || p1.Committed.IsZero() {
		t.Fatalf("%+v", p1)
	}
	if len(p1.Builds) != 1 || p1.Builds[0].By != "builders" || p1.Builds[0].Task != "T1" || !strings.HasPrefix(p1.Builds[0].Packet, "tk_") {
		t.Fatalf("builds %+v", p1.Builds)
	}
	for id, fi := range rulesOf(in) {
		if id >= 14 {
			t.Errorf("rule %d on a healthy run: %s %v", id, fi.What, fi.Evidence)
		}
	}
}

func TestM310DebugFindsLostAndMissingCommits(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	conductedTwoParts(t, f)
	p1, tip := partItem(t, f, "P1"), gitOut(t, f.repo, "rev-parse", "ship/shop~1")
	damage(t, f.repo, tip, "empty")
	dropLastEvents(t, f.e, partItem(t, f, "P2"), "branch_commit")
	loseBase(t, f.e, f.repo, p1, "delete")
	// The power cut: a stretch of NULs in a log.
	_, dir, err := f.e.findItem(p1)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, callsFile)
	line := func(at time.Time) string { return `{"ts":"` + at.UTC().Format(time.RFC3339) + `","tool":"ship_next"}` }
	first, last := line(time.Now().Add(-43*time.Hour)), line(time.Now())
	if err := os.WriteFile(p, []byte(first+"\n"+strings.Repeat("\x00", 77)+last+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	in := debugIn(t, f)
	got := rulesOf(in)
	for id, want := range map[int]string{17: "P2", 18: "ship/shop", 19: "77 NUL bytes"} {
		fi := got[id]
		if text := fi.What + strings.Join(fi.Evidence, "\n"); !strings.Contains(text, want) {
			t.Errorf("rule %d lacks %q: %s", id, want, text)
		}
	}
	if text := strings.Join(got[18].Evidence, "\n"); !strings.Contains(text, shortID(tip)) || !strings.Contains(text, "started from") {
		t.Errorf("the lost commit and P1's lost base are named: %s", text)
	}
	if len(in.Damage) != 1 || in.Damage[0].Bytes != 77 || in.Damage[0].After.Sub(in.Damage[0].Before) != 43*time.Hour {
		t.Errorf("damage %+v", in.Damage)
	}
	// Only `ship diagnose` and the bundle ask git; `ship watch` runs this every two seconds.
	quick, err := f.e.DebugInput(DebugScope{Project: f.repo, Spec: "docs/shop.md"})
	if err != nil || len(quick.Unreadable) != 0 {
		t.Fatalf("%v %+v", err, quick.Unreadable)
	}
}

func TestM310DebugDecisions(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	if _, err := owner(f.e).Decide(ctx, item, "waive", "red:AC1", "it is only text"); err != nil {
		t.Fatal(err)
	}
	if _, err := owner(f.e).Decide(ctx, item, "apply-integration", "", "please"); err == nil {
		t.Fatal("nothing to apply: should be refused")
	}
	f.say(t, item, "go-solo", "just build it yourself")
	in := debugIn(t, f)
	var got []string
	for _, d := range in.Decisions {
		s := d.What + "|" + d.Why
		if d.Chat {
			s += "|chat"
		}
		if d.NoEffect {
			s += "|no effect"
		}
		got = append(got, s)
	}
	if len(got) != 3 || got[0] != "waive red:AC1|it is only text" || !strings.HasPrefix(got[1], "apply-integration|") || !strings.HasSuffix(got[1], "|no effect") || got[2] != "go-solo|just build it yourself|chat" {
		t.Fatalf("decisions:\n%s", strings.Join(got, "\n"))
	}
	if fi := rulesOf(in)[14]; !strings.Contains(fi.What, "once in the terminal and once in chat") {
		t.Fatalf("%+v", fi)
	}
}

// A part of 0.3.9 that went from the Lead to Builders: its log has only the steps.
func TestM310DebugBuildsFromOlderSteps(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	pk := stateOf(t, f.e, item).Crew.Attempts[0].Packet
	withHandle(t, f.e, item, func(h *handle) {
		for _, s := range []ConductStep{{Step: 90, Action: "do", Packets: []string{"do:T1"}, Task: "T1"}, {Step: 91, Action: "did", Packets: []string{"done:T1"}, Task: "T1"},
			{Step: 92, Action: "invoke", Packets: []string{pk}}} {
			if err := h.append("conduct_step", "", s); err != nil {
				t.Fatal(err)
			}
		}
	})
	in := debugIn(t, f)
	if fi := rulesOf(in)[15]; !strings.Contains(fi.What, "P1") || !strings.Contains(strings.Join(fi.Evidence, "\n"), "already built by the Lead") {
		t.Fatalf("%+v\n%+v", fi, debugPart(t, in, "P1").Builds)
	}
}

// In the retest the folder had no git when the spec was read. SHIP kept that snapshot in a
// private place and removed it with the git init, and diagnose called it damage.
func TestM310DebugNoFalseAlarmForAFolderThatHadNoGit(t *testing.T) {
	noGitIdentity(t)
	repo := bareSpec(t)
	e := fastConduct(newEngine(t, connectedHome(t, Version)))
	first := bareIntake(t, e, repo, barePart("grep -q alpha a.txt")) // given up before the yes
	if _, err := owner(e).Decide(ctx, first, "cancel", "", "again"); err != nil {
		t.Fatal(err)
	}
	intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	look := func() string {
		t.Helper()
		in, err := e.DebugInput(DebugScope{Project: repo, Since: 1 << 40, Git: true})
		if err != nil || len(in.Items) < 2 {
			t.Fatalf("%v %+v", err, in)
		}
		var out []string
		for _, u := range in.Unreadable {
			out = append(out, u.Item+" "+u.What)
		}
		return strings.Join(out, "\n")
	}
	if got := look(); got != "" {
		t.Fatalf("before the yes: %s", got)
	}
	yes(t, e, intake)
	if _, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Next(ctx, NextInput{Project: repo}); err != nil {
		t.Fatal(err)
	}
	if got := look(); got != "" {
		t.Fatalf("a false alarm: %s", got)
	}
	// Real damage in the same run is still named.
	f := &conductFx{e: e, repo: repo}
	p1 := partItem(t, f, "P1")
	loseBase(t, e, repo, p1, "delete")
	if got := look(); !strings.Contains(got, p1) || strings.Contains(got, intake) {
		t.Fatalf("P1's lost files are named, and nothing else: %q", got)
	}
}

// In the retest two hand-ins failed in git, and diagnose didn't mention them.
func TestM310DebugShowsFailedHandIns(t *testing.T) {
	t.Parallel()
	f, item, inv := nestedAssets(t)
	pk := packetOf(t, inv, "T1")
	f.work(t, pk)
	repair := f.lockIndex(t, item, "T1")
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "alpha is in"}); err == nil {
		t.Fatal("the hand-in passed with a locked index")
	}
	fi := rulesOf(debugIn(t, f))[20]
	has(t, fi.What+strings.Join(fi.Evidence, "\n"), "T1", "index.lock", item)
	repair()
	f.next(t, NextInput{WaitS: 1})
	fi = rulesOf(debugIn(t, f))[20]
	has(t, fi.What+strings.Join(fi.Evidence, "\n"), "T1", "index.lock", "went through")
}

// An earlier 0.3.10 stored no event of it: the traced call has the error.
func TestM310DebugReadsFailedHandInsOfOlderRuns(t *testing.T) {
	t.Parallel()
	f, item, inv := nestedAssets(t)
	pk := packetOf(t, inv, "T1")
	pid := mustPid(t, f.e, f.repo)
	f.e.Trace(pid, f.repo, trace.Line{TS: time.Now().UTC(), Kind: trace.KindCall, Role: "builder", Tool: "ship_report", Item: item, Packet: pk, Error: true, ErrorText: "committing your worktree failed: beyond a symbolic link"})
	in := debugIn(t, f)
	if len(in.Reports) != 1 || in.Reports[0].Refused || in.Reports[0].Task != "T1" {
		t.Fatalf("%+v", in.Reports)
	}
	has(t, rulesOf(in)[20].What, "T1", "beyond a symbolic link")
}

// Criteria that share a test are recorded one by one, but the test failed once.
func TestM310DebugCountsASharedRunOnce(t *testing.T) {
	t.Parallel()
	f, _ := countedRun(t, `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"}}`, false, shared(""))
	f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	if out, err := f.e.RunCriteria(ctx, item, "green"); err != nil || !strings.Contains(out, "AC3") {
		t.Fatalf("%v %s", err, out)
	}
	in := debugIn(t, f)
	n := 0 // SHIP's run before the work, and this one
	for _, l := range in.Lines {
		if l.Kind == trace.KindRun && l.Event == "end" && l.Item == item {
			n++
		}
	}
	if fs := diagnose.Diagnose(in); n != 2 || len(in.Failures) != 1 || rulesOf(in)[7].Rule != 0 {
		t.Fatalf("%d runs shown, %d failures, %+v", n, len(in.Failures), fs)
	}
}

// What the diagnosis reads of a chat acceptance and of a part the Lead built, from the logs.
func TestM310DebugTellsHowAnAcceptanceWasChecked(t *testing.T) {
	t.Parallel()
	f, _ := held(t)
	f.said("looks good", time.Now().Add(2*time.Second))
	f.hook(t, f.conv, "looks good", "looks good", true)
	f.accepted(t, "looks good")
	in, err := f.e.DebugInput(DebugScope{Project: f.repo, Item: f.p2})
	if err != nil {
		t.Fatal(err)
	}
	var got string
	for _, d := range in.Decisions {
		if d.What == "review-accept" {
			got = d.Why + "|" + d.Proof
		}
	}
	if got != "looks good|checked against the conversation" {
		t.Errorf("%q in %+v", got, in.Decisions)
	}
	if fi, ok := rulesOf(in)[14]; ok {
		t.Errorf("one ordinary acceptance: %+v", fi)
	}
}

func TestM310DebugKnowsWhoBuiltATask(t *testing.T) {
	t.Parallel()
	for _, crew := range []bool{true, false} { // with Builders installed, and without
		f := newConduct(t, parallelCharter, crew, twoParts()[:1])
		f.next(t, NextInput{})
		in := debugIn(t, f)
		if len(in.Packets) != 1 {
			t.Fatalf("crew %v: packets %+v", crew, in.Packets)
		}
		for _, p := range in.Packets {
			if p.ByLead == crew {
				t.Errorf("crew %v: %+v", crew, p)
			}
		}
	}
}
