package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/host"
)

// 0.3.6 phase 7 (§4.5): per-part stats, ship meter quota.

func TestM36MeterQuotaRecordsOnPartAndIntake(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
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
	t.Parallel()
	f := newConduct(t, partsCharter, false, twoParts()[:1])
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	f.next(t, NextInput{Done: "T1"})
	out, err := owner(f.e).SpecStats(ctx, f.repo, "docs/shop.md")
	if err != nil || !strings.Contains(out, "lead-built 1") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestM38SpecStatsTokens(t *testing.T) {
	t.Parallel()
	e, repo, _ := chainedSpec(t)
	e.knobs.hostConv = func(root string, from, to time.Time) ([]host.Conversation, string) {
		return []host.Conversation{
			{ID: "lead", Created: from, Usage: host.Usage{Input: 1000, Output: 200, CacheRead: 5000, Thinking: 50, Rows: 4}},
			{ID: "b1", Parent: "lead", Created: to, Usage: host.Usage{Input: 70, Output: 30, CacheRead: 400, Thinking: 9, Rows: 2}},
			{ID: "b2", Parent: "lead", Title: "SHIP Builder P1 T2", Created: to, Usage: host.Usage{Input: 5, Rows: 1}},
			{ID: "b0", Parent: "lead", Created: from.Add(-100 * time.Hour), Usage: host.Usage{Input: 1, Rows: 1}},
		}, ""
	}
	out, err := owner(e).SpecStats(ctx, repo, "docs/shop.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Tokens (Antigravity, read from its conversation files)", "Lead:    1 conversations; input 1000, output 200, cache-read 5000, thinking 50", "Builder: 3 conversations; input 76", "P1     1 Builder conversations; input 5, output 0, cache-read 0, thinking 0", "P3     1 Builder conversations; input 70, output 30, cache-read 400, thinking 9", "not in a part's window: 1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
}

func TestM38SpecStatsTokensQuiet(t *testing.T) {
	t.Parallel()
	e, repo, _ := chainedSpec(t)
	e.knobs.hostConv = func(string, time.Time, time.Time) ([]host.Conversation, string) { return nil, "not found" }
	out, _ := owner(e).SpecStats(ctx, repo, "docs/shop.md")
	if strings.Contains(out, "Tokens") {
		t.Fatalf("nothing found must print nothing:\n%s", out)
	}
	e.knobs.hostConv = func(string, time.Time, time.Time) ([]host.Conversation, string) {
		return []host.Conversation{{ID: "x"}}, ""
	}
	out, _ = owner(e).SpecStats(ctx, repo, "docs/shop.md")
	if !strings.Contains(out, "Tokens: unknown") {
		t.Fatalf("found but undecodable:\n%s", out)
	}
}
