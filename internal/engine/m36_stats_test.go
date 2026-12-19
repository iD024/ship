package engine

import (
	"strings"
	"testing"
)

// 0.3.6 phase 7 (§4.5): per-part stats, ship meter quota.

func TestM36MeterQuotaRecordsOnPartAndIntake(t *testing.T) {
	f := newConduct(t, autoCharter, false, twoParts()[:1])
	o := owner(f.e)
	if _, err := o.MeterQuota(ctx, f.repo, 80); err != nil { // no part started: the intake gets it
		t.Fatal(err)
	}
	f.next(t, NextInput{}) // starts P1 (a `do` step)
	if _, err := o.MeterQuota(ctx, f.repo, 70); err != nil {
		t.Fatal(err)
	}
	if _, err := o.MeterQuota(ctx, f.repo, 60); err != nil {
		t.Fatal(err)
	}
	if got := partStateOf(t, f).Quota; len(got) != 2 || got[0].Percent != 70 || got[1].Percent != 60 {
		t.Fatalf("part quota: %+v", got)
	}
	for _, bad := range []int{-1, 101} {
		if _, err := o.MeterQuota(ctx, f.repo, bad); err == nil {
			t.Fatalf("%d accepted", bad)
		}
	}
	if _, err := f.e.MeterQuota(ctx, f.repo, 50); err == nil { // an agent can't record the owner's reading
		t.Fatal("agent reading accepted")
	}
}

func TestM36SpecStatsShowsQuotaTakeoversAndRefusals(t *testing.T) {
	f := newConduct(t, autoCharter, true, twoParts()[:1])
	o := owner(f.e)
	r := f.next(t, NextInput{})
	if _, err := o.MeterQuota(ctx, f.repo, 90); err != nil {
		t.Fatal(err)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	write(t, f.repo, "a.txt", "the owner's own edit\n")
	f.next(t, NextInput{})
	if _, err := o.MeterQuota(ctx, f.repo, 84); err != nil {
		t.Fatal(err)
	}
	out, err := o.SpecStats(ctx, f.repo, "docs/shop.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"quota 90% -> 84%", "ship-builder 1", "takeovers 1", "lead-built 0", "setup 0", "Run total"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
}

func TestM36SpecStatsCountsLeadBuiltTasks(t *testing.T) {
	f := newConduct(t, partsCharter, false, twoParts()[:1])
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	f.next(t, NextInput{Done: "T1"})
	out, err := owner(f.e).SpecStats(ctx, f.repo, "docs/shop.md")
	if err != nil || !strings.Contains(out, "lead-built 1") {
		t.Fatalf("%v\n%s", err, out)
	}
}
