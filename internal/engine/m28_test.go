package engine

import (
	"slices"
	"strings"
	"testing"
)

// While its review runs, the Lead's ship_status is a short waiting note that says
// whether the packet was fetched and how to retry after NO PACKET.
func TestStatusWhileReviewPending(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	st, err := e.Status(ctx, item, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{pk + " (round 1) is still running", "hasn't fetched the packet yet", "end your turn now", `"Review SHIP packet ` + pk + `."`} {
		if !strings.Contains(st, want) {
			t.Fatalf("missing %q in:\n%s", want, st)
		}
	}
	// After the verdict, status is the normal briefing again.
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"}); err != nil {
		t.Fatal(err)
	}
	if st, _ = e.Status(ctx, item, ""); !strings.Contains(st, "Repo:") || strings.Contains(st, "still running") {
		t.Fatalf("after the report:\n%s", st)
	}
}

// P2/P3 caveats are repeated in the VERIFIED result, and never block it.
func TestVerifiedListsCaveats(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	f := Finding{Severity: "P2", Title: "doc comment no longer says percent", Impact: "misleads callers", File: "price.go", Line: 3, Quote: "// Discount returns the discount for a price."}
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass_with_caveats", Summary: "ok", Findings: []Finding{f}}); err != nil {
		t.Fatal(err)
	}
	r := finish(t, e, item)
	if r.Status != StVerified || len(r.Caveats) != 1 || !strings.Contains(r.Caveats[0], "P2") || !strings.Contains(r.Caveats[0], "price.go:3") {
		t.Fatalf("%+v", r)
	}
	out := RenderFinish(r, "")
	if !strings.HasPrefix(out, "VERIFIED with 1 caveat(s).") || !strings.Contains(out, "- Caveat P2") {
		t.Fatalf("%s", out)
	}
}

func TestArgHint(t *testing.T) {
	t.Parallel()
	out := "usage: audit_ui.py [-h] [--json] [--strict] target\naudit_ui.py: error: unrecognized arguments: styles.css src/app.js\n"
	u := usageLine(out)
	got := argHint(u, out)
	for _, want := range []string{"1 positional argument(s) (target)", "refused: styles.css src/app.js", "once for each of those paths"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if argHint("usage: x [-h] files ...", "x: error: unrecognized arguments: --bad") == "" {
		t.Fatal("a refusal is always named")
	}
	if argHint(u, "usage: audit_ui.py target\nsome other error\n") != "" {
		t.Fatal("no hint without an argparse refusal")
	}
}

// A new request that repeats an open item says so; items waiting for the owner are
// listed with the command that closes them; PreInvocation doesn't send the Lead to
// "continue" an item only the owner can close.
func TestRepeatAndOwnerWaitingItems(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	if r := finish(t, e, item); r.Status != StReadyForReview {
		t.Fatalf("standard without a review waits for the owner: %+v", r)
	}
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "Discount should return a percentage, not an amount", Mode: "debug", Risk: "standard", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"This request looks like open item " + item, "waiting for the owner's review", "ship decide " + item + " review-accept", "Waiting for the owner's review: " + item} {
		if !strings.Contains(b, want) {
			t.Fatalf("missing %q in:\n%s", want, b)
		}
	}
	other, err := e.Start(ctx, StartInput{Project: repo, Request: "Explain the build tooling", Mode: "answer", Risk: "routine", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(other, "This request looks like") {
		t.Fatalf("unrelated request flagged as a repeat:\n%s", other)
	}
	list, _ := e.Status(ctx, "", repo)
	if !strings.Contains(list, "waiting for you: `ship decide "+item+" review-accept`") {
		t.Fatalf("listing:\n%s", list)
	}
	// PreInvocation names an actionable item first.
	out := string(e.Hook(ctx, "PreInvocation", hookIn(t, map[string]any{"conversationId": "c1", "rootConversationId": "c1", "cwd": repo})))
	if strings.Contains(out, item) || !strings.Contains(out, "/ship continue") {
		t.Fatalf("an actionable item comes first: %s", out)
	}
}

func TestPreInvocationOwnerWaitingOnly(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	finish(t, e, item)
	out := string(e.Hook(ctx, "PreInvocation", hookIn(t, map[string]any{"conversationId": "c2", "rootConversationId": "c2", "cwd": repo})))
	if !strings.Contains(out, item) || !strings.Contains(out, "waiting for the owner's review") || strings.Contains(out, "/ship continue") {
		t.Fatalf("%s", out)
	}
}

// M2.8: Debug no longer names the UI design skills.
func TestDebugSkipsUISkills(t *testing.T) {
	t.Parallel()
	s := &State{Mode: "debug"}
	if got := skillsFor(s, []string{"index.html", "src/app.js"}); len(got) != 1 || got[0] != "systematic-debugging" {
		t.Fatalf("%v", got)
	}
	s = &State{Mode: "build", Criteria: []Criterion{{ID: "AC1"}}}
	if got := skillsFor(s, []string{"index.html"}); !slices.Contains(got, "taste-skill") {
		t.Fatalf("build with UI files keeps the UI skills: %v", got)
	}
}
