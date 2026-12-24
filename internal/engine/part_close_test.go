package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A part closes with its commit in the same call, whoever finishes it, and
// SPEC VERIFIED means everything the plan built is committed on a branch git can read.

// handBuilt starts the next part with ship_start, builds it by hand and finishes it with
// ship_finish, the way a Lead that doesn't use ship_next does.
func handBuilt(t *testing.T, e *Engine, repo, file, word string) (item, out string) {
	t.Helper()
	item, _ = startPartItem(t, e, repo)
	buildPart(t, e, repo, item, [][2]string{{file, word + "\n"}}, [][2]string{{"AC1", "./check.sh " + file + " " + word}})
	r, out := finishText(t, e, item)
	if r.Status != StVerified {
		t.Fatalf("finish:\n%s", out)
	}
	return item, out
}

func TestM310ShipFinishCommitsThePartInTheSameCall(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	plannedWith(t, e, repo, twoParts(), nil, nil)
	head := gitOut(t, repo, "rev-parse", "HEAD")
	_, out := handBuilt(t, e, repo, "a.txt", "alpha")
	if n := gitOut(t, repo, "rev-list", "--count", head+"..ship/shop"); n != "1" {
		t.Fatalf("P1 must be committed by ship_finish, commits: %s\n%s", n, out)
	}
	if !strings.Contains(out, "ommitted to ship/shop") {
		t.Fatalf("the result must name the commit:\n%s", out)
	}
	if s := gitOut(t, repo, "log", "-1", "--format=%s", "ship/shop"); !strings.HasPrefix(s, "P1: ") {
		t.Fatalf("subject %q", s)
	}
	item, out := handBuilt(t, e, repo, "b.txt", "beta")
	if !strings.Contains(out, "SPEC VERIFIED") || gitOut(t, repo, "rev-list", "--count", head+"..ship/shop") != "2" {
		t.Fatalf("last part:\n%s", out)
	}
	if st := stateOf(t, e, item); st.PartSummary == "" || st.BranchCommit == nil {
		t.Fatalf("the part is not closed: %+v", st.BranchCommit)
	}
}

// The owner's acceptance closes a part that waited for review, commit included.
func TestM310ReviewAcceptCommitsThePart(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	parts := twoParts()[:1]
	parts[0]["risk"] = "sensitive"
	plannedWith(t, e, repo, parts, nil, nil)
	item, _ := startPartItem(t, e, repo)
	buildPart(t, e, repo, item, [][2]string{{"a.txt", "alpha\n"}}, [][2]string{{"AC1", "./check.sh a.txt alpha"}})
	if _, err := owner(e).Decide(ctx, item, "waive", "review", "no reviewer here"); err != nil {
		t.Fatal(err)
	}
	if r, out := finishText(t, e, item); r.Status != StReadyForReview {
		t.Fatalf("want ready_for_review:\n%s", out)
	}
	if _, err := owner(e).Decide(ctx, item, "review-accept", "", "fine"); err != nil {
		t.Fatal(err)
	}
	if gitOut(t, repo, "show", "ship/shop:a.txt") != "alpha" {
		t.Fatal("the accepted part is not on the branch")
	}
}

// The P12 case: the part's files were in the checkout before its item started, so base and
// finish trees are the same, yet the branch doesn't have them.
func TestM310PartCommitIsJudgedAgainstTheBranch(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	if r = f.next(t, NextInput{}); r.Step != "P2 wave 1" {
		t.Fatalf("%+v", r)
	}
	write(t, f.repo, "stray.txt", "the owner's own file\n")
	// P2's first item is cancelled after its file reached the checkout; a new one starts.
	write(t, f.repo, "b.txt", "beta\n")
	if _, err := owner(f.e).Decide(ctx, partItem(t, f, "P2"), "cancel", "", "start over"); err != nil {
		t.Fatal(err)
	}
	b, err := f.e.Start(ctx, StartInput{Project: f.repo, Spec: "docs/shop.md", Part: "P2"})
	if err != nil {
		t.Fatal(err)
	}
	item := reItem.FindString(b)
	if _, err := owner(f.e).Decide(ctx, item, "waive", "red:AC1", "it was built before"); err != nil {
		t.Fatal(err)
	}
	res, out := finishText(t, f.e, item)
	if res.Status != StVerified {
		t.Fatalf("finish:\n%s", out)
	}
	if st := stateOf(t, f.e, item); st.BaseTree != st.LastFinish.Tree {
		t.Fatal("the fixture must have equal base and finish trees")
	}
	if got := gitOut(t, f.repo, "show", "--name-only", "--format=", "ship/shop"); got != "b.txt" {
		t.Fatalf("P2's commit holds %q\n%s", got, out)
	}
	if !strings.Contains(out, "stray.txt") {
		t.Fatalf("a differing file outside the part must be named:\n%s", out)
	}
	if d := f.next(t, NextInput{}); d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") {
		t.Fatalf("%+v", d)
	}
}

// A part whose files are already on the branch closes without a commit and never sticks.
func TestM310PartWithNoChangesCloses(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	write(t, repo, "b.txt", "beta\n")
	sh(t, repo, "git add b.txt && git commit -qm 'b is there already'")
	plannedWith(t, e, repo, twoParts(), nil, nil)
	handBuilt(t, e, repo, "a.txt", "alpha")
	item, _ := startPartItem(t, e, repo)
	if _, err := owner(e).Decide(ctx, item, "waive", "red:AC1", "it was built before"); err != nil {
		t.Fatal(err)
	}
	r, out := finishText(t, e, item)
	if r.Status != StVerified || !strings.Contains(out, "no changes") {
		t.Fatalf("finish:\n%s", out)
	}
	d, err := e.Next(ctx, NextInput{Project: repo})
	if err != nil || d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") {
		t.Fatalf("%v %+v", err, d)
	}
	res, err := owner(e).CommitSpec(ctx, repo, "docs/shop.md", false)
	if err != nil || res.Landed == "" {
		t.Fatalf("land: %v %+v", err, res)
	}
}

// A 0.3.9 run can hold a finished part without a commit: landing must not pass over it.
func TestM310LandingRefusesAFinishedPartWithoutACommit(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	conductedTwoParts(t, f)
	item := partItem(t, f, "P2")
	dropLastEvents(t, f.e, item, "branch_commit")
	sh(t, f.repo, "git update-ref refs/heads/ship/shop ship/shop~1")
	if _, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", false); err == nil || !strings.Contains(err.Error(), "P2") {
		t.Fatalf("want a refusal naming P2, got %v", err)
	}
	if d := f.next(t, NextInput{}); d.Action != "done" || gitOut(t, f.repo, "show", "ship/shop:b.txt") != "beta" {
		t.Fatalf("ship_next must commit it: %+v", d)
	}
}

func TestM310SpecIsNotVerifiedWithAnUncommittedPlanFile(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	conductedTwoParts(t, f)
	write(t, f.repo, "a.txt", "alpha, edited after the finish\n")
	d := f.next(t, NextInput{})
	if d.Action == "done" || strings.Contains(d.Report+d.Ask, "SPEC VERIFIED") || !strings.Contains(d.Ask, "a.txt") {
		t.Fatalf("an uncommitted plan file must block SPEC VERIFIED: %+v", d)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	name := gitOut(t, f.repo, "symbolic-ref", "--short", "HEAD")
	d = f.next(t, NextInput{})
	if d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") || !strings.Contains(d.Report, "branch ship/shop") || !strings.Contains(d.Report, name+" has not moved yet") {
		t.Fatalf("the report must name the branch and say %s hasn't moved: %+v", name, d)
	}
}

// ---------- the item's base ----------

func loseBase(t *testing.T, e *Engine, repo, item, how string) {
	t.Helper()
	damage(t, repo, stateOf(t, e, item).BaseTree, how)
}

// The base tree is gone and the checkout has moved on, so it can't be written again.
func TestM310LostBaseIsReplacedNotCancelled(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"empty", "delete"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			repo := partsRepo(t, partsCharter, false)
			e := newEngine(t, t.TempDir())
			plannedWith(t, e, repo, twoParts(), nil, nil)
			handBuilt(t, e, repo, "a.txt", "alpha")
			item, _ := startPartItem(t, e, repo)
			loseBase(t, e, repo, item, how)
			run(t, e, item, "./check.sh b.txt beta", "red", "AC1")
			write(t, repo, "b.txt", "beta\n")
			run(t, e, item, "./check.sh b.txt beta", "green", "AC1")
			if err := checkTree(ctx, repo, stateOf(t, e, item).BaseTree); err != nil {
				t.Fatalf("ship_run must leave a readable base: %v", err)
			}
			if _, err := e.Start(ctx, StartInput{Project: repo, Continue: true}); err != nil {
				t.Fatalf("continue: %v", err)
			}
			r, out := finishText(t, e, item)
			if r.Status != StVerified || gitOut(t, repo, "show", "--name-only", "--format=", "ship/shop") != "b.txt" {
				t.Fatalf("finish:\n%s", out)
			}
		})
	}
}

func TestM310ContinueSurvivesLostTrees(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	plannedWith(t, e, repo, twoParts(), nil, nil)
	item, _ := startPartItem(t, e, repo)
	run(t, e, item, "./check.sh a.txt alpha", "red", "AC1")
	st := stateOf(t, e, item)
	write(t, repo, "a.txt", "alpha\n")
	damage(t, repo, st.BaseTree, "empty") // the start tree, and the tree of the last run
	b, err := e.Start(ctx, StartInput{Project: repo, Continue: true})
	if err != nil {
		t.Fatalf("continue after a crash: %v", err)
	}
	if !strings.Contains(b, "lost in a crash") {
		t.Fatalf("the owner must be told:\n%s", b)
	}
	if err := checkTree(ctx, repo, stateOf(t, e, item).BaseTree); err != nil {
		t.Fatal(err)
	}
}

func TestM310NextReplacesALostBase(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	r := f.next(t, NextInput{})
	loseBase(t, f.e, f.repo, partItem(t, f, "P1"), "empty")
	if w := f.next(t, NextInput{}); w.Action != "wait" { // the owner says continue after the crash
		t.Fatalf("%+v", w)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	if r = f.next(t, NextInput{}); r.Action != "invoke" || r.Step != "P2 wave 1" {
		t.Fatalf("%+v", r)
	}
	if got := gitOut(t, f.repo, "show", "--name-only", "--format=", "ship/shop"); got != "a.txt" {
		t.Fatalf("P1's commit holds %q", got)
	}
}

// ---------- hidden refs ----------

func TestM310HiddenRefsSurviveGcAndAreTidied(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	r := f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	base := stateOf(t, f.e, item).BaseTree
	write(t, f.repo, "untracked.txt", "so the base is no commit's tree\n")
	sh(t, f.repo, "git gc -q --prune=now")
	if err := checkTree(ctx, f.repo, base); err != nil {
		t.Fatalf("gc removed an open item's base: %v", err)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	r = f.next(t, NextInput{})
	sh(t, f.repo, "git gc -q --prune=now")
	if err := checkTree(ctx, f.repo, stateOf(t, f.e, item).LastFinish.Tree); err != nil {
		t.Fatalf("gc removed a finish tree: %v", err)
	}
	sh(t, f.repo, "git log --all --oneline > /dev/null && git fsck > /dev/null")
	f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
	f.next(t, NextInput{})
	if _, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", false); err != nil {
		t.Fatal(err)
	}
	if refs := gitOut(t, f.repo, "for-each-ref", "--format=%(refname)", "refs/ship/tree/"); strings.Contains(refs, item) {
		t.Fatalf("landed, but hidden refs are left:\n%s", refs)
	}
}

func TestM310CancelDropsHiddenRefs(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "routine")
	if refs := gitOut(t, repo, "for-each-ref", "refs/ship/tree/"+item+"/"); refs == "" {
		t.Fatal("an open item's base has no hidden ref")
	}
	if _, err := owner(e).Decide(ctx, item, "cancel", "", "no"); err != nil {
		t.Fatal(err)
	}
	if refs := gitOut(t, repo, "for-each-ref", "refs/ship/tree/"+item+"/"); refs != "" {
		t.Fatalf("left:\n%s", refs)
	}
}

// dropLastEvents cuts an item's log before its first event of kind, as a run recorded by an
// older engine (or cut off by a crash) would have it.
func dropLastEvents(t *testing.T, e *Engine, item, kind string) {
	t.Helper()
	_, dir, err := e.findItem(item)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "events.jsonl")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(data), `"kind":"`+kind+`"`)
	if i < 0 {
		t.Fatalf("no %s event", kind)
	}
	cut := strings.LastIndex(string(data[:i]), "\n") + 1
	if err := os.WriteFile(p, data[:cut], 0o600); err != nil {
		t.Fatal(err)
	}
}
