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

func TestM36SpecStatsShowsQuotaAndBuilders(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	o := owner(f.e)
	r := f.next(t, NextInput{})
	if _, err := o.MeterQuota(ctx, f.repo, 90); err != nil {
		t.Fatal(err)
	}
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	f.next(t, NextInput{})
	if _, err := o.MeterQuota(ctx, f.repo, 84); err != nil {
		t.Fatal(err)
	}
	out, err := o.SpecStats(ctx, f.repo, "docs/shop.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"quota 90% -> 84%", "ship-builder 1", "lead-built 0", "setup 0", "Run total"} {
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
	for _, want := range []string{"Tokens (read from the conversation files of Antigravity)", "Lead:    1 conversations; input 1000, output 200, cache-read 5000, thinking 50", "Builder: 3 conversations; input 76", "P1     1 Builder conversations; input 5, output 0, cache-read 0, thinking 0", "P3     1 Builder conversations; input 70, output 30, cache-read 400, thinking 9", "not in a part's window: 1",
		"Lead and Builders together: 6476 input tokens, 5400 of them from the cache"} {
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

func TestStatsCountReviewersApart(t *testing.T) {
	t.Parallel()
	e, repo, _ := chainedSpec(t)
	e.knobs.hostConv = func(_ string, from, to time.Time) ([]host.Conversation, string) {
		return []host.Conversation{
			{ID: "lead", Created: from, Usage: host.Usage{Input: 1000, Rows: 4}},
			{ID: "b1", Parent: "lead", Agent: "ship-builder", Title: "SHIP Builder P1 T2", Created: to, Usage: host.Usage{Input: 70, Rows: 2}},
			{ID: "r1", Parent: "lead", Agent: "ship-reviewer", Title: "SHIP Reviewer P1", Created: to, Usage: host.Usage{Input: 5, Rows: 1}},
			{ID: "x1", Parent: "lead", Agent: "browser", Created: to, Usage: host.Usage{Input: 3, Rows: 1}},
		}, ""
	}
	out, err := owner(e).SpecStats(ctx, repo, "docs/shop.md")
	if err != nil {
		t.Fatal(err)
	}
	has(t, out, "  Builder: 1 conversations; input 70,", "  Reviewer: 1 conversations; input 5,", "  Other agents: 1 conversations; input 3,", "  Lead and Builders together: 1070 input tokens", "P1     1 Builder conversations; input 70,")
}

func TestSpecStatsShowsPartsRunsAndTotals(t *testing.T) {
	t.Parallel()
	e, repo, items := chainedSpec(t)
	out, err := owner(e).SpecStats(ctx, repo, "docs/shop.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"P1", "P2", "P3", items[0], items[1], items[2], "total"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "not started") {
		t.Fatalf("all parts were built:\n%s", out)
	}
	at := func(part string) int { return strings.Index(out, "\n"+part+" ") } // an item's random id can hold "P2" too
	if at("P1") < 0 || at("P1") > at("P2") || at("P2") > at("P3") {
		t.Fatalf("not in plan order:\n%s", out)
	}
}

func TestSpecStatsNotStartedPart(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	out, err := owner(e).SpecStats(ctx, repo, "docs/shop.md")
	if err != nil || !strings.Contains(out, "not started") {
		t.Fatalf("%v\n%s", err, out)
	}
}
