package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 0.3.5: ship commit judges drift on an item's own files, commits from the finish tree
// with a temporary index, and `ship commit --spec` commits every finished part in order.

const (
	cartV1     = "package calc\n\n// Cart is the first version.\nfunc Cart() int { return 1 }\n"
	cartV3     = "package calc\n\n// Cart is the third part's version.\nfunc Cart() int { return 3 }\n"
	checkoutGo = "package calc\n\nfunc Checkout() int { return Cart() + 1 }\n"
	reportGo   = "package calc\n\nfunc Report() int { return 7 }\n"
)

// chainedSpec finishes a three-part spec on shopSpec: P1 creates cart.go, P2 creates
// checkout.go, P3 edits cart.go and adds report.go. It returns the part items. An
// unrelated untracked file and an unrelated edit of a tracked file exist from the start.
func chainedSpec(t *testing.T) (e *Engine, repo string, items []string) {
	t.Helper()
	repo = specRepo(t)
	sh(t, repo, "git add -A && git commit -qm 'spec and charter'")
	write(t, repo, "notes.txt", "my scratch notes\n")
	write(t, repo, "calc.go", buggy+"\n// the owner's own edit\n")
	e = newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	edits := []map[string]string{
		{"cart.go": cartV1},
		{"checkout.go": checkoutGo},
		{"cart.go": cartV3, "report.go": reportGo},
	}
	for i, files := range edits {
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

// buildsAt checks a commit out into a scratch directory and runs go build there.
func buildsAt(t *testing.T, repo, commit string) string {
	t.Helper()
	dir := t.TempDir()
	sh(t, repo, "git archive "+commit+" | tar -x -C "+dir)
	c := exec.Command("go", "build", "./...")
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("commit %s does not build: %v\n%s", shortID(commit), err, out)
	}
	return dir
}

func TestCommitSpecCommitsChainedPartsInOrderFromFinishTrees(t *testing.T) {
	e, repo, items := chainedSpec(t)
	startHead := gitOut(t, repo, "rev-parse", "HEAD")

	// Each part alone: P3 first is refused (it sits on top of P1's file).
	if _, err := owner(e).Commit(ctx, items[2], "", false); err == nil || !strings.Contains(err.Error(), "commit the earlier part first") || !strings.Contains(err.Error(), "cart.go") {
		t.Fatalf("P3 before P1: %v", err)
	}
	if gitOut(t, repo, "rev-parse", "HEAD") != startHead {
		t.Fatal("a refused commit moved HEAD")
	}

	dry, err := owner(e).CommitSpec(ctx, repo, "docs/shop.md", true)
	if err != nil || dry.Committed() != 3 || gitOut(t, repo, "rev-parse", "HEAD") != startHead {
		t.Fatalf("dry run: %v %+v", err, dry)
	}
	if out := dry.Render(); !strings.Contains(out, "Part P1") || !strings.Contains(out, "Part P3") || !strings.Contains(out, "Would make 3 commit(s)") {
		t.Fatalf("dry render:\n%s", out)
	}

	res, err := owner(e).CommitSpec(ctx, repo, "docs/shop.md", false)
	if err != nil || res.Committed() != 3 {
		t.Fatalf("commit spec: %v\n%+v", err, res)
	}
	if got := gitOut(t, repo, "rev-list", "--count", startHead+"..HEAD"); got != "3" {
		t.Fatalf("want 3 new commits, got %s", got)
	}
	c3 := gitOut(t, repo, "rev-parse", "HEAD")
	c2 := gitOut(t, repo, "rev-parse", "HEAD~1")
	c1 := gitOut(t, repo, "rev-parse", "HEAD~2")
	for i, c := range []string{c1, c2, c3} {
		if res.Parts[i].Result == nil || res.Parts[i].Result.Commit != c {
			t.Fatalf("part %d result: %+v want %s", i+1, res.Parts[i], c)
		}
	}
	// P1's commit has P1's version of the shared file and nothing of the later parts.
	if got := gitOut(t, repo, "show", c1+":cart.go"); got != strings.TrimSpace(cartV1) {
		t.Fatalf("P1 cart.go:\n%s", got)
	}
	if got := gitOut(t, repo, "show", "--name-only", "--format=", c1); got != "cart.go" {
		t.Fatalf("P1 commit holds:\n%s", got)
	}
	if got := gitOut(t, repo, "show", "--name-only", "--format=", c2); got != "checkout.go" {
		t.Fatalf("P2 commit holds:\n%s", got)
	}
	if got := gitOut(t, repo, "show", "--name-only", "--format=", c3); !strings.Contains(got, "cart.go") || !strings.Contains(got, "report.go") {
		t.Fatalf("P3 commit holds:\n%s", got)
	}
	if got := gitOut(t, repo, "show", c3+":cart.go"); got != strings.TrimSpace(cartV3) {
		t.Fatalf("P3 cart.go:\n%s", got)
	}
	// Every commit's tree builds, and never contains the owner's unrelated edit.
	for _, c := range []string{c1, c2, c3} {
		dir := buildsAt(t, repo, c)
		if b, _ := os.ReadFile(filepath.Join(dir, "calc.go")); strings.Contains(string(b), "owner's own edit") {
			t.Fatalf("commit %s swept in the owner's edit", shortID(c))
		}
		if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err == nil {
			t.Fatalf("commit %s swept in the untracked notes", shortID(c))
		}
	}
	// The checkout is untouched: unrelated files stay uncommitted, and the index matches HEAD.
	if gitOut(t, repo, "diff", "--name-only") != "calc.go" || gitOut(t, repo, "diff", "--cached", "--name-only") != "" {
		t.Fatalf("status:\n%s", gitOut(t, repo, "status", "--porcelain"))
	}
	if st := gitOut(t, repo, "status", "--porcelain", "--", "notes.txt", "cart.go", "checkout.go", "report.go"); st != "?? notes.txt" {
		t.Fatalf("status of the rest:\n%s", st)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "cart.go")); string(b) != cartV3 {
		t.Fatalf("the working tree's cart.go changed:\n%s", b)
	}

	// Idempotent: a second run commits nothing and says so.
	again, err := owner(e).CommitSpec(ctx, repo, "docs/shop.md", false)
	if err != nil || again.Committed() != 0 || gitOut(t, repo, "rev-parse", "HEAD") != c3 {
		t.Fatalf("second run: %v %+v", err, again)
	}
	if out := again.Render(); !strings.Contains(out, "Nothing to commit") || !strings.Contains(out, "Already committed") {
		t.Fatalf("second render:\n%s", out)
	}
	// And a single item that is already in is refused the old way.
	if _, err := owner(e).Commit(ctx, items[0], "", false); err == nil || !strings.Contains(err.Error(), "already committed") {
		t.Fatalf("P1 again: %v", err)
	}
}

func TestCommitItemsOneByOneInPlanOrder(t *testing.T) {
	e, repo, items := chainedSpec(t)
	for i, item := range items {
		res, err := owner(e).Commit(ctx, item, "", false)
		if err != nil {
			t.Fatalf("part %d: %v", i+1, err)
		}
		if !strings.Contains(res.Render(), "no git hooks were run") {
			t.Fatalf("render:\n%s", res.Render())
		}
		buildsAt(t, repo, res.Commit)
	}
}

func TestCommitRefusesOwnFileChangedByAnythingButALaterPart(t *testing.T) {
	e, repo, items := chainedSpec(t)
	head := gitOut(t, repo, "rev-parse", "HEAD")
	// P2's own file is edited after it finished; nothing in the spec explains that.
	write(t, repo, "checkout.go", checkoutGo+"\n// hand edit\n")
	_, err := owner(e).Commit(ctx, items[1], "", false)
	if err == nil || !strings.Contains(err.Error(), "changed since") || !strings.Contains(err.Error(), "checkout.go") {
		t.Fatalf("drift: %v", err)
	}
	// The spec commit commits P1, then stops at P2 and names the file; P3 is not attempted.
	res, err := owner(e).CommitSpec(ctx, repo, "docs/shop.md", false)
	if err == nil || !strings.Contains(err.Error(), "checkout.go") || !strings.Contains(err.Error(), "P2") {
		t.Fatalf("spec drift: %v", err)
	}
	if res.Committed() != 1 || len(res.Parts) != 2 || !strings.Contains(res.Render(), "Refused") {
		t.Fatalf("what was done before the refusal: %+v\n%s", res, res.Render())
	}
	if gitOut(t, repo, "rev-list", "--count", head+"..HEAD") != "1" {
		t.Fatal("only P1 should be committed")
	}
	// A change to an unrelated file never blocks.
	write(t, repo, "checkout.go", checkoutGo)
	write(t, repo, "notes.txt", "changed again\n")
	if _, err := owner(e).CommitSpec(ctx, repo, "docs/shop.md", false); err != nil {
		t.Fatalf("after putting the file back: %v", err)
	}
	if gitOut(t, repo, "rev-list", "--count", head+"..HEAD") != "3" {
		t.Fatal("all three should be committed now")
	}
}

func TestCommitRefusesWhenHeadChangedAnOwnFile(t *testing.T) {
	e, repo, items := chainedSpec(t)
	// Someone commits a different cart.go; P1 can't go on top of it.
	write(t, repo, "cart.go", "package calc\n\nfunc Cart() int { return 99 }\n")
	sh(t, repo, "git add cart.go && git commit -qm 'other cart'")
	write(t, repo, "cart.go", cartV3)
	_, err := owner(e).Commit(ctx, items[0], "", false)
	if err == nil || !strings.Contains(err.Error(), "HEAD changed cart.go") {
		t.Fatalf("base check: %v", err)
	}
}
