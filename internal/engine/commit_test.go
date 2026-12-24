package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// finishedOff builds a CHECKED (review off) item on top of an uncommitted edit of the
// owner's, and returns the repository.
func finishedOff(t *testing.T) (*Engine, string, string) {
	t.Helper()
	repo, home := shopRepo(t), t.TempDir()
	write(t, repo, ".ship/charter.json", `{"review":"off"}`)
	write(t, repo, "total.go", totalGo+"\n// the owner's own edit, made before the item\n")
	e := newEngine(t, home)
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "Make Discount return a percentage", Mode: "build", Risk: "standard", Reason: "callers depend on Discount"})
	if err != nil {
		t.Fatal(err)
	}
	item := reItem.FindString(b)
	setCriterion(t, e, item, Criterion{ID: "AC1", Expect: "Discount(200) == 15", Check: priceCheck, ExpectRed: true})
	write(t, repo, "price_test.go", priceTest)
	if r := run(t, e, item, priceCheck, "red", "AC1"); r.Evidence.Verdict != "fail" {
		t.Fatalf("red: %+v", r.Evidence)
	}
	write(t, repo, "price.go", priceV2)
	if r := run(t, e, item, priceCheck, "green", "AC1"); r.Evidence.Verdict != "pass" {
		t.Fatalf("green: %+v", r.Evidence)
	}
	if r := finish(t, e, item); r.Status != StChecked {
		t.Fatalf("finish: %+v", r)
	}
	return e, item, repo
}

func owner(e *Engine) *Engine {
	o := New(e.Home, "user")
	o.knobs = e.knobs
	return o
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCommitCommitsOnlyTheItemsFiles(t *testing.T) {
	t.Parallel()
	e, item, repo := finishedOff(t)
	head := gitOut(t, repo, "rev-parse", "HEAD")

	dry, err := owner(e).Commit(ctx, item, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if !dry.DryRun || gitOut(t, repo, "rev-parse", "HEAD") != head {
		t.Fatalf("a dry run commits nothing: %+v", dry)
	}
	joined := strings.Join(dry.Files, " ")
	if !strings.Contains(joined, "price.go") || !strings.Contains(joined, "price_test.go") || strings.Contains(joined, "total.go") {
		t.Fatalf("files: %v", dry.Files)
	}
	if !strings.Contains(dry.Message, "SHIP item "+item) || !strings.Contains(dry.Message, "checked, not reviewed") {
		t.Fatalf("drafted message:\n%s", dry.Message)
	}

	res, err := owner(e).Commit(ctx, item, "Discount returns a percentage", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Commit == "" || gitOut(t, repo, "rev-parse", "HEAD") != res.Commit || res.Commit == head {
		t.Fatalf("HEAD should be the new commit: %+v", res)
	}
	if got := gitOut(t, repo, "log", "-1", "--format=%s"); got != "Discount returns a percentage" {
		t.Fatalf("subject %q", got)
	}
	files := gitOut(t, repo, "show", "--name-only", "--format=", "HEAD")
	if !strings.Contains(files, "price.go") || strings.Contains(files, "total.go") {
		t.Fatalf("commit holds:\n%s", files)
	}
	// The owner's own edit is still there, unstaged and uncommitted.
	if gitOut(t, repo, "diff", "--name-only") != "total.go" || gitOut(t, repo, "diff", "--cached", "--name-only") != "" {
		t.Fatalf("total.go should still be a plain, unstaged modification:\n%s", gitOut(t, repo, "status", "--porcelain"))
	}
	// Running it again is refused instead of making an empty or duplicate commit.
	if _, err := owner(e).Commit(ctx, item, "", false); err == nil || !strings.Contains(err.Error(), "already committed") {
		t.Fatalf("second commit: %v", err)
	}
	if gitOut(t, repo, "rev-parse", "HEAD") != res.Commit {
		t.Fatal("the second run changed HEAD")
	}
}

func TestCommitRefusesWhenTheCheckoutChanged(t *testing.T) {
	t.Parallel()
	e, item, repo := finishedOff(t)
	head := gitOut(t, repo, "rev-parse", "HEAD")
	write(t, repo, "price.go", priceV2+"\n// edited after the finish\n")
	_, err := owner(e).Commit(ctx, item, "", false)
	if err == nil || !strings.Contains(err.Error(), "changed since") || !strings.Contains(err.Error(), "price.go") {
		t.Fatalf("drift: %v", err)
	}
	if gitOut(t, repo, "rev-parse", "HEAD") != head || gitOut(t, repo, "diff", "--cached", "--name-only") != "" {
		t.Fatal("a refused commit must leave HEAD and the index alone")
	}
}

func TestCommitIsTheOwnersAndNeedsAFinishedItem(t *testing.T) {
	t.Parallel()
	e, item, _ := finishedOff(t)
	if _, err := e.Commit(ctx, item, "", false); err == nil || !strings.Contains(err.Error(), "run by the user") {
		t.Fatalf("the Lead must not commit: %v", err)
	}
	// An item still waiting for review (review on) isn't committed either.
	e2, item2, _ := task(t, "standard", "test -e base", `{"review":"on"}`)
	if r := finish(t, e2, item2); r.Status != StReadyForReview {
		t.Fatalf("setup: %+v", r)
	}
	if _, err := owner(e2).Commit(ctx, item2, "", false); err == nil || !strings.Contains(err.Error(), "review-accept") {
		t.Fatalf("ready for review: %v", err)
	}
}

func TestCommitFailureLeavesNothingCommittedAndHooksAreNotRun(t *testing.T) {
	t.Parallel()
	e, item, repo := finishedOff(t)
	head := gitOut(t, repo, "rev-parse", "HEAD")
	// The commit is built from the item's finished files (commit-tree), so hooks don't run.
	write(t, repo, ".git/hooks/pre-commit", "#!/bin/sh\necho no >&2\nexit 1\n")
	sh(t, repo, "chmod +x .git/hooks/pre-commit")
	// A held ref lock makes the final update fail: nothing is committed, and a retry works.
	ref := gitOut(t, repo, "symbolic-ref", "HEAD")
	write(t, repo, ".git/"+ref+".lock", "")
	_, err := owner(e).Commit(ctx, item, "", false)
	if err == nil || !strings.Contains(err.Error(), "did not complete") {
		t.Fatalf("locked ref: %v", err)
	}
	if gitOut(t, repo, "rev-parse", "HEAD") != head || gitOut(t, repo, "diff", "--cached", "--name-only") != "" {
		t.Fatal("a failed commit must leave HEAD and the index alone")
	}
	sh(t, repo, "rm .git/"+ref+".lock")
	res, err := owner(e).Commit(ctx, item, "", false)
	if err != nil {
		t.Fatalf("retry after the lock is gone: %v", err)
	}
	if !strings.Contains(res.Render(), "no git hooks were run") {
		t.Fatalf("render:\n%s", res.Render())
	}
}

// Ship commit judges drift on an item's own files, commits from the finish tree
// with a temporary index, and `ship commit --spec` commits every finished part in order.

const (
	cartV1     = "package calc\n\n// Cart is the first version.\nfunc Cart() int { return 1 }\n"
	cartV3     = "package calc\n\n// Cart is the third part's version.\nfunc Cart() int { return 3 }\n"
	checkoutGo = "package calc\n\nfunc Checkout() int { return Cart() + 1 }\n"
	reportGo   = "package calc\n\nfunc Report() int { return 7 }\n"
)

// commitOffCharter leaves the parts uncommitted (since 0.3.10 a finish commits them), so the
// tests here commit them themselves.
const commitOffCharter = `{"schema":"ship.charter/1","preset":"none","done_checks":[],"spec":{"commit":"off"}}`

// chainedSpec finishes a three-part spec on shopSpec: P1 creates cart.go, P2 creates
// checkout.go, P3 edits cart.go and adds report.go. It returns the part items. An
// unrelated untracked file and an unrelated edit of a tracked file exist from the start.
func chainedSpec(t *testing.T) (e *Engine, repo string, items []string) {
	t.Helper()
	repo = specRepo(t)
	write(t, repo, ".ship/charter.json", commitOffCharter)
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// unbornSpec is chainedSpec on a repository that has no commit yet (git init only), the
// way a fresh project starts. Parts are verified on the checkout as usual.
func unbornSpec(t *testing.T) (e *Engine, repo string, items []string) {
	t.Helper()
	repo = t.TempDir()
	sh(t, repo, "git init -q -b master && git config user.email t@t && git config user.name t")
	write(t, repo, "go.mod", "module example.com/calc\n\ngo 1.21\n")
	write(t, repo, "calc.go", buggy)
	write(t, repo, "docs/shop.md", shopSpec)
	write(t, repo, ".ship/charter.json", commitOffCharter)
	e = newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	// Since 0.3.10 the yes brings a first commit. A run planned before that has none.
	sh(t, repo, "git update-ref -d HEAD && rm -f .git/index")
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
	t.Parallel()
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
	t.Parallel()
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
