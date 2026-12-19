package engine

import (
	"strings"
	"testing"
)

const lintCharter = `{"schema":"ship.charter/1","preset":"none","done_checks":[{"name":"lint","command":"./lint.sh"}],"budgets":{"max_runs":80,"max_same_failure":10,"default_timeout_s":600,"max_timeout_s":3600,"idle_timeout_s":300,"max_output_mb":16}}`

// usedUpFix runs P1 until its one fix step failed and the Conductor asks the owner.
func usedUpFix(t *testing.T) *conductFx {
	t.Helper()
	f := newConduct(t, lintCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	fix := f.next(t, NextInput{})
	if fix.Step != "P1 finish fix" {
		t.Fatalf("want a fix step: %+v", fix)
	}
	f.build(t, fix.Invoke[0], false, map[string]string{"a.txt": "alpha still\n"})
	a := f.next(t, NextInput{})
	if a.Action != "ask" || !strings.Contains(a.Ask, "fix steps are used up") || !strings.Contains(a.Next, "ship_next(fix=") || !strings.Contains(a.Next, "Don't edit product files yourself") {
		t.Fatalf("want the owner ask with the fix route: %+v", a)
	}
	return f
}

// 0.3.7 F4: the owner's "fix it" after the fix steps ran out grants exactly one more
// Builder fix, with the Lead's diagnosis in its packet; the same words don't grant twice.
func TestM37OwnerFixGrant(t *testing.T) {
	f := usedUpFix(t)
	g := f.next(t, NextInput{Fix: "fix it", Hint: "lint wants the word fixed in a.txt"})
	if g.Action != "invoke" || g.Step != "P1 finish fix" || len(g.Invoke) != 1 {
		t.Fatalf("want one granted fix: %+v", g)
	}
	txt, err := f.b.BuilderPacket(ctx, reTk.FindString(g.Invoke[0].Message))
	if err != nil || !strings.Contains(txt, "The owner asked for this fix: fix it") || !strings.Contains(txt, "lint wants the word fixed") {
		t.Fatalf("granted packet: %v\n%s", err, txt)
	}
	f.build(t, g.Invoke[0], false, map[string]string{"a.txt": "alpha again\n"})
	if a := f.next(t, NextInput{Fix: "fix it"}); a.Action != "ask" {
		t.Fatalf("the same words must not grant a second fix: %+v", a)
	}
	g2 := f.next(t, NextInput{Fix: "yes fix it again please"})
	if g2.Action != "invoke" {
		t.Fatalf("new owner words grant one more: %+v", g2)
	}
	f.build(t, g2.Invoke[0], false, map[string]string{"a.txt": "alpha fixed\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") {
		t.Fatalf("after the granted fix: %+v", d)
	}
	st := stateOf(t, f.e, stateItemOf(t, f, "P1"))
	if len(st.FixGrants) != 2 || len(st.Takeovers) != 0 {
		t.Fatalf("grants %d takeovers %d", len(st.FixGrants), len(st.Takeovers))
	}
}

// 0.3.7 F4: a hand edit after the ask is recorded and counted as Lead-built.
func TestM37LeadEditAfterAskCounted(t *testing.T) {
	f := usedUpFix(t)
	write(t, f.repo, "a.txt", "alpha fixed\n")
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("after the hand edit: %+v", d)
	}
	st := stateOf(t, f.e, stateItemOf(t, f, "P1"))
	if len(st.Takeovers) != 1 || st.Takeovers[0].Reason != "after_ask" || strings.Join(st.Takeovers[0].Files, ",") != "a.txt" {
		t.Fatalf("takeovers: %+v", st.Takeovers)
	}
	out, err := f.e.SpecStats(ctx, f.repo, "docs/shop.md")
	if err != nil || !strings.Contains(out, "lead-built 1") {
		t.Fatalf("stats: %v\n%s", err, out)
	}
}
