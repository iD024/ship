package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
// committed is a commit of what the worktree at wt holds, without the shared folders.
func committed(t *testing.T, r Repo, wt, base string, share ...string) string {
	t.Helper()
	tree, err := r.WithoutShared(ctx, strings.TrimSpace(sh(t, wt, "git add -A && git write-tree")), base, share)
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Base(ctx, tree, base, "work")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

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

func TestAddAndRemove(t *testing.T) {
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
	c := committed(t, r, wt, b, "node_modules")
	files := sh(t, d, "git show --name-only --format= "+c)
	if !strings.Contains(files, "src/new.js") || strings.Contains(files, "node_modules") {
		t.Fatalf("committed files: %s", files)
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
	if got, _ := r.RefCommit(ctx, "ship/it/t1"); got != b {
		t.Fatal("the branch survives removal")
	}
	// The main checkout is untouched.
	if read(t, filepath.Join(d, "src/app.js")) != "// app\n" {
		t.Fatal("checkout changed")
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

func TestInspect(t *testing.T) {
	r, d := newRepo(t)
	b := base(t, r)
	if c, _ := r.RefCommit(ctx, "ship/it/none"); c != "" {
		t.Fatal("missing branch")
	}
	if c, _ := r.RefCommit(ctx, b); c != b {
		t.Fatal("base exists")
	}
	if c, _ := r.RefCommit(ctx, strings.Repeat("0", 40)); c != "" {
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
	sh(t, wt, "git add -A && git commit -qm t1")
	c, _ := r.RefCommit(ctx, "ship/it/t1")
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
