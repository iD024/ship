package engine

import (
	"strings"
	"testing"
)

// unbornSpec is chainedSpec on a repository that has no commit yet (git init only), the
// way a fresh project starts. Parts are verified on the checkout as usual.
func unbornSpec(t *testing.T) (e *Engine, repo string, items []string) {
	t.Helper()
	repo = t.TempDir()
	sh(t, repo, "git init -q -b master && git config user.email t@t && git config user.name t")
	write(t, repo, "go.mod", "module example.com/calc\n\ngo 1.21\n")
	write(t, repo, "calc.go", buggy)
	write(t, repo, "docs/shop.md", shopSpec)
	write(t, repo, ".ship/charter.json", `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`)
	e = newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	for i, files := range []map[string]string{{"cart.go": cartV1}, {"checkout.go": checkoutGo}} {
		b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
		if err != nil {
			t.Fatalf("start part %d: %v", i+1, err)
		}
		item := reItem.FindString(b)
		for f, c := range files {
			write(t, repo, f, c)
		}
		if r := verifyPart(t, e, item); r.Status != StVerified && r.Status != StChecked {
			t.Fatalf("part %d: %+v", i+1, r)
		}
		items = append(items, item)
	}
	return e, repo, items
}

// 0.3.7 F1: on a repository with no commit, the first part becomes the root commit of
// ship/<spec>; the unborn branch, the index and the working tree are not touched.
func TestM37BranchCommitUnbornHead(t *testing.T) {
	e, repo, items := unbornSpec(t)
	status := gitOut(t, repo, "status", "--porcelain")
	var commits []string
	for i, item := range items {
		withHandle(t, e, item, func(h *handle) {
			c, err := h.commitToBranch(ctx, h.shipBranch(ctx), "")
			if err != nil {
				t.Fatalf("part %d: %v", i+1, err)
			}
			if again, err := h.commitToBranch(ctx, h.shipBranch(ctx), ""); err != nil || again != c {
				t.Fatalf("part %d rerun: %v %s want %s", i+1, err, again, c)
			}
			commits = append(commits, c)
		})
	}
	if n := gitOut(t, repo, "rev-list", "--count", "ship/shop"); n != "2" {
		t.Fatalf("want 2 commits on ship/shop, got %s", n)
	}
	if p := gitOut(t, repo, "rev-list", "--parents", "-n", "1", commits[0]); p != commits[0] {
		t.Fatalf("P1 is not a root commit: %s", p)
	}
	if gitOut(t, repo, "rev-parse", commits[1]+"^") != commits[0] {
		t.Fatal("P2 does not sit on P1")
	}
	if got := gitOut(t, repo, "show", commits[0]+":cart.go"); got != strings.TrimSpace(cartV1) {
		t.Fatalf("P1 cart.go:\n%s", got)
	}
	if out := gitOut(t, repo, "branch", "--list", "master"); out != "" {
		t.Fatalf("the unborn branch was created: %q", out)
	}
	if gitOut(t, repo, "status", "--porcelain") != status {
		t.Fatal("the checkout changed")
	}
	if bc := stateOf(t, e, items[0]).BranchCommit; bc == nil || bc.Base != "" {
		t.Fatalf("branch_commit base: %+v", bc)
	}
}

// 0.3.7 F1: `ship commit ITEM` on an unborn branch makes the item's files its first commit.
func TestM37CommitItemUnbornHead(t *testing.T) {
	e, repo, items := unbornSpec(t)
	res, err := owner(e).Commit(ctx, items[0], "", false)
	if err != nil {
		t.Fatal(err)
	}
	if gitOut(t, repo, "rev-parse", "master") != res.Commit {
		t.Fatal("master is not the new commit")
	}
	if p := gitOut(t, repo, "rev-list", "--parents", "-n", "1", res.Commit); p != res.Commit {
		t.Fatalf("not a root commit: %s", p)
	}
	if got := gitOut(t, repo, "show", "--name-only", "--format=", res.Commit); !strings.Contains(got, "cart.go") || strings.Contains(got, "checkout.go") {
		t.Fatalf("commit holds:\n%s", got)
	}
}
