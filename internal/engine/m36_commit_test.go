package engine

import (
	"strings"
	"testing"
)

func withHandle(t *testing.T, e *Engine, item string, fn func(h *handle)) {
	t.Helper()
	h, err := e.open(item, true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer h.log.Release(h.w)
	fn(h)
}

// commitToBranch writes the part's finish tree on ship/<slug> and nowhere else.
func TestM36CommitToBranchLeavesTheCheckoutAlone(t *testing.T) {
	e, repo, items := chainedSpec(t)
	head := gitOut(t, repo, "rev-parse", "HEAD")
	status := gitOut(t, repo, "status", "--porcelain")
	var commits []string
	for i, item := range items {
		withHandle(t, e, item, func(h *handle) {
			branch := h.shipBranch(ctx)
			if branch != "ship/shop" {
				t.Fatalf("branch %q", branch)
			}
			c, err := h.commitToBranch(ctx, branch, "")
			if err != nil {
				t.Fatalf("part %d: %v", i+1, err)
			}
			if again, err := h.commitToBranch(ctx, branch, ""); err != nil || again != c {
				t.Fatalf("part %d rerun: %v %s want %s", i+1, err, again, c)
			}
			commits = append(commits, c)
			if tip := gitOut(t, repo, "rev-parse", "refs/heads/ship/shop"); tip != c {
				t.Fatalf("tip %s want %s", tip, c)
			}
			msg := gitOut(t, repo, "log", "-1", "--format=%B", c)
			for _, want := range []string{"Ship-Run: " + h.st.run(), "Ship-Part: " + h.st.SpecPart, "SHIP item " + item} {
				if !strings.Contains(msg, want) {
					t.Fatalf("message lacks %q:\n%s", want, msg)
				}
			}
		})
		// HEAD, the index and the working tree never move.
		if gitOut(t, repo, "rev-parse", "HEAD") != head || gitOut(t, repo, "diff", "--cached", "--name-only") != "" || gitOut(t, repo, "status", "--porcelain") != status {
			t.Fatalf("part %d touched the checkout:\n%s", i+1, gitOut(t, repo, "status", "--porcelain"))
		}
		if bc := stateOf(t, e, item).BranchCommit; bc == nil || bc.Commit != commits[i] || bc.Branch != "ship/shop" || bc.Part != "P"+string(rune('1'+i)) {
			t.Fatalf("branch_commit %d: %+v", i+1, bc)
		}
	}
	// One commit per part, chained: the first sits on HEAD, each next on the previous.
	if gitOut(t, repo, "rev-list", "--count", head+"..ship/shop") != "3" {
		t.Fatal("want three commits on the branch")
	}
	if gitOut(t, repo, "rev-parse", commits[0]+"^") != head || gitOut(t, repo, "rev-parse", commits[1]+"^") != commits[0] || gitOut(t, repo, "rev-parse", commits[2]+"^") != commits[1] {
		t.Fatal("parents are not chained")
	}
	if got := gitOut(t, repo, "show", "--name-only", "--format=", commits[1]); got != "checkout.go" {
		t.Fatalf("P2 commit holds:\n%s", got)
	}
	if got := gitOut(t, repo, "show", commits[2]+":cart.go"); got != strings.TrimSpace(cartV3) {
		t.Fatalf("P3 cart.go:\n%s", got)
	}
	if stateOf(t, e, items[0]).BranchCommit.Base != head {
		t.Fatalf("base %q want %s", stateOf(t, e, items[0]).BranchCommit.Base, head)
	}
}

// A branch another run owns is never reused: this run gets a suffixed name.
func TestM36CommitToBranchSuffixWhenAnotherRunOwnsTheBranch(t *testing.T) {
	e, repo, items := chainedSpec(t)
	sh(t, repo, "git branch ship/shop HEAD")
	for i, item := range items[:2] {
		withHandle(t, e, item, func(h *handle) {
			run := h.st.run()
			want := "ship/shop-" + run[len(run)-6:]
			if got := h.shipBranch(ctx); got != want {
				t.Fatalf("part %d branch %q want %q", i+1, got, want)
			}
			if _, err := h.commitToBranch(ctx, want, ""); err != nil {
				t.Fatal(err)
			}
		})
	}
	if gitOut(t, repo, "rev-list", "--count", "HEAD..ship/shop") != "0" {
		t.Fatal("the other run's branch was written to")
	}
}
