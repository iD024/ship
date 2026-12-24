package engine

import (
	"strings"
	"testing"
)

func TestContinueFromReadyForReviewPartStartsNextPart(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	write(t, repo, ".ship/charter.json", `{"schema":"ship.charter/1","preset":"none","done_checks":[],"review":"on"}`)
	intake, _ := specIntake(t, e, repo)
	parts := []obj{
		{"id": "P1", "title": "Cart", "goal": "g", "sections": []string{"S3"}, "risk": "standard"},
		{"id": "P2", "title": "Checkout", "goal": "g", "sections": []string{"S4"}, "depends_on": []string{"P1"}},
	}
	recordSpec(t, e, intake, parts, nil, []obj{{"id": "Q1", "text": "x", "line": 8, "assume": "y"}})
	finishIntake(t, e, intake)
	b, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	p1 := reItem.FindString(b)
	if r := verifyPart(t, e, p1); r.Status != StReadyForReview {
		t.Fatalf("p1: %+v", r)
	}
	c, err := e.Start(ctx, StartInput{Project: repo, Continue: true})
	if err != nil || !strings.Contains(c, "Spec part P2 of docs/shop.md") || strings.HasPrefix(c, "SHIP item "+p1) {
		t.Fatalf("continue should start P2: %v\n%s", err, c)
	}
}

func TestCancelledPartCanBeRestarted(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	b, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	p1 := reItem.FindString(b)
	if _, err := New(e.Home, "user").Decide(ctx, p1, "cancel", "", "no"); err != nil {
		t.Fatal(err)
	}
	msg, _ := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if !strings.Contains(msg, `item=`+p1+`, kind=decision, source=user_chat, ref="restart"`) {
		t.Fatalf("idle text must say how to restart:\n%s", msg)
	}
	r, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P1"})
	if err != nil {
		t.Fatal(err)
	}
	p1b := reItem.FindString(r)
	if p1b == p1 || !strings.Contains(r, "Spec part P1 of docs/shop.md") {
		t.Fatalf("restart must create a fresh item:\n%s", r)
	}
	if _, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P2"}); err == nil || !strings.Contains(err.Error(), "depends on P1") {
		t.Fatalf("dependents stay blocked until done: %v", err)
	}
	verifyPart(t, e, p1b)
	n, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.Contains(n, "Spec part P2 of docs/shop.md") {
		t.Fatalf("%v\n%s", err, n)
	}
}

func TestUnclosedFenceShownInIntake(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	write(t, repo, "docs/shop.md", shopSpec+"\n```\nopen\n")
	e := newEngine(t, t.TempDir())
	_, b := specIntake(t, e, repo)
	if !strings.Contains(b, "L16: unclosed code fence; headings after it are not counted") {
		t.Fatalf("intake:\n%s", b)
	}
}

func TestReplanCarriesAnswersForSameQuestionText(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true) // Q1 answered "ten is fine"
	write(t, repo, "docs/shop.md", shopSpec+"\n## Admin\nAdmin screens.\n")
	r, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Replan: true})
	if err != nil {
		t.Fatal(err)
	}
	intake2 := reItem.FindString(r)
	same := []obj{{"id": "Q1", "text": "How many items fit in a cart?", "line": 8, "blocks": []string{"P1"}}}
	recordSpec(t, e, intake2, shopParts, []string{"S2"}, same)
	finishIntake(t, e, intake2)
	v := e.specViewOf(e.projectIDForTest(t, repo), "docs/shop.md")
	if !v.answered("Q1") {
		t.Fatal("answer must carry to the same question text")
	}
	// A changed text opens it again.
	write(t, repo, "docs/shop.md", shopSpec+"\n## Admin\nAdmin screens.\n\n## More\nx\n")
	r, _ = e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Replan: true})
	intake3 := reItem.FindString(r)
	recordSpec(t, e, intake3, shopParts, []string{"S2"}, []obj{{"id": "Q1", "text": "What is the cart limit?", "line": 8, "blocks": []string{"P1"}}})
	finishIntake(t, e, intake3)
	v = e.specViewOf(e.projectIDForTest(t, repo), "docs/shop.md")
	if v.answered("Q1") {
		t.Fatal("changed question text must be open again")
	}
}

func TestHalfWrittenIntakeIsNotResumed(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	pid := e.projectIDForTest(t, repo)
	_, _, _, err := e.ensureProject(ctx, repo, true)
	if err != nil {
		t.Fatal(err)
	}
	// An open intake that never got its spec_source (written the way create does, minus the source).
	b, err := e.create(ctx, StartInput{Project: repo, Request: "Build from spec docs/shop.md", Mode: "answer", Risk: "routine", Reason: "spec intake",
		meta: &specMeta{path: "docs/shop.md", role: "intake"}}, repo, pid, nil)
	if err != nil {
		t.Fatal(err)
	}
	half := reItem.FindString(b)
	out, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	if got := reItem.FindString(out); got == half || !strings.Contains(out, "Outline:") {
		t.Fatalf("a new intake with an outline was expected:\n%s", out)
	}
}

func TestDecisionRefNormalisedAndUnknownRefRefused(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	intake, _ := specIntake(t, e, repo)
	recordSpec(t, e, intake, shopParts, []string{"S2"}, shopQuestion)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "decision", Source: "user_chat", Ref: "q1", Text: "ten"}); err != nil {
		t.Fatal(err)
	}
	h, _ := e.open(intake, false, false)
	if n := h.st.Notes[len(h.st.Notes)-1]; n.Ref != "Q1" {
		t.Fatalf("ref must be stored upper-case: %+v", n)
	}
	for _, ref := range []string{"q9", "Q1234"} {
		if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "decision", Source: "user_chat", Ref: ref, Text: "x"}); err == nil {
			t.Fatalf("ref %s must be refused", ref)
		}
	}
}

func TestIntakeNextExampleUsesSmallContext(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	_, b := specIntake(t, e, repo)
	if strings.Contains(b, `"context":["S1"]`) || !strings.Contains(b, `"context":["S2"]`) || !strings.Contains(b, "(<=25% of the spec)") || !strings.Contains(b, "A section includes its subsections.") {
		t.Fatalf("intake text:\n%s", b)
	}
}
