package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// M2.5 regressions: lighter reviews and fewer calls without a weaker gate.

// The todo-app run lost a review round because an editor added blank lines at the end
// of files while the Reviewer worked. A cosmetic change keeps the report and the review.
func TestCosmeticEditKeepsReport(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	write(t, repo, "total.go", totalGo+"\n\n")
	out, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"})
	if err != nil || !strings.Contains(out, "trailing whitespace") {
		t.Fatalf("a cosmetic edit must not reject the report: %v\n%s", err, out)
	}
	r := finish(t, e, item)
	if r.Status != StVerified || r.ReviewPacket != pk {
		t.Fatalf("the review covers the cosmetic edit: %+v", r)
	}
}

func TestCosmeticEditAfterPassStillVerifies(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"}); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "price.go", strings.ReplaceAll(priceV2, "\n", "  \n"))
	if r := finish(t, e, item); r.Status != StVerified {
		t.Fatalf("trailing spaces must not void the review: %+v", r)
	}
	evs := readEvents(t, e, item)
	if !strings.Contains(evs, `"review_carried"`) {
		t.Fatal("the carry-over must be recorded")
	}
}

func TestRealEditAfterPassIsStale(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"}); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "total.go", strings.Replace(totalGo, "price - Discount(price)", "price - Discount(price)*price/100", 1))
	if r := finish(t, e, item); r.Status != StReadyForReview {
		t.Fatalf("a code change after the review must not verify: %+v", r)
	}
	// Indentation is a real change (it changes Python programs).
	e2, item2, repo2 := provenStandard(t, "standard")
	pk2 := requestReview(t, e2, item2, "")
	write(t, repo2, "price.go", strings.ReplaceAll(priceV2, "\t", "    "))
	if _, err := reviewer(e2).Report(ctx, ReportInput{Packet: pk2, Verdict: "pass", Summary: "ok"}); err == nil {
		t.Fatal("an indentation change must reject the report")
	}
}

// Marking plan steps is progress, not a requirement: it never voids a review.
func TestStepProgressKeepsReview(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Steps: []Step{{Title: "change Discount"}, {Title: "review"}}}); err != nil {
		t.Fatal(err)
	}
	pk := requestReview(t, e, item, "")
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "step", StepID: "S1", Status: "done"}); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"}); err != nil {
		t.Fatalf("step progress must not reject the report: %v", err)
	}
	if r := finish(t, e, item); r.Status != StVerified {
		t.Fatalf("%+v", r)
	}
	// Changing the plan itself is still a requirements change.
	e2, item2, _ := provenStandard(t, "standard")
	e2.Record(ctx, RecordInput{Item: item2, Kind: "plan", Steps: []Step{{Title: "a"}}})
	pk2 := requestReview(t, e2, item2, "")
	e2.Record(ctx, RecordInput{Item: item2, Kind: "plan", Steps: []Step{{Title: "a"}, {Title: "b"}}})
	if _, err := reviewer(e2).Report(ctx, ReportInput{Packet: pk2, Verdict: "pass", Summary: "ok"}); err == nil {
		t.Fatal("a changed plan must reject the report")
	}
}

func TestLegacyScopeStillMatches(t *testing.T) {
	t.Parallel()
	s := &State{Criteria: []Criterion{{ID: "AC1", Expect: "x", Check: "y"}}, Plan: []Step{{ID: "S1", Title: "t", Status: "doing"}}}
	legacy := s.legacyScopeDigest()
	if legacy == s.scopeDigest() || !s.scopeMatches(legacy) || !s.scopeMatches(s.scopeDigest()) {
		t.Fatal("0.2.0 requests must keep matching while their plan is unchanged")
	}
}

// ship_review_request reruns stale proof itself, and refuses when a check fails.
func TestReviewRequestRefreshesProof(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	write(t, repo, "price.go", priceV2+"\n// tweak\n")
	out, err := e.RequestReview(ctx, ReviewRequestInput{Item: item})
	if err != nil || rePk.FindString(out) == "" {
		t.Fatalf("%v\n%s", err, out)
	}
	txt, _ := reviewer(e).ReviewPacketText(ctx, rePk.FindString(out))
	if !strings.Contains(txt, "passes on the reviewed snapshot") {
		t.Fatalf("the packet must show current proof:\n%s", txt)
	}
	write(t, repo, "price.go", priceV1)
	out, err = e.RequestReview(ctx, ReviewRequestInput{Item: item})
	if err != nil || !strings.HasPrefix(out, "Refused") || !strings.Contains(out, "AC1") {
		t.Fatalf("a failing check must refuse the review: %v\n%s", err, out)
	}
}

// One ship_run call records every RED, then every GREEN.
func TestRunCriteriaAll(t *testing.T) {
	t.Parallel()
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "percent discount and a total test", Mode: "build", Risk: "routine", Reason: "small",
		Criteria: []Criterion{
			{ID: "AC1", Expect: "Discount(200) == 15", Check: priceCheck, ExpectRed: true},
			{ID: "AC2", Expect: "Total(200) == 170", Check: "go test -run TestTotal ./...", ExpectRed: true},
		},
		Plan: []Step{{Title: "discount"}, {Title: "total"}}})
	if err != nil {
		t.Fatal(err)
	}
	item := reItem.FindString(b)
	st := loadState(t, e, item)
	if len(st.Plan) != 2 || len(st.Criteria) != 2 {
		t.Fatalf("ship_start must record criteria and plan: %+v %+v", st.Plan, st.Criteria)
	}
	if out, _ := e.RunCriteria(ctx, item, "green"); !strings.Contains(out, "still needs its RED") {
		t.Fatalf("green before red must say what's missing:\n%s", out)
	}
	write(t, repo, "price_test.go", priceTest)
	write(t, repo, "total_test.go", "package shop\n\nimport \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tif Total(200) != 170 {\n\t\tt.Fatal(Total(200))\n\t}\n}\n")
	out, err := e.RunCriteria(ctx, item, "red")
	if err != nil || !strings.Contains(out, "Every criterion that needs one has a valid RED") {
		t.Fatalf("%v\n%s", err, out)
	}
	write(t, repo, "price.go", priceV2)
	write(t, repo, "total.go", "package shop\n\n// Total charges a price after its percentage discount.\nfunc Total(price int) int { return price - price*Discount(price)/100 }\n")
	out, err = e.RunCriteria(ctx, item, "green")
	if err != nil || !strings.Contains(out, "Every criterion has current proof") {
		t.Fatalf("%v\n%s", err, out)
	}
	if r := finish(t, e, item); r.Status != StVerified {
		t.Fatalf("%+v", r)
	}
	if _, err := e.Run(ctx, RunInput{Item: item, Command: "true", Criterion: "all"}, nil); err == nil {
		t.Fatal("criterion=all with a command must be refused")
	}
}

// After a failed round, standard work gets a delta packet with the earlier findings.
// Sensitive work keeps full packets.
func TestDeltaPacketAfterFailedRound(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "fail", Summary: "missed caller", Findings: []Finding{missedCaller}}); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "total.go", "package shop\n\n// Total charges a price after its percentage discount.\nfunc Total(price int) int { return price - price*Discount(price)/100 }\n")
	pk2 := requestReview(t, e, item, "")
	txt, _ := reviewer(e).ReviewPacketText(ctx, pk2)
	for _, want := range []string{"Findings from the previous round (" + pk + ")", "Total still subtracts Discount as an amount", "Diff since the previous round"} {
		if !strings.Contains(txt, want) {
			t.Errorf("delta packet lacks %q", want)
		}
	}
	if strings.Contains(txt, "+func Discount(price int) int {") {
		t.Errorf("the delta must not repeat the reviewed Discount change:\n%s", txt)
	}

	s, sitem, srepo := provenStandard(t, "sensitive")
	spk := requestReview(t, s, sitem, "")
	reviewer(s).Report(ctx, ReportInput{Packet: spk, Verdict: "fail", Summary: "x", Findings: []Finding{missedCaller}})
	write(t, srepo, "total.go", "package shop\n\nfunc Total(price int) int { return price - price*Discount(price)/100 }\n")
	txt, _ = reviewer(s).ReviewPacketText(ctx, requestReview(t, s, sitem, ""))
	if strings.Contains(txt, "Diff since the previous round") || !strings.Contains(txt, "+func Discount(price int) int {") {
		t.Errorf("sensitive work must get the full diff:\n%s", txt)
	}
}

func TestCapDiff(t *testing.T) {
	t.Parallel()
	d := "diff --git a/a.go b/a.go\n+" + strings.Repeat("x", 50) + "\ndiff --git a/b.go b/b.go\n+y\ndiff --git a/c.go b/c.go\n+z\n"
	got, omitted, cut := capDiff(d, 40)
	if !cut || len(got) > 40 || strings.Join(omitted, ",") != "a.go (cut),b.go,c.go" {
		t.Fatalf("%q %v %v", got, omitted, cut)
	}
	if got, omitted, cut := capDiff(d, len(d)); cut || got != d || omitted != nil {
		t.Fatal("a small diff is unchanged")
	}
}

func TestStatsCountsCalls(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "routine")
	e.RecordCall(item, "ship_start", 10*time.Millisecond, false)
	e.RecordCall(item, "ship_run", time.Second, false)
	e.RecordCall(item, "ship_run", time.Second, true)
	finish(t, e, item)
	out, err := e.Stats(item)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SHIP tool calls: 3 (1 returned an error): ship_run 2, ship_start 1", "green 1, red 1", "last result: verified"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats lacks %q:\n%s", want, out)
		}
	}
	if ItemIn("Item "+item+" started") != item {
		t.Error("ItemIn")
	}
}

func readEvents(t *testing.T, e *Engine, item string) string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(e.Home, "projects", "*", "items", item, "events.jsonl"))
	if len(m) == 0 {
		t.Fatal("no log")
	}
	b, _ := os.ReadFile(m[0])
	return string(b)
}

func loadState(t *testing.T, e *Engine, item string) *State {
	t.Helper()
	h, err := e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	return h.st
}
