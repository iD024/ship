package engine

import (
	"strings"
	"testing"
	"time"
)

// M3 Day 9: the Crew block of ship stats, from a real crew run, and --compare.
func TestCrewStats(t *testing.T) {
	t.Parallel()
	f := newCrewRisk(t, crewRepoWithRole(t), "routine", crewCriteria(), crewTasks())
	pk := invoked(t, f.next(t, NextInput{}))
	secret := "ghp_" + strings.Repeat("A1b2C3d4", 5)
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha " + secret + "\n"})
	f.build(t, pk["t2"], true, map[string]string{"b.txt": "beta\n", "d.txt": "delta\n"})
	if r := f.next(t, NextInput{}); !strings.Contains(r.Ask, "Possible secret") { // applied; the finish stops on it
		t.Fatalf("%+v", r)
	}
	f.e.RecordCall(f.item, "builder:ship_write", time.Millisecond, false)
	f.e.RecordCall(f.item, "builder:ship_write", time.Millisecond, false)
	out, err := f.e.Stats(f.item)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Crew: 1 wave(s) of 1 planned, 2 Builder attempt(s) (first 2).",
		"Builder server calls: ship_write 2. Builder file reads: not visible",
		"- t1: 1 attempt(s), 1 write(s), 2 run(s), 0 refused report(s), 1 file(s) changed",
		"- t2: 1 attempt(s), 2 write(s), 2 run(s), 0 refused report(s), 2 file(s) changed",
		"Builders working at the same time:",
		"Wave 1: 2 integration check(s)",
		"Applied: 3 file(s).",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stats lack %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, secret) || strings.Contains(out, "alpha") {
		t.Fatalf("stats show file contents:\n%s", out)
	}
	// --compare against a solo item.
	solo := start(t, f.e, crewRepo(t), "build", "routine")
	cmp, err := f.e.CompareStats(f.item, solo)
	if err != nil || !strings.Contains(cmp, "Builder attempts") || !strings.Contains(cmp, "+2") || !strings.Contains(cmp, "commands run") {
		t.Fatalf("compare: %v\n%s", err, cmp)
	}
}

// Overlap counts only the time two or more Builders were at work.
func TestCrewOverlap(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	c := &Crew{Attempts: []*TaskAttempt{
		{Claimed: at(0), Report: &TaskReport{TS: at(10)}},
		{Claimed: at(4), LastSide: at(12)},
		{Claimed: at(20), Report: &TaskReport{TS: at(25)}},
		{Created: at(0)}, // never claimed
	}}
	if got := overlap(c); got != 6*time.Minute {
		t.Fatalf("overlap %s, want 6m", got)
	}
}
