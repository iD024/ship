package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// 0.3.10 after its retest (a plant shop, 23 Dec 2026, second run): one test or more per
// thing that went wrong there.

// nestedAssets starts a run whose spec names a folder outside git and a folder inside it,
// with a .gitignore that names node_modules without a slash. Two Builders are out.
func nestedAssets(t *testing.T) (*conductFx, string, []Invocation) {
	t.Helper()
	repo := partsRepo(t, parallelCharter, true)
	write(t, repo, "docs/shop.md", strings.Replace(strings.Replace(shopSpec, " TBD: max items.", "", 1), "Overview.", "Overview. The plants are in source/plants.csv. Their photos are in source/photos/.", 1))
	write(t, repo, ".gitignore", "node_modules\nsource/\n")
	sh(t, repo, "git add -A && git commit -qm spec")
	write(t, repo, "source/plants.csv", "alpha\n")
	write(t, repo, "source/photos/x.png", "png")
	write(t, repo, "node_modules/a/i.js", "x")
	home := t.TempDir()
	e := fastConduct(newEngine(t, home))
	intake, _ := specIntake(t, e, repo)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, []obj{crewPart()}), Context: []string{"S2"}}); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(t, e, intake).SpecPlan.Assets; !slices.Equal(got, []string{"source"}) {
		t.Errorf("assets: %v", got)
	}
	designAndYes(t, e, intake)
	if r, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil || r.Status != StAnswered {
		t.Fatalf("finish intake: %v %+v", err, r)
	}
	f := &conductFx{e: e, b: New(home, ActorBuilder), repo: repo}
	r := f.next(t, NextInput{})
	if len(r.Invoke) != 2 {
		t.Fatalf("invoke: %+v", r)
	}
	item := ""
	for _, st := range e.projectStates(mustPid(t, e, repo)) {
		if st.SpecRole == "part" {
			item = st.Item
		}
	}
	return f, item, r.Invoke
}

// packetOf is the packet of task's invocation.
func packetOf(t *testing.T, inv []Invocation, task string) string {
	t.Helper()
	for _, iv := range inv {
		if strings.Contains(iv.Message, " "+task+" ") {
			return reTk.FindString(iv.Message)
		}
	}
	t.Fatalf("no invocation for %s: %+v", task, inv)
	return ""
}

// work is a Builder's work on packet up to its report: claim, RED, files, GREEN.
func (f *conductFx) work(t *testing.T, pk string) {
	t.Helper()
	text, err := f.b.BuilderPacket(ctx, pk)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all", Purpose: "red"}); err != nil || !strings.Contains(out, "valid RED") {
		t.Fatalf("red: %v %s", err, out)
	}
	file, body := "a.txt", "alpha\n"
	if strings.Contains(text, "Task T2,") {
		file, body = "b.txt", "beta\n"
	}
	if _, err := f.b.BuilderWrite(ctx, pk, file, body); err != nil {
		t.Fatal(err)
	}
	if out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all"}); err != nil || !strings.Contains(out, "GREEN") {
		t.Fatalf("green: %v %s", err, out)
	}
}

func TestM310BuildersHandInWithNestedSharedFolders(t *testing.T) {
	t.Parallel()
	f, item, inv := nestedAssets(t)
	for _, task := range []string{"T1", "T2"} {
		pk := packetOf(t, inv, task)
		f.work(t, pk)
		if b, _ := os.ReadFile(filepath.Join(TW(f.e, f.repo, item, task), "source/photos/x.png")); string(b) != "png" {
			t.Fatalf("%s's Builder can't read the photo", task)
		}
		if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "done"}); err != nil {
			t.Fatal(err)
		}
		if files := gitOut(t, f.repo, "ls-tree", "-r", "--name-only", "refs/heads/ship/"+item+"/"+task); strings.Contains(files, "source") || strings.Contains(files, "node_modules") {
			t.Fatalf("%s's commit holds a shared folder:\n%s", task, files)
		}
		for _, r := range stateOf(t, f.e, item).Crew.attempt(pk).Runs {
			if files := gitOut(t, f.repo, "ls-tree", "-r", "--name-only", r.Tree); strings.Contains(files, "source") || strings.Contains(files, "node_modules") {
				t.Fatalf("the snapshot of %s's run holds a link:\n%s", task, files)
			}
		}
	}
}

// The copy SHIP keeps of unreported work holds no link either, also when the worktree's
// index is locked and the files are read without it.
func TestM310SavedWorkHoldsNoSharedFolder(t *testing.T) {
	t.Parallel()
	f, item, inv := nestedAssets(t)
	for _, task := range []string{"T1", "T2"} {
		pk := packetOf(t, inv, task)
		f.work(t, pk)
		h, err := f.e.open(item, true, false)
		if err != nil {
			t.Fatal(err)
		}
		if task == "T2" {
			gd := gitOut(t, TW(f.e, f.repo, item, task), "rev-parse", "--absolute-git-dir")
			write(t, gd, "index.lock", "")
		}
		if err := h.saveAttempt(ctx, h.st.Crew.attempt(pk)); err != nil {
			t.Fatal(err)
		}
		w := h.st.Crew.attempt(pk).Saved
		if len(w.Files) == 0 {
			t.Fatalf("nothing saved: %+v", w)
		}
		if files := gitOut(t, f.repo, "ls-tree", "-r", "--name-only", w.Commit); strings.Contains(files, "source") || strings.Contains(files, "node_modules") {
			t.Fatalf("%s's saved copy holds a shared folder:\n%s", task, files)
		}
	}
}

// lockIndex makes every git write in task's worktree fail, as a killed git leaves it. The
// returned function repairs it.
func (f *conductFx) lockIndex(t *testing.T, item, task string) func() {
	t.Helper()
	gd := gitOut(t, TW(f.e, f.repo, item, task), "rev-parse", "--absolute-git-dir")
	write(t, gd, "index.lock", "")
	return func() {
		if err := os.Remove(filepath.Join(gd, "index.lock")); err != nil {
			t.Fatal(err)
		}
	}
}

// A hand-in that failed inside SHIP left no event: ship_next waited, then told the owner
// the Builder had missed its deadline and started it again, to fail the same way.
func TestM310FailedHandInIsSaidAtOnceAndNotRepeated(t *testing.T) {
	t.Parallel()
	f, item, inv := nestedAssets(t)
	pk := packetOf(t, inv, "T1")
	f.work(t, pk)
	f.build(t, inv[1], true, map[string]string{"b.txt": "beta\n"})
	repair := f.lockIndex(t, item, "T1")
	_, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "alpha is in"})
	if err == nil {
		t.Fatal("the hand-in passed with a locked index")
	}
	has(t, err.Error(), "index.lock", "not your work", "stop")
	if a := stateOf(t, f.e, item).Crew.attempt(pk); a.HandIn == nil || !strings.Contains(a.HandIn.Error, "index.lock") {
		t.Fatalf("no event: %+v", a)
	}
	for _, d := range []time.Duration{0, 3 * time.Hour} {
		f.ahead(d)
		at := time.Now()
		r := f.next(t, NextInput{WaitS: 60})
		if r.Action != "ask" || f.attempts(t) != 2 || time.Since(at) > 20*time.Second {
			t.Fatalf("after %s: %d attempts, %+v", d, f.attempts(t), r)
		}
		has(t, r.Ask, "T1", "index.lock", "say continue", `ref="go-solo"`)
		if strings.Contains(r.Ask+r.Next+r.Say, "deadline") || strings.Contains(r.Ask, "retry T1") {
			t.Fatalf("%+v", r)
		}
	}
	repair()
	r := f.next(t, NextInput{Disclosures: "nothing skipped"})
	st := stateOf(t, f.e, item)
	if a := st.Crew.attempt(pk); a.Report == nil || a.Report.Summary != "alpha is in" || f.attempts(t) != 2 {
		t.Fatalf("the repaired hand-in: %+v\n%+v", a, r)
	}
	if b, _ := os.ReadFile(filepath.Join(f.repo, "a.txt")); string(b) != "alpha\n" {
		t.Fatalf("T1's work isn't in the checkout: %+v", r)
	}
}

// The other way on works too: the owner takes the part, and the files come along.
func TestM310GoSoloAfterAFailedHandIn(t *testing.T) {
	t.Parallel()
	f, item, inv := nestedAssets(t)
	pk := packetOf(t, inv, "T1")
	f.work(t, pk)
	f.lockIndex(t, item, "T1")
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "done"}); err == nil {
		t.Fatal("the hand-in passed with a locked index")
	}
	if r := f.next(t, NextInput{}); r.Action != "ask" {
		t.Fatalf("T2's Builder is still at work, and the owner is told now: %+v", r)
	}
	withHandle(t, f.e, item, func(h *handle) {
		if err := h.retryTask(ctx, h.st.Crew.Wave(1), "T1", "try again"); err == nil || !strings.Contains(err.Error(), "index.lock") {
			t.Errorf("another Builder would end the same way: %v", err)
		}
	})
	f.say(t, item, "go-solo", "do it yourself")
	r := f.next(t, NextInput{})
	if b, _ := os.ReadFile(filepath.Join(f.repo, "a.txt")); r.Action != "do" || string(b) != "alpha\n" {
		t.Fatalf("%q %+v", b, r)
	}
}

// Both deadlines ran while the App couldn't start the Builders yet; one that then started
// had three minutes left.
func TestM310DeadlineStartsAtTheFetch(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	pk, start := reTk.FindString(r.Invoke[0].Message), time.Now()
	limit := time.Duration(policyOf(t, f.repo).Team.DeadlineMin()) * time.Minute
	f.ahead(3 * time.Hour)
	text, err := f.b.BuilderPacket(ctx, pk)
	if err != nil {
		t.Fatalf("a Builder that starts late: %v", err)
	}
	due := partStateOf(t, f).Crew.attempt(pk).Deadline
	if want := start.Add(3*time.Hour + limit); due.Before(want.Add(-time.Minute)) || due.After(want.Add(time.Minute)) {
		t.Fatalf("due %s, want about %s", due, want)
	}
	has(t, text, "Report with ship_report by "+due.Local().Format("15:04 MST")+" ("+due.UTC().Format(time.RFC3339)+")")
	f.ahead(3*time.Hour + limit - time.Minute)
	if _, err := f.b.BuilderPacket(ctx, pk); err != nil { // the same Builder reads it again
		t.Fatal(err)
	}
	if got := partStateOf(t, f).Crew.attempt(pk).Deadline; !got.Equal(due) {
		t.Fatalf("a second fetch moved the deadline: %s, %s", due, got)
	}
	if _, err := f.b.BuilderWrite(ctx, pk, "a.txt", "alp\n"); err != nil {
		t.Fatal(err)
	}
	f.ahead(3*time.Hour + limit + time.Minute)
	if _, err := f.b.BuilderWrite(ctx, pk, "a.txt", "alpha\n"); err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("after the deadline: %v", err)
	}
	if r = f.next(t, NextInput{}); r.Action != "invoke" || f.attempts(t) != 2 {
		t.Fatalf("a Builder that ran out of time is retried: %+v", r)
	}
}

// A Builder that never fetches has no deadline to miss: it is started again, then the
// owner is asked, and after their answer it is started once more.
func TestM310BuilderThatNeverFetchesIsAskedAbout(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	first := f.next(t, NextInput{})
	for i, want := range []string{"invoke", "invoke", "ask", "invoke", "ask", "invoke"} {
		f.ahead(time.Duration(i+1) * 2 * time.Hour)
		r := f.next(t, NextInput{})
		if r.Action != want || f.attempts(t) != 1 || strings.Contains(r.Ask, "deadline") {
			t.Fatalf("step %d, want %s: %+v", i, want, r)
		}
		if want == "invoke" && r.Invoke[0] != first.Invoke[0] {
			t.Fatalf("step %d: %+v", i, r)
		}
	}
	f.build(t, first.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	if r := f.next(t, NextInput{}); r.Action != "done" {
		t.Fatalf("%+v", r)
	}
}

// T2's first Builder left its files, its second had none yet when the owner took the part:
// only the second was looked at, and the Lead built T2 from nothing.
func TestM310GoSoloBringsBackAnEarlierAttemptsFiles(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, pairPart())
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	f.writeAt(t, r.Invoke[1], "b.txt", "bet\n")
	f.ahead(3 * time.Hour)
	if r = f.next(t, NextInput{}); r.Action != "invoke" || !strings.Contains(r.Invoke[0].Message, "task T2") {
		t.Fatalf("T2's second attempt: %+v", r)
	}
	item := partItem(t, f, "P1")
	out := f.goSolo(t, item)
	if read(t, f.repo, "a.txt") != "alpha\n" || read(t, f.repo, "b.txt") != "bet\n" {
		t.Fatalf("a=%q b=%q\n%s", read(t, f.repo, "a.txt"), read(t, f.repo, "b.txt"), out)
	}
	has(t, out, "a.txt", "b.txt")
	write(t, f.repo, "b.txt", "beta\n") // the Lead goes on; nothing is put back a second time
	f.goSolo(t, item)
	if r = f.next(t, NextInput{}); r.Action != "do" || read(t, f.repo, "b.txt") != "beta\n" {
		t.Fatalf("%q %+v", read(t, f.repo, "b.txt"), r)
	}
}

// writeAt is a Builder that fetches inv's packet and writes one file.
func (f *conductFx) writeAt(t *testing.T, inv Invocation, path, content string) {
	t.Helper()
	pk := reTk.FindString(inv.Message)
	if _, err := f.b.BuilderPacket(ctx, pk); err != nil {
		t.Fatal(err)
	}
	f.writeAs(t, pk, path, content)
}

// The owner's edit to the same file, elsewhere in it, stays; the version from before the
// Builder's lines came in is kept too.
func TestM310GoSoloKeepsTheCheckoutsVersion(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	lines := strings.Split(strings.Repeat("line\n", 20), "\n")
	write(t, f.repo, "a.txt", strings.Join(lines, "\n"))
	sh(t, f.repo, "git add a.txt && git commit -qm a")
	r := f.next(t, NextInput{})
	f.writeAt(t, r.Invoke[0], "a.txt", strings.Join(lines, "\n")+"alpha\n")
	mine := "mine\n" + strings.Join(lines, "\n")
	write(t, f.repo, "a.txt", mine)
	item := partItem(t, f, "P1")
	out := f.goSolo(t, item)
	if read(t, f.repo, "a.txt") != mine+"alpha\n" {
		t.Fatalf("%q\n%s", read(t, f.repo, "a.txt"), out)
	}
	ref := "refs/ship/saved/" + item + "/checkout-T1-1"
	has(t, out, ref)
	if got := gitOut(t, f.repo, "show", ref+":a.txt"); got+"\n" != mine {
		t.Fatalf("the kept version: %q", got)
	}
}

// installedRun is a planned run in a folder without git, whose yes installed the agents.
func installedRun(t *testing.T, parts ...obj) (f *conductFx, offer, planned string) {
	t.Helper()
	repo := bareSpec(t)
	write(t, repo, "check.sh", "#!/bin/sh\ngrep -q \"$2\" \"$1\"\n")
	sh(t, repo, "chmod +x check.sh")
	e := fastConduct(newEngine(t, connectedHome(t, Version)))
	intake := bareIntake(t, e, repo, parts...)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	offer = intakeNext(stateOf(t, e, intake))
	yes(t, e, intake)
	_, planned = finishText(t, e, intake)
	return &conductFx{e: e, b: New(e.Home, ActorBuilder), repo: repo}, offer, planned
}

// The notice named only the Reviewer, but the Builders came first: "subagent not found",
// and sixteen minutes went by.
func TestM310NewAgentsNeedANewConversation(t *testing.T) {
	t.Parallel()
	f, offer, planned := installedRun(t, crewPart())
	for _, text := range []string{offer, planned} {
		has(t, text, "Builders", "Reviewer", "/ship continue")
		if strings.Count(text, "new conversation") != 1 {
			t.Fatalf("say it once:\n%s", text)
		}
	}
	r := f.next(t, NextInput{})
	if r.Action != "ask" || len(r.Invoke) != 0 || f.attempts(t) != 0 {
		t.Fatalf("the first step that needs a Builder, in the conversation of the yes: %+v", r)
	}
	has(t, r.Ask, "new conversation", "/ship continue", "Builders")
	// The new one has the same SHIP server, and starts with /ship continue.
	if _, err := f.e.Start(ctx, StartInput{Project: f.repo, Continue: true}); err != nil {
		t.Fatal(err)
	}
	if r = f.next(t, NextInput{}); r.Action != "invoke" {
		t.Fatalf("in the new conversation: %+v", r)
	}
}

// An owner who opened the new conversation when the plan was finished isn't stopped again.
func TestM310NoStopInAConversationOpenedAfterTheYes(t *testing.T) {
	t.Parallel()
	for name, open := range map[string]func(*testing.T, *conductFx){
		"continue": func(t *testing.T, f *conductFx) {
			if _, err := f.e.Start(ctx, StartInput{Project: f.repo, Continue: true}); err != nil {
				t.Fatal(err)
			}
		},
		"another server": func(_ *testing.T, f *conductFx) { f.e.Session = New(f.e.Home, "lead").Session },
		"its hooks run": func(t *testing.T, f *conductFx) {
			f.e.recordShipCall(mustPid(t, f.e, f.repo), &hookInput{ConversationID: "c2"}, "ship_next", nil, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _, _ := installedRun(t, crewPart())
			open(t, f)
			if r := f.next(t, NextInput{}); r.Action != "invoke" {
				t.Fatalf("%+v", r)
			}
		})
	}
}

// A run whose first need is the Reviewer stops there, before the review's time starts.
func TestM310NewReviewerNeedsANewConversation(t *testing.T) {
	t.Parallel()
	p := barePart("grep -q alpha a.txt")
	p["risk"] = "sensitive"
	f, _, _ := installedRun(t, p)
	r := f.next(t, NextInput{})
	if r.Action != "do" {
		t.Fatalf("one small task is the Lead's: %+v", r)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	if r = f.next(t, NextInput{Done: "T1", Disclosures: "none"}); r.Action != "ask" || len(partStateOf(t, f).Reviews) != 0 {
		t.Fatalf("%+v", r)
	}
	has(t, r.Ask, "Reviewer", "new conversation", "/ship continue")
	if r = f.next(t, NextInput{}); r.Action != "invoke" || r.Invoke[0].Agent != "ship-reviewer" {
		t.Fatalf("it is said once: %+v", r)
	}
}
