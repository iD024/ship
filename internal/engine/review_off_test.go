package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/policy"
)

func TestReviewOffStandardEndsCheckedNotVerified(t *testing.T) {
	t.Parallel()
	e, item, _ := task(t, "standard", "test -e base", `{"review":"off"}`)
	r := finish(t, e, item)
	if r.Status != StChecked {
		t.Fatalf("review off: want %s, got %+v", StChecked, r)
	}
	out := RenderFinish(r, "")
	if !strings.HasPrefix(out, "CHECKED, NOT REVIEWED") || strings.HasPrefix(out, "VERIFIED") {
		t.Fatalf("render:\n%s", out)
	}
	if !Terminal(StChecked) {
		t.Fatal("checked is terminal")
	}
	// A second finish on a terminal item reports it as it is.
	if r2 := finish(t, e, item); r2.Status != StChecked {
		t.Fatalf("second finish: %+v", r2)
	}
}

func TestReviewOffIsTheDefault(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	c, _, err := policy.Load(root)
	if err != nil || c.ReviewOn() {
		t.Fatalf("a repository with no charter has review off: %+v %v", c, err)
	}
}

func TestReviewOnStandardStillWaitsForReview(t *testing.T) {
	t.Parallel()
	e, item, _ := task(t, "standard", "test -e base", `{"review":"on"}`)
	if r := finish(t, e, item); r.Status != StReadyForReview {
		t.Fatalf("review on: %+v", r)
	}
}

func TestReviewOffRoutineIsUnchanged(t *testing.T) {
	t.Parallel()
	e, item, _ := task(t, "routine", "test -e base", `{"review":"off"}`)
	if r := finish(t, e, item); r.Status != StVerified {
		t.Fatalf("routine work needs no review either way: %+v", r)
	}
}

func TestReviewOffSensitiveStillNeedsReview(t *testing.T) {
	t.Parallel()
	e, item, _ := task(t, "sensitive", "test -e base", `{"review":"off"}`)
	r := finish(t, e, item)
	if r.Status == StChecked || r.Status == StVerified || len(r.Missing) == 0 {
		t.Fatalf("sensitive work needs a review or a waiver even with review off: %+v", r)
	}
	if !strings.Contains(strings.Join(r.Missing, " "), "independent review") {
		t.Fatalf("missing text: %v", r.Missing)
	}
}

func TestReviewOffNextActionAndBriefing(t *testing.T) {
	t.Parallel()
	e, item, root := task(t, "standard", "test -e base", `{"review":"off"}`)
	if r := run(t, e, item, "test -e base", "green", "AC1"); r.Evidence.Verdict != "pass" {
		t.Fatalf("green: %+v", r.Evidence)
	}
	st, err := e.Status(ctx, item, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, "Reviewer is off") || strings.Contains(st, "Request an independent review") {
		t.Fatalf("next action should skip the review:\n%s", st)
	}
	b, err := newEngine(t, e.Home).Start(ctx, StartInput{Project: root, Request: "Another change to base", Mode: "build", Risk: "standard", Reason: "r"})
	if err != nil || !strings.Contains(b, "Review: off") {
		t.Fatalf("briefing review line: %v\n%s", err, b)
	}
	b, err = newEngine(t, e.Home).Start(ctx, StartInput{Project: root, Request: "Fix the login", Mode: "debug", Risk: "sensitive", Reason: "r"})
	if err != nil || strings.Contains(b, "Review: off") || !strings.Contains(b, LedgerLine) {
		t.Fatalf("sensitive work is always reviewed, so its briefing doesn't say reviews are off: %v\n%s", err, b)
	}
	if !strings.Contains(b, "follow its practice yourself).\n") {
		t.Fatalf("with no skill file there is nothing to read:\n%s", b)
	}
}

func TestReviewValueIsValidatedAndLoweringNeedsApproval(t *testing.T) {
	t.Parallel()
	if _, err := policy.Parse([]byte(`{"schema":"ship.charter/1","review":"maybe"}`)); err == nil {
		t.Fatal(`"maybe" is not a review setting`)
	}
	on, _ := policy.Parse([]byte(`{"schema":"ship.charter/1","review":"on"}`))
	off, _ := policy.Parse([]byte(`{"schema":"ship.charter/1","review":"off"}`))
	if !off.RequiresApproval(on) {
		t.Fatal("turning review off from an approved on needs approval")
	}
	if on.RequiresApproval(off) {
		t.Fatal("turning review on is a tightening")
	}
}

func TestOldOwnerWaitingItemIsCountedNotNamed(t *testing.T) {
	t.Parallel()
	e, item, repo := task(t, "standard", "test -e base", `{"review":"on"}`)
	if r := finish(t, e, item); r.Status != StReadyForReview {
		t.Fatalf("setup: %+v", r)
	}
	now := e.Now()
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "Explain the build tooling", Mode: "answer", Risk: "routine", Reason: "r"})
	if err != nil || !strings.Contains(b, item) {
		t.Fatalf("a fresh item waiting for the owner is named: %v\n%s", err, b)
	}
	e.Now = func() time.Time { return now.Add(5 * 24 * time.Hour) }
	b, err = e.Start(ctx, StartInput{Project: repo, Request: "Explain the test layout", Mode: "answer", Risk: "routine", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b, "Waiting for the owner's review: "+item) || !strings.Contains(b, "1 earlier item(s) still wait for the owner's review") {
		t.Fatalf("an old item is counted, not named:\n%s", b)
	}
}
