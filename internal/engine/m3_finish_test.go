package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// M3 Day 7: finish, the review packet and the owner's crew decisions.

func newCrewRisk(t *testing.T, repo, risk string, crit []Criterion, tasks []Task) *crewFixture {
	t.Helper()
	home := t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "build", risk)
	if out, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crit, Tasks: tasks}); err != nil || !strings.Contains(out, "Crew: available.") {
		t.Fatalf("record: %v\n%s", err, out)
	}
	return &crewFixture{e: e, b: New(home, ActorBuilder), item: item, repo: repo}
}

// runBoth starts the wave and has both fake Builders build and report.
func (f *crewFixture) runBoth(t *testing.T) {
	t.Helper()
	pk := invoked(t, f.wave(t, WaveInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, pk["t2"], true, map[string]string{"b.txt": "beta\n"})
}

// Finish before the work is applied is NOT DONE with the next call; after apply it
// reruns every criterion on the checkout and catches a break introduced after apply.
func TestCrewFinishNeedsApplyAndRerunsOnCheckout(t *testing.T) {
	f := newCrewRisk(t, crewRepoWithRole(t), "routine", crewCriteria(), crewTasks())
	f.runBoth(t)
	res, _, err := f.e.Finish(ctx, FinishInput{Item: f.item, Summary: "x"})
	if err != nil || res.Status == StVerified || !strings.Contains(strings.Join(res.Missing, " "), "crew's work isn't in your checkout yet") {
		t.Fatalf("finish before apply: %v %+v", err, res)
	}
	f.wave(t, WaveInput{})
	write(t, f.repo, "a.txt", "broken\n") // a change after the apply
	res, _, err = f.e.Finish(ctx, FinishInput{Item: f.item, Summary: "x"})
	if err != nil || res.Status == StVerified || !strings.Contains(strings.Join(res.Missing, " "), "AC1") {
		t.Fatalf("finish over a broken checkout: %v %+v", err, res)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	res, _, err = f.e.Finish(ctx, FinishInput{Item: f.item, Summary: "x"})
	if err != nil || res.Status != StVerified {
		t.Fatalf("finish after apply: %v %+v", err, res)
	}
}

// The review packet names the tasks and the owner of each criterion; the Reviewer's
// acceptance marks are optional, validated, and without a finding only a note.
func TestCrewReviewPacketAndAcceptance(t *testing.T) {
	f := newCrewRisk(t, crewRepoWithRole(t), "standard", crewCriteria(), crewTasks())
	f.runBoth(t)
	f.wave(t, WaveInput{})
	if _, err := f.e.RunCriteria(ctx, f.item, "green"); err != nil {
		t.Fatal(err)
	}
	out, err := f.e.RequestReview(ctx, ReviewRequestInput{Item: f.item})
	if err != nil {
		t.Fatal(err)
	}
	pk := rePk.FindString(out)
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
	res, _, err := f.e.Finish(ctx, FinishInput{Item: f.item, Summary: "x"})
	if err != nil || res.Status != StVerified || !strings.Contains(strings.Join(res.Proof, " "), "The Reviewer marked AC2 partial (a note for the owner") {
		t.Fatalf("finish: %v %+v", err, res)
	}
}

// A 0.2.7-style report, without acceptance, is accepted on a crew packet.
func TestCrewReportWithoutAcceptance(t *testing.T) {
	f := newCrewRisk(t, crewRepoWithRole(t), "standard", crewCriteria(), crewTasks())
	f.runBoth(t)
	f.wave(t, WaveInput{})
	f.e.RunCriteria(ctx, f.item, "green")
	out, _ := f.e.RequestReview(ctx, ReviewRequestInput{Item: f.item})
	if _, err := New(f.e.Home, ActorReviewer).Report(ctx, ReportInput{Packet: rePk.FindString(out), Verdict: "pass", Summary: "ok"}); err != nil {
		t.Fatal(err)
	}
}

// The owner's crew decisions and ship clean.
func TestCrewOwnerDecisionsAndClean(t *testing.T) {
	f := newCrewRisk(t, crewRepoWithRole(t), "routine", crewCriteria(), crewTasks())
	f.runBoth(t)
	write(t, f.repo, "a.txt", "mine\n")
	if out := f.wave(t, WaveInput{}); !strings.Contains(out, "held on branch") {
		t.Fatalf("held: %s", out)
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
	if b := sh2(t, f.repo, "git branch --list 'ship/*'; git for-each-ref refs/ship"); b != "" {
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
	invoked(t, g.wave(t, WaveInput{}))
	g.wave(t, WaveInput{Retry: "t1"})
	if _, err := g.e.Wave(ctx, WaveInput{Item: g.item, Retry: "t1"}); err == nil {
		t.Fatal("second retry without a grant")
	}
	gu := New(g.e.Home, "user")
	if out, err := gu.Decide(ctx, g.item, "retry-task", "t1", "try again"); err != nil || !strings.Contains(out, "retry=\"t1\"") {
		t.Fatalf("grant: %v %s", err, out)
	}
	g.e.Session = "ses_lead2" // the decision took the lease over; the Lead resumes
	if _, err := g.e.Wave(ctx, WaveInput{Item: g.item, Retry: "t1"}); err != nil && !strings.Contains(err.Error(), "lease") {
		t.Fatalf("granted retry: %v", err)
	}
	if out, err := gu.Decide(ctx, g.item, "go-solo", "", "too slow"); err != nil || !strings.Contains(out, "The crew stopped (the owner stopped the crew: too slow)") {
		t.Fatalf("go-solo: %v %s", err, out)
	}
}
