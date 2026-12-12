package engine

import (
	"os"
	"strings"
	"sync"
	"testing"
)

// M3 Day 10: recovery, races and resume for a crew.

// The Lead dies after a merge took effect but before its done event: the next
// ship_wave inspects the intent, records it as done and doesn't merge twice.
func TestCrewInterruptedMergeResumes(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.wave(t, WaveInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, pk["t2"], true, map[string]string{"b.txt": "beta\n"})
	// Do by hand what integrate would, then "die" between intent and done.
	h, err := f.e.open(f.item, true, false)
	if err != nil {
		t.Fatal(err)
	}
	r := h.repo()
	mpath, ib := mergeWorktree(f.repo, f.item), integrationBranch(f.item)
	base := h.st.Crew.Base
	if err := r.Add(ctx, mpath, ib, base, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.append("effect_intent", "", Effect{ID: "ef_DIED", Op: "merge", Args: map[string]string{"path": mpath, "branch": "refs/heads/" + ib, "from": base, "task": "t1"}}); err != nil {
		t.Fatal(err)
	}
	if _, conf, err := r.Merge(ctx, mpath, []string{taskBranch(f.item, "t1")}); err != nil || conf != nil {
		t.Fatal(err, conf)
	}
	out := f.wave(t, WaveInput{})
	if !strings.Contains(out, "An interrupted merge had completed; SHIP recorded it.") || !strings.Contains(out, "Wave 1 integrated") {
		t.Fatalf("resume:\n%s", out)
	}
	if n := strings.Count(sh2(t, f.repo, "git log --format=%s "+ib), "merge ship/"+f.item+"/t1"); n != 1 {
		t.Fatalf("t1 merged %d times", n)
	}
}

// A worktree deleted by hand before the report marks the task lost; retry starts it
// again. After a report, the committed branch is what integration uses.
func TestCrewLostWorktree(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.wave(t, WaveInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	os.RemoveAll(taskWorktree(f.repo, f.item, "t1")) // reported: its branch holds the work
	f.b.BuilderPacket(ctx, pk["t2"])
	os.RemoveAll(taskWorktree(f.repo, f.item, "t2")) // not reported: lost
	out := f.wave(t, WaveInput{})
	if !strings.Contains(out, "- t2: lost: its worktree") || !strings.Contains(out, "- t1: reported") {
		t.Fatalf("lost:\n%s", out)
	}
	pk2 := invoked(t, f.wave(t, WaveInput{Retry: "t2"}))
	f.build(t, pk2["t2"], true, map[string]string{"b.txt": "beta\n"})
	out = f.wave(t, WaveInput{})
	if !strings.Contains(out, "Applied the crew's work") || read(t, f.repo, "a.txt") != "alpha\n" || read(t, f.repo, "b.txt") != "beta\n" {
		t.Fatalf("after retry:\n%s", out)
	}
}

// Two Builders reporting at the same moment are each recorded exactly once, and a
// report from a superseded attempt is refused.
func TestCrewConcurrentReports(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.wave(t, WaveInput{}))
	for id, file := range map[string]string{"t1": "a.txt", "t2": "b.txt"} {
		p := pk[id]
		f.b.BuilderPacket(ctx, p)
		f.b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "all", Purpose: "red"})
		f.b.BuilderWrite(ctx, p, file, map[string]string{"t1": "alpha\n", "t2": "beta\n"}[id])
		f.b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "all"})
	}
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := 0; i < 4; i++ { // each report sent twice at once
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk[[]string{"t1", "t2"}[i%2]], Summary: "done"})
		}(i)
	}
	wg.Wait()
	st := f.state(t)
	reported := map[string]int{}
	for _, a := range st.Crew.Attempts {
		if a.Report != nil {
			reported[a.Task]++
		}
	}
	if reported["t1"] != 1 || reported["t2"] != 1 {
		t.Fatalf("reports %v, errors %v", reported, errs)
	}
	n := 0
	for _, ev := range eventsOf(t, f) {
		if ev == "task_reported" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("%d task_reported events, want 2 (errors %v)", n, errs)
	}
}

func eventsOf(t *testing.T, f *crewFixture) []string {
	t.Helper()
	h, err := f.e.open(f.item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	evs, _, err := h.log.Events()
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, ev := range evs {
		kinds = append(kinds, ev.Kind)
	}
	return kinds
}

// A superseded attempt's report is refused, even with its work done.
func TestCrewSupersededReportRefused(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.wave(t, WaveInput{}))
	p := pk["t1"]
	f.b.BuilderPacket(ctx, p)
	f.b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "all", Purpose: "red"})
	f.b.BuilderWrite(ctx, p, "a.txt", "alpha\n")
	f.b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "all"})
	f.wave(t, WaveInput{Retry: "t1"})
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: p, Summary: "done"}); err == nil || !strings.Contains(err.Error(), "superseded") {
		t.Fatalf("superseded report: %v", err)
	}
}

// A Builder's RED survives the crew's end (worktrees gone) and a fresh projection.
func TestCrewBuilderRedSurvives(t *testing.T) {
	f := newCrewRisk(t, crewRepoWithRole(t), "routine", crewCriteria(), crewTasks())
	f.runBoth(t)
	f.wave(t, WaveInput{})
	st := f.state(t) // a fresh replay of the log
	for _, c := range st.Criteria {
		if s := statusOf(st, c, "", nil); s.red == nil || s.red.Purpose != "red" {
			t.Fatalf("%s lost its RED", c.ID)
		}
	}
	res, _, err := f.e.Finish(ctx, FinishInput{Item: f.item, Summary: "x"})
	if err != nil || res.Status != StVerified {
		t.Fatalf("finish citing Builder REDs: %v %+v", err, res)
	}
}

// Another Lead session takes the item over mid-wave: the old session's ship_wave is
// refused as stale, the new one carries on.
func TestCrewLeaseTakeover(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.wave(t, WaveInput{}))
	other := New(f.e.Home, "lead")
	if _, err := other.Start(ctx, StartInput{Project: f.repo, Item: f.item, Takeover: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.Wave(ctx, WaveInput{Item: f.item}); err == nil {
		t.Fatal("the old session's ship_wave went through")
	}
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	if out, err := other.Wave(ctx, WaveInput{Item: f.item}); err != nil || !strings.Contains(out, "- t1: reported") {
		t.Fatalf("new session: %v %s", err, out)
	}
}

// An edit to the checkout during a wave is reported at the next ship_wave.
func TestCrewCheckoutDriftReported(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	invoked(t, f.wave(t, WaveInput{}))
	write(t, f.repo, "c.txt", "written outside a worktree\n")
	out := f.wave(t, WaveInput{})
	if !strings.Contains(out, "Your checkout changed during wave 1: c.txt") {
		t.Fatalf("drift:\n%s", out)
	}
}
