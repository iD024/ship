package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/snapshot"
)

var ctx = context.Background()

func sh(t *testing.T, dir, cmd string) string {
	t.Helper()
	c := exec.Command("sh", "-c", cmd)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, out)
	}
	return string(out)
}

func write(t *testing.T, root, rel, s string) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func newRepo(t *testing.T) (Repo, string) {
	t.Helper()
	d := t.TempDir()
	write(t, d, "index.html", "<h1>todo</h1>\n")
	write(t, d, "src/app.js", "// app\n")
	write(t, d, ".gitignore", "node_modules/\n")
	sh(t, d, "git init -q -b main && git config user.email t@t && git config user.name t && git add -A && git commit -qm init")
	return Repo{Root: d}, d
}

// base builds the base commit from the current snapshot, as the engine will.
func base(t *testing.T, r Repo) string {
	t.Helper()
	snap, err := snapshot.Compute(ctx, r.Root, nil, nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Base(ctx, snap.Tree, "HEAD", "SHIP base")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBaseFromDirtyTreeLeavesCheckoutAlone(t *testing.T) {
	r, d := newRepo(t)
	write(t, d, "src/app.js", "// app, edited\n")
	write(t, d, "notes.txt", "untracked\n")
	sh(t, d, "git add src/app.js") // something staged too
	before := sh(t, d, "git status --porcelain=v1 -uall && git rev-parse HEAD && git diff --cached")
	c := base(t, r)
	if after := sh(t, d, "git status --porcelain=v1 -uall && git rev-parse HEAD && git diff --cached"); after != before {
		t.Fatalf("checkout changed:\n%s\n---\n%s", before, after)
	}
	if got := sh(t, d, "git show "+c+":notes.txt"); got != "untracked\n" {
		t.Fatalf("base lacks the untracked file: %q", got)
	}
	if got := sh(t, d, "git show "+c+":src/app.js"); got != "// app, edited\n" {
		t.Fatalf("base lacks the edit: %q", got)
	}
	if p := strings.TrimSpace(sh(t, d, "git rev-parse "+c+"^")); p != strings.TrimSpace(sh(t, d, "git rev-parse HEAD")) {
		t.Fatal("base's parent is HEAD")
	}
}

func TestExcludeIsIdempotent(t *testing.T) {
	r, d := newRepo(t)
	for i := 0; i < 3; i++ {
		if err := r.EnsureExclude(ctx); err != nil {
			t.Fatal(err)
		}
	}
	ex := read(t, filepath.Join(d, ".git", "info", "exclude"))
	if strings.Count(ex, ExcludeLine) != 1 {
		t.Fatalf("exclude:\n%s", ex)
	}
	os.MkdirAll(filepath.Join(d, ".ship", "wt", "x"), 0o755)
	write(t, d, ".ship/wt/x/f", "x")
	if st := sh(t, d, "git status --porcelain -uall"); strings.Contains(st, ".ship/wt") {
		t.Fatalf(".ship/wt shows in status: %s", st)
	}
}

func TestAddCommitRemove(t *testing.T) {
	r, d := newRepo(t)
	os.MkdirAll(filepath.Join(d, "node_modules", "lib"), 0o755)
	write(t, d, "node_modules/lib/index.js", "module.exports = 1\n")
	if err := r.EnsureExclude(ctx); err != nil {
		t.Fatal(err)
	}
	b := base(t, r)
	wt := filepath.Join(d, ".ship", "wt", "t1")
	if err := r.Add(ctx, wt, "ship/it/t1", b, []string{"node_modules"}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(wt, "node_modules")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("node_modules is shared by a symlink: %v %v", fi, err)
	}
	if ok, _ := r.WorktreeExists(ctx, wt); !ok {
		t.Fatal("worktree listed")
	}
	write(t, wt, "src/app.js", "// app, by t1\n")
	write(t, wt, "src/new.js", "// new\n")
	c, changed, err := r.Commit(ctx, wt, "SHIP builder: t1", []string{"node_modules"})
	if err != nil || !changed {
		t.Fatalf("commit: %v %v", changed, err)
	}
	files := sh(t, d, "git show --name-only --format= "+c)
	if !strings.Contains(files, "src/new.js") || strings.Contains(files, "node_modules") {
		t.Fatalf("committed files: %s", files)
	}
	if author := strings.TrimSpace(sh(t, d, "git log -1 --format=%an "+c)); author != "SHIP builder" {
		t.Fatalf("author %q", author)
	}
	if got, _ := r.RefCommit(ctx, "ship/it/t1"); got != c {
		t.Fatalf("branch at %s, want %s", got, c)
	}
	// Nothing new: no commit.
	if c2, changed, err := r.Commit(ctx, wt, "again", []string{"node_modules"}); err != nil || changed || c2 != c {
		t.Fatalf("empty commit: %s %v %v", c2, changed, err)
	}
	if err := r.Remove(ctx, wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatal("worktree directory removed")
	}
	if ok, _ := r.WorktreeExists(ctx, wt); ok {
		t.Fatal("worktree pruned")
	}
	if got, _ := r.RefCommit(ctx, "ship/it/t1"); got != c {
		t.Fatal("the branch survives removal")
	}
	// The main checkout is untouched.
	if read(t, filepath.Join(d, "src/app.js")) != "// app\n" {
		t.Fatal("checkout changed")
	}
}

func TestMergeAndConflictAbort(t *testing.T) {
	r, d := newRepo(t)
	b := base(t, r)
	for _, tk := range []struct{ id, file, body string }{{"t1", "a.js", "a\n"}, {"t2", "b.js", "b\n"}, {"t3", "index.html", "<h1>t3</h1>\n"}, {"t4", "index.html", "<h1>t4</h1>\n"}} {
		wt := filepath.Join(d, ".ship", "wt", tk.id)
		if err := r.Add(ctx, wt, "ship/it/"+tk.id, b, nil); err != nil {
			t.Fatal(err)
		}
		write(t, wt, tk.file, tk.body)
		if _, _, err := r.Commit(ctx, wt, tk.id, nil); err != nil {
			t.Fatal(err)
		}
	}
	mwt := filepath.Join(d, ".ship", "wt", "_merge")
	if err := r.Add(ctx, mwt, "ship/it/integration", b, nil); err != nil {
		t.Fatal(err)
	}
	c, conflict, err := r.Merge(ctx, mwt, []string{"ship/it/t1", "ship/it/t2"})
	if err != nil || len(conflict) != 0 {
		t.Fatalf("clean merge: %v %v", conflict, err)
	}
	if read(t, filepath.Join(mwt, "a.js")) != "a\n" || read(t, filepath.Join(mwt, "b.js")) != "b\n" {
		t.Fatal("merged files")
	}
	if got, _ := r.RefCommit(ctx, "ship/it/integration"); got != c {
		t.Fatal("integration branch advanced")
	}
	c2, conflict, err := r.Merge(ctx, mwt, []string{"ship/it/t3", "ship/it/t4"})
	if err != nil || len(conflict) != 1 || conflict[0] != "index.html" || !strings.Contains(strings.Join(conflict, ""), "index.html") {
		t.Fatalf("conflict: %v %v", conflict, err)
	}
	if c2 != c {
		t.Fatalf("after an aborted merge the integration branch stays at %s, got %s", c, c2)
	}
	gitDir := strings.TrimSpace(sh(t, mwt, "git rev-parse --git-dir"))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(mwt, gitDir)
	}
	if _, err := os.Stat(filepath.Join(gitDir, "MERGE_HEAD")); !os.IsNotExist(err) {
		t.Fatal("MERGE_HEAD left behind")
	}
	if st := sh(t, mwt, "git status --porcelain"); st != "" {
		t.Fatalf("merge worktree not clean: %s", st)
	}
	if got, _ := r.RefCommit(ctx, "ship/it/t3"); got == "" {
		t.Fatal("both branches are kept")
	}
}

func TestApplyBack(t *testing.T) {
	r, d := newRepo(t)
	b := base(t, r)
	wt := filepath.Join(d, ".ship", "wt", "t1")
	if err := r.Add(ctx, wt, "ship/it/t1", b, nil); err != nil {
		t.Fatal(err)
	}
	write(t, wt, "index.html", "<h1>todo</h1>\n<p>due</p>\n")
	write(t, wt, "src/due.js", "// due\n")
	os.Remove(filepath.Join(wt, "src/app.js"))
	c, _, err := r.Commit(ctx, wt, "t1", nil)
	if err != nil {
		t.Fatal(err)
	}
	patch, err := r.Diff(ctx, b, c)
	if err != nil {
		t.Fatal(err)
	}
	// An unrelated edit in the checkout survives.
	write(t, d, "README.md", "mine\n")
	if err := r.ApplyCheck(ctx, patch); err != nil {
		t.Fatal(err)
	}
	if err := r.Apply(ctx, patch); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(d, "src/due.js")) != "// due\n" || read(t, filepath.Join(d, "README.md")) != "mine\n" {
		t.Fatal("applied")
	}
	if _, err := os.Stat(filepath.Join(d, "src/app.js")); !os.IsNotExist(err) {
		t.Fatal("a deletion is applied")
	}
	if staged := sh(t, d, "git diff --cached --name-only"); staged != "" {
		t.Fatalf("apply never stages: %s", staged)
	}
	// Applying again conflicts: the check refuses and nothing changes.
	if err := r.ApplyCheck(ctx, patch); err == nil {
		t.Fatal("a second apply is refused by the check")
	}
}

// A git that hangs is killed at its deadline, with no process left behind.
func TestHungGitIsKilled(t *testing.T) {
	r, d := newRepo(t)
	fake := filepath.Join(t.TempDir(), "git")
	pidFile := filepath.Join(t.TempDir(), "pid")
	write(t, filepath.Dir(fake), "git", "#!/bin/sh\necho $$ > "+pidFile+"\n(sleep 60 &)\nsleep 60\n")
	os.Chmod(fake, 0o755)
	r.GitBin = fake
	r.Timeout = 500 * time.Millisecond
	start := time.Now()
	_, err := r.git(ctx, d, 0, nil, "status")
	if err == nil || !errors.Is(err, ErrTimeout) {
		t.Fatalf("want a timeout, got %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("killed late")
	}
	pid := strings.TrimSpace(read(t, pidFile))
	if n := len(fsx.GroupMembers(atoi(pid))); n != 0 {
		t.Fatalf("%d processes survive", n)
	}
	// A git reading stdin gets EOF at once.
	write(t, filepath.Dir(fake), "git", "#!/bin/sh\ncat\n")
	r.Timeout = 5 * time.Second
	if _, err := r.git(ctx, d, 0, nil, "x"); err != nil {
		t.Fatalf("stdin is empty: %v", err)
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func TestStaleIndexLockIsReported(t *testing.T) {
	r, d := newRepo(t)
	b := base(t, r)
	wt := filepath.Join(d, ".ship", "wt", "t1")
	if err := r.Add(ctx, wt, "ship/it/t1", b, nil); err != nil {
		t.Fatal(err)
	}
	gitDir := strings.TrimSpace(sh(t, wt, "git rev-parse --absolute-git-dir"))
	lock := filepath.Join(gitDir, "index.lock")
	write(t, gitDir, "index.lock", "")
	write(t, wt, "x.js", "x\n")
	_, _, err := r.Commit(ctx, wt, "t1", nil)
	var le *LockedError
	if !errors.As(err, &le) || le.Path != lock {
		t.Fatalf("want a LockedError naming %s, got %v", lock, err)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatal("the lock is never deleted")
	}
}

func TestConcurrentCommits(t *testing.T) {
	r, d := newRepo(t)
	b := base(t, r)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, id := range []string{"t1", "t2"} {
		wt := filepath.Join(d, ".ship", "wt", id)
		if err := r.Add(ctx, wt, "ship/it/"+id, b, nil); err != nil {
			t.Fatal(err)
		}
		write(t, wt, id+".js", id+"\n")
		wg.Add(1)
		go func(i int, wt, id string) {
			defer wg.Done()
			_, _, errs[i] = r.Commit(ctx, wt, id, nil)
		}(i, wt, id)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"t1", "t2"} {
		if c, _ := r.RefCommit(ctx, "ship/it/"+id); c == b || c == "" {
			t.Fatalf("%s not committed", id)
		}
	}
}

func TestInspect(t *testing.T) {
	r, d := newRepo(t)
	b := base(t, r)
	if c, _ := r.RefCommit(ctx, "ship/it/none"); c != "" {
		t.Fatal("missing branch")
	}
	if ok, _ := r.CommitExists(ctx, b); !ok {
		t.Fatal("base exists")
	}
	if ok, _ := r.CommitExists(ctx, strings.Repeat("0", 40)); ok {
		t.Fatal("bogus commit")
	}
	if err := r.SetRef(ctx, "refs/ship/it/base", b); err != nil {
		t.Fatal(err)
	}
	if c, _ := r.RefCommit(ctx, "refs/ship/it/base"); c != b {
		t.Fatal("ref set")
	}
	// Adding a worktree whose branch already exists reuses the branch (recovery).
	wt := filepath.Join(d, ".ship", "wt", "t1")
	if err := r.Add(ctx, wt, "ship/it/t1", b, nil); err != nil {
		t.Fatal(err)
	}
	write(t, wt, "x.js", "x\n")
	c, _, _ := r.Commit(ctx, wt, "t1", nil)
	os.RemoveAll(wt) // deleted by hand
	if err := r.Add(ctx, wt, "ship/it/t1", b, nil); err != nil {
		t.Fatalf("re-adding after a manual delete: %v", err)
	}
	if read(t, filepath.Join(wt, "x.js")) != "x\n" {
		t.Fatal("the committed branch is reused")
	}
	if got, _ := r.RefCommit(ctx, "ship/it/t1"); got != c {
		t.Fatal("branch kept")
	}
}

// 0.3.5 fix: a Builder's commit leaves untracked tool output out.
func TestM35CommitLeavesToolOutputOut(t *testing.T) {
	r, d := newRepo(t)
	if err := r.EnsureExclude(ctx); err != nil {
		t.Fatal(err)
	}
	b := base(t, r)
	wt := filepath.Join(d, ".ship", "wt", "t9")
	if err := r.Add(ctx, wt, "ship/it/t9", b, nil); err != nil {
		t.Fatal(err)
	}
	for f, s := range map[string]string{"pubspec.yaml": "name: app\n", "pubspec.lock": "lock\n", "lib/main.dart": "void main() {}\n",
		".dart_tool/package_config.json": "{}", "build/unit_test_assets/x": "gen", "node_modules/a/i.js": "x"} {
		os.MkdirAll(filepath.Dir(filepath.Join(wt, f)), 0o755)
		os.WriteFile(filepath.Join(wt, f), []byte(s), 0o644)
	}
	c, _, err := r.Commit(ctx, wt, "t9", nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.git(ctx, r.Root, 0, nil, "diff", "--name-only", b, c)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(strings.Fields(out), ","); got != "lib/main.dart,pubspec.lock,pubspec.yaml" {
		t.Fatalf("committed %s", got)
	}
}
