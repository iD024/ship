package engine

import (
	"os/exec"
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
