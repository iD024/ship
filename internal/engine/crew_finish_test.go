package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// M3 Day 7: finish, the review packet and the owner's crew decisions.

// runBoth starts the wave and has both fake Builders build and report.
func (f *crewFixture) runBoth(t *testing.T) {
	t.Helper()
	pk := invoked(t, f.next(t, NextInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, pk["t2"], true, map[string]string{"b.txt": "beta\n"})
}

// Finish before the work is applied is NOT DONE with the next call; ship_next applies it and
// reruns every criterion on the checkout: a Builder's GREEN proves nothing there.
func TestCrewFinishNeedsApplyAndRerunsOnCheckout(t *testing.T) {
	t.Parallel()
	f := newCrewRisk(t, crewRepoWithRole(t), "routine", crewCriteria(), crewTasks())
	f.runBoth(t)
	res, _, err := f.e.Finish(ctx, FinishInput{Item: f.item, Summary: "x"})
	if err != nil || res.Status == StVerified || !strings.Contains(strings.Join(res.Missing, " "), "crew's work isn't in your checkout yet: call ship_next") {
		t.Fatalf("finish before apply: %v %+v", err, res)
	}
	st := f.done(t, f.next(t, NextInput{}))
	if st.Status != StVerified {
		t.Fatalf("finish after apply: %+v", st.LastFinish)
	}
	for _, c := range st.Criteria {
		cur := statusOf(st, c, st.LastFinish.Snapshot, nil).current
		if cur == nil || cur.Snapshot != st.LastFinish.Snapshot {
			t.Fatalf("%s has no proof of its own on the checkout: %+v", c.ID, cur)
		}
	}
}

// reviewCrew runs a part with review on until the Reviewer is invoked, and returns the packet.
func reviewCrew(t *testing.T) (*crewFixture, string) {
	t.Helper()
	repo := crewRepoWithRole(t)
	write(t, repo, ".ship/charter.json", `{"review":"on"}`)
	f := newCrewRisk(t, repo, "standard", crewCriteria(), crewTasks())
	f.runBoth(t)
	r := f.next(t, NextInput{})
	if r.Action != "invoke" || r.Invoke[0].Agent != "ship-reviewer" {
		t.Fatalf("review: %+v", r)
	}
	return f, rePacketRef.FindString(r.Invoke[0].Message)
}

// The review packet names the tasks and the owner of each criterion; the Reviewer's
// acceptance marks are optional, validated, and without a finding only a note.
func TestCrewReviewPacketAndAcceptance(t *testing.T) {
	t.Parallel()
	f, pk := reviewCrew(t)
	r := New(f.e.Home, ActorReviewer)
	txt, err := r.ReviewPacketText(ctx, pk)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## Tasks (built by separate Builders", "- t1 Alpha: a.txt (branch ship/" + f.item + "/t1). Says: done", "- AC1 [task t1]: a.txt says alpha", "acceptance=[{criterion, status, note}]"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("packet lacks %q:\n%s", want, txt)
		}
	}
	if _, err := r.Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok", Acceptance: []AcceptanceMark{{Criterion: "AC9", Status: "met"}}}); err == nil || !strings.Contains(err.Error(), "isn't a criterion") {
		t.Fatalf("unknown criterion: %v", err)
	}
	if _, err := r.Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok", Acceptance: []AcceptanceMark{{Criterion: "AC1", Status: "kinda"}}}); err == nil || !strings.Contains(err.Error(), "met, partial or unmet") {
		t.Fatalf("bad status: %v", err)
	}
	if _, err := r.Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok", Acceptance: []AcceptanceMark{{Criterion: "AC1", Status: "met"}, {Criterion: "AC2", Status: "partial", Note: "only lower case"}}}); err != nil {
		t.Fatal(err)
	}
	res := f.done(t, f.next(t, NextInput{})).LastFinish
	if res.Status != StVerified || !strings.Contains(strings.Join(res.Proof, " "), "The Reviewer marked AC2 partial (a note for the owner") {
		t.Fatalf("finish: %+v", res)
	}
}

// A 0.2.7-style report, without acceptance, is accepted on a crew packet.
func TestCrewReportWithoutAcceptance(t *testing.T) {
	t.Parallel()
	f, pk := reviewCrew(t)
	if _, err := New(f.e.Home, ActorReviewer).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"}); err != nil {
		t.Fatal(err)
	}
	f.done(t, f.next(t, NextInput{}))
}

// The owner's crew decisions and ship clean.
func TestCrewOwnerDecisionsAndClean(t *testing.T) {
	t.Parallel()
	f := newCrewRisk(t, crewRepoWithRole(t), "routine", crewCriteria(), crewTasks())
	f.runBoth(t)
	write(t, f.repo, "a.txt", "mine\n")
	if r := f.next(t, NextInput{}); r.Action != "ask" || !strings.Contains(r.Ask, "held on branch") {
		t.Fatalf("held: %+v", r)
	}
	user := New(f.e.Home, "user")
	if _, err := user.Clean(ctx, f.repo, f.item); err == nil || !strings.Contains(err.Error(), "isn't in the checkout yet") {
		t.Fatalf("clean of held work: %v", err)
	}
	if _, err := user.Decide(ctx, f.item, "apply-integration", "", ""); err != nil {
		t.Fatal(err) // still overlapping: held again, nothing touched
	}
	if read(t, f.repo, "a.txt") != "mine\n" {
		t.Fatal("apply-integration over an overlap touched the file")
	}
	write(t, f.repo, "a.txt", "old\n") // the owner puts it back
	out, err := user.Decide(ctx, f.item, "apply-integration", "", "")
	if err != nil || !strings.Contains(out, "Applied the crew's work") || read(t, f.repo, "a.txt") != "alpha\n" {
		t.Fatalf("apply-integration: %v %s", err, out)
	}
	out, err = user.Clean(ctx, f.repo, f.item)
	if err != nil || !strings.Contains(out, "deleted branch ship/"+f.item+"/integration") || !strings.Contains(out, "deleted refs/ship/"+f.item+"/base") {
		t.Fatalf("clean: %v\n%s", err, out)
	}
	if b := sh2(t, f.repo, "git branch --list 'ship/*'; git for-each-ref refs/ship | grep -v refs/ship/tree/ || true"); b != "" /* the open item's base stays protected */ {
		t.Fatalf("left: %q", b)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".ship", "wt")); !os.IsNotExist(err) {
		t.Fatal("worktrees left")
	}
	if _, err := New(f.e.Home, "lead").Clean(ctx, f.repo, f.item); err == nil {
		t.Fatal("an agent may not clean")
	}

	// retry-task and go-solo.
	g := newCrewRisk(t, crewRepoWithRole(t), "routine", crewCriteria(), crewTasks())
	pk := invoked(t, g.next(t, NextInput{}))
	g.b.BuilderPacket(ctx, pk["t1"])
	gu := owner(g.e)
	if out, err := gu.Decide(ctx, g.item, "retry-task", "t1", "try again"); err != nil || !strings.Contains(out, "Granted one more attempt at t1. ship_next starts it.") {
		t.Fatalf("grant: %v %s", err, out)
	}
	g.e = New(g.e.Home, "lead") // the decision took the lease over; the Lead resumes
	quickNext(g.e)
	if _, err := g.e.Start(ctx, StartInput{Project: g.repo, Item: g.item, Takeover: true}); err != nil {
		t.Fatal(err)
	}
	if pk2 := invoked(t, g.next(t, NextInput{})); len(pk2) != 1 || pk2["t1"] == "" || pk2["t1"] == pk["t1"] {
		t.Fatalf("granted retry: %v", pk2)
	}
	if out, err := gu.Decide(ctx, g.item, "go-solo", "", "too slow"); err != nil || !strings.Contains(out, "The crew stopped (the owner stopped the crew: too slow)") {
		t.Fatalf("go-solo: %v %s", err, out)
	}
}
