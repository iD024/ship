package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/worktree"
)

// 0.3.9 A7: Builder worktrees live in the SHIP store, so a test runner or linter in the
// checkout never sees them.
func TestM39WorktreesAreOutsideTheRepo(t *testing.T) {
	t.Parallel()
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.next(t, NextInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	wt := TW(f.e, f.repo, f.item, "t1")
	if !strings.HasPrefix(wt, filepath.Join(f.e.Home, "wt")+string(filepath.Separator)) {
		t.Fatalf("worktree %s isn't in the store", wt)
	}
	if _, err := os.Stat(filepath.Join(wt, "a.txt")); err != nil {
		t.Fatal("the Builder's file isn't in its worktree")
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".ship", "wt")); !os.IsNotExist(err) {
		t.Fatal("a folder was made under .ship/wt")
	}
	// What a test runner sees in the checkout: no worktree files, no a.txt change.
	if out := sh2(t, f.repo, "find . -path ./.git -prune -o -name '*.txt' -print; git ls-files --others"); strings.Contains(out, "wt/") || strings.Contains(out, f.item) {
		t.Fatalf("the checkout sees worktree files:\n%s", out)
	}
	if out := sh2(t, f.repo, "git status --porcelain"); strings.Contains(out, f.item) || strings.Contains(out, ".ship/wt") {
		t.Fatalf("git status lists the worktrees:\n%s", out)
	}
}

// A worktree an older run made under .ship/wt is still used, listed by doctor and
// removed by ship clean.
func TestM39LegacyWorktreesStillFoundAndCleaned(t *testing.T) {
	t.Parallel()
	repo := crewRepoWithRole(t)
	e := newEngine(t, t.TempDir())
	item := "it_01LEGACYWT00000000AA"
	legacy := filepath.Join(repo, ".ship", "wt", item, "t1")
	h := worktree.Repo{Root: repo}
	head, _ := h.RefCommit(ctx, "HEAD")
	if err := h.Add(ctx, legacy, "ship/"+item+"/t1", head, nil); err != nil {
		t.Fatal(err)
	}
	pid, _ := projectIDAt(repo)
	if got := e.taskWorktree(pid, repo, item, "t1"); got != legacy {
		t.Fatalf("an in-flight legacy worktree must keep its path, got %s", got)
	}
	if got := e.taskWorktree(pid, repo, item, "t2"); !strings.HasPrefix(got, e.Home) {
		t.Fatalf("a new worktree belongs in the store, got %s", got)
	}
	// A leftover in the store as well.
	store := filepath.Join(e.Home, "wt", pid, item, "t2")
	if err := h.Add(ctx, store, "ship/"+item+"/t2", head, nil); err != nil {
		t.Fatal(err)
	}
	wts, _ := e.crewLeftovers(ctx, repo)
	if len(wts) != 2 {
		t.Fatalf("doctor should find both places, got %v", wts)
	}
	user := New(e.Home, "user")
	out, err := user.Clean(ctx, repo, item)
	if err != nil || !strings.Contains(out, legacy) || !strings.Contains(out, store) {
		t.Fatalf("clean: %v\n%s", err, out)
	}
	for _, p := range []string{legacy, store, filepath.Join(repo, ".ship", "wt"), filepath.Join(e.Home, "wt", pid)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there", p)
		}
	}
	if b := sh2(t, repo, "git worktree list | wc -l"); strings.TrimSpace(b) != "1" {
		t.Fatalf("worktrees left: %s", b)
	}
}
