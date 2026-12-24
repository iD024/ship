package engine

import (
	"strings"
	"testing"
)

// conductedTwoParts runs the two-part spec through the Conductor to SPEC VERIFIED.
func conductedTwoParts(t *testing.T, f *conductFx) {
	t.Helper()
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	r = f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("not done: %+v", d)
	}
}

// 0.3.7 F5: `ship commit --spec` moves the branch to ship/<spec> when the checkout
// matches it: no new commits, the same hashes, a clean status for the run's files.
func TestM37LandFastForward(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	conductedTwoParts(t, f)
	tip := gitOut(t, f.repo, "rev-parse", "ship/shop")
	name := gitOut(t, f.repo, "symbolic-ref", "--short", "HEAD")
	dry, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", true)
	if err != nil || !strings.Contains(dry.Render(), "Would move "+name+" to ship/shop") || gitOut(t, f.repo, "rev-parse", "HEAD") == tip {
		t.Fatalf("dry run: %v\n%s", err, dry.Render())
	}
	res, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", false)
	if err != nil || !strings.Contains(res.Render(), "Landed: "+name+" now points at ship/shop") {
		t.Fatalf("land: %v\n%+v", err, res)
	}
	if gitOut(t, f.repo, "rev-parse", "HEAD") != tip {
		t.Fatal("HEAD is not the branch tip")
	}
	if st := gitOut(t, f.repo, "status", "--porcelain", "--", "a.txt", "b.txt"); st != "" {
		t.Fatalf("run files not clean:\n%s", st)
	}
	again, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", false)
	if err != nil || !strings.Contains(again.Render(), "Already landed") {
		t.Fatalf("again: %v %s", err, again.Render())
	}
}

// A file that differs from the branch is refused, and nothing moves.
func TestM37LandRefusesDiffering(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	conductedTwoParts(t, f)
	head := gitOut(t, f.repo, "rev-parse", "HEAD")
	write(t, f.repo, "b.txt", "beta and my edit\n")
	if _, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", false); err == nil || !strings.Contains(err.Error(), "b.txt") {
		t.Fatalf("want a refusal naming b.txt: %v", err)
	}
	if gitOut(t, f.repo, "rev-parse", "HEAD") != head {
		t.Fatal("HEAD moved")
	}
}

// HEAD moved since the run started: the parts are committed anew on top of it.
func TestM37LandHeadMoved(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	conductedTwoParts(t, f)
	write(t, f.repo, "other.txt", "mine\n")
	sh(t, f.repo, "git add other.txt && git commit -qm mine")
	res, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", false)
	if err != nil || res.Committed() != 2 || !strings.Contains(res.Render(), "Your branch moved since the run started") {
		t.Fatalf("head moved: %v\n%s", err, res.Render())
	}
}

// An unborn branch lands on the run's root commit.
func TestM37LandUnborn(t *testing.T) {
	t.Parallel()
	e, repo, items := unbornSpec(t)
	for _, item := range items {
		withHandle(t, e, item, func(h *handle) {
			if _, err := h.commitToBranch(ctx, h.shipBranch(ctx), ""); err != nil {
				t.Fatal(err)
			}
		})
	}
	res, err := owner(e).CommitSpec(ctx, repo, "docs/shop.md", false)
	if err != nil || res.Landed == "" {
		t.Fatalf("land unborn: %v %+v", err, res)
	}
	if gitOut(t, repo, "rev-parse", "master") != gitOut(t, repo, "rev-parse", "ship/shop") {
		t.Fatal("master is not ship/shop")
	}
	if st := gitOut(t, repo, "status", "--porcelain", "--", "cart.go", "checkout.go"); st != "" {
		t.Fatalf("not clean:\n%s", st)
	}
}

// 0.3.7 F7: a committed part leaves no crew branches (one hidden keep ref instead), its
// commit is titled by the part, and its next action is ship_next.
func TestM37TidyAndTitles(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	conductedTwoParts(t, f)
	if bs := gitOut(t, f.repo, "branch", "--list", "ship/it_*"); bs != "" {
		t.Fatalf("crew branches left:\n%s", bs)
	}
	if refs := gitOut(t, f.repo, "for-each-ref", "--format=%(refname)", "refs/ship/keep/"); strings.Count(refs, "refs/ship/keep/") != 2 {
		t.Fatalf("keep refs:\n%s", refs)
	}
	subjects := gitOut(t, f.repo, "log", "--format=%s", "ship/shop")
	if !strings.Contains(subjects, "P1: Cart") || !strings.Contains(subjects, "P2: Checkout") || strings.Contains(subjects, "built by the SHIP conductor") {
		t.Fatalf("subjects:\n%s", subjects)
	}
}

func TestM37NextActionAfterAskPointsAtShipNext(t *testing.T) {
	t.Parallel()
	f := usedUpFix(t)
	st := stateOf(t, f.e, stateItemOf(t, f, "P1"))
	n := NextAction(st, policyOf(t, f.repo), "")
	if !strings.Contains(n, "ship_next(fix=") || strings.Contains(n, "ship_finish") {
		t.Fatalf("next action after the ask: %s", n)
	}
}
