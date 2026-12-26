package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/worktree"
)

// A worktree an older run made under .ship/wt is listed by doctor and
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
