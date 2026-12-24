package snapshot

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/policy"
)

// oldTree is the 0.3.8 implementation of the tree computation: add everything, then remove
// scratch and artifact paths. It is the reference the new code must equal.
func oldTree(t *testing.T, root string, scratch []string) string {
	t.Helper()
	ctx := context.Background()
	idx := filepath.Join(t.TempDir(), "index")
	if src, err := os.ReadFile(filepath.Join(root, ".git", "index")); err == nil {
		os.WriteFile(idx, src, 0o600)
	}
	env := []string{"GIT_INDEX_FILE=" + idx}
	out, err := Git(ctx, root, nil, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		t.Fatal(err)
	}
	untracked := strings.Split(out, "\x00")
	skip := append(ScratchFiles(untracked, scratch), policy.ToolArtifacts(root, untracked)...)
	if _, err := Git(ctx, root, env, "add", "-A", "--", "."); err != nil {
		t.Fatal(err)
	}
	for len(skip) > 0 {
		n := min(len(skip), 200)
		args := append([]string{"update-index", "--force-remove", "--"}, skip[:n]...)
		if _, err := Git(ctx, root, env, args...); err != nil {
			t.Fatal(err)
		}
		skip = skip[n:]
	}
	tree, err := Git(ctx, root, env, "write-tree")
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func put(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sh(t *testing.T, root, cmd string) {
	t.Helper()
	c := exec.Command("sh", "-c", cmd)
	c.Dir = root
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%s: %s", cmd, out)
	}
}

func TestM39SnapshotMatchesOldImplementation(t *testing.T) {
	cases := map[string]func(t *testing.T, r string){
		"clean": func(t *testing.T, r string) {},
		"ordinary untracked": func(t *testing.T, r string) {
			put(t, r, "new.txt", "x")
			put(t, r, "src/deep/a.go", "package a")
			put(t, r, "src/deep/b.go", "package b")
		},
		"tracked edit and delete": func(t *testing.T, r string) {
			put(t, r, "a.txt", "changed")
			put(t, r, "gone.txt", "g")
			sh(t, r, "git add gone.txt && git commit -qm g && rm gone.txt")
		},
		"staged new file": func(t *testing.T, r string) {
			put(t, r, "staged.txt", "s")
			sh(t, r, "git add staged.txt")
			put(t, r, "staged.txt", "s2")
		},
		"node_modules and mixed dirs": func(t *testing.T, r string) {
			put(t, r, "node_modules/x/index.js", "x")
			put(t, r, "web/node_modules/y/index.js", "y")
			put(t, r, "web/app.js", "app")
			put(t, r, "web/dist/out.js", "out")
			put(t, r, "pkg/__pycache__/m.pyc", "p")
			put(t, r, "pkg/m.py", "m")
			put(t, r, "mod.pyc", "z")
		},
		"marked build dirs": func(t *testing.T, r string) {
			put(t, r, "app/pubspec.yaml", "name: a")
			put(t, r, "app/build/o.bin", "o")
			put(t, r, "lib/build/real.txt", "no marker, so kept")
			put(t, r, "rs/Cargo.toml", "[package]")
			put(t, r, "rs/target/debug/x", "t")
		},
		"scratch globs and mixed dir": func(t *testing.T, r string) {
			put(t, r, "notes/a.md", "n")
			put(t, r, "notes/code.go", "c")
			put(t, r, "scratch/only.md", "n")
			put(t, r, "keep.md", "k")
		},
		"odd names": func(t *testing.T, r string) {
			put(t, r, "sp ace/f g.txt", "1")
			put(t, r, "naïve/ü.txt", "2")
			put(t, r, "quote\"d.txt", "3")
			put(t, r, "-dash.txt", "4")
			put(t, r, "new\nline.txt", "5")
		},
		"ignored and empty dirs": func(t *testing.T, r string) {
			put(t, r, "ignored/a.bin", "i")
			put(t, r, ".env.test", "e")
			os.MkdirAll(filepath.Join(r, "emptydir/inner"), 0o755)
		},
		"nested repository": func(t *testing.T, r string) {
			os.MkdirAll(filepath.Join(r, "vendor/sub"), 0o755)
			sh(t, filepath.Join(r, "vendor/sub"), "git init -q && git config user.email t@t && git config user.name t && echo x > f && git add f && git commit -qm c")
		},
		"symlink and exec": func(t *testing.T, r string) {
			os.Symlink("a.txt", filepath.Join(r, "link"))
			put(t, r, "run.sh", "#!/bin/sh")
			os.Chmod(filepath.Join(r, "run.sh"), 0o755)
		},
	}
	scratch := []string{"notes/*.md", "scratch/**", "**/*.tmp"}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			r := gitRepo(t)
			setup(t, r)
			put(t, r, "x.tmp", "t")
			want := oldTree(t, r, scratch)
			got, err := Compute(context.Background(), r, nil, scratch, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if got.Tree != want {
				t.Fatalf("tree %s, old implementation gave %s", got.Tree, want)
			}
		})
	}
}

func countObjects(t *testing.T, r string) int {
	t.Helper()
	out, err := Git(context.Background(), r, nil, "count-objects", "-v")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, l := range strings.Split(out, "\n") {
		var k string
		var v int
		if _, err := fmt.Sscanf(l, "%s %d", &k, &v); err == nil && (k == "count:" || k == "in-pack:") {
			n += v
		}
	}
	return n
}

func TestM39UntrackedNodeModulesAddsNoObjects(t *testing.T) {
	r := gitRepo(t)
	base := snap(t, r)
	for i := 0; i < 5000; i++ {
		put(t, r, fmt.Sprintf("node_modules/pkg%d/index.js", i%250), fmt.Sprintf("module %d", i))
		if i >= 250 { // distinct paths and contents
			put(t, r, fmt.Sprintf("node_modules/pkg%d/f%d.js", i%250, i), fmt.Sprintf("module %d", i))
		}
	}
	before := countObjects(t, r)
	start := time.Now()
	s := snap(t, r)
	took := time.Since(start)
	if after := countObjects(t, r); after != before {
		t.Fatalf("snapshot wrote %d objects into .git", after-before)
	}
	if s.ID != base.ID {
		t.Fatal("untracked tool output must not change the snapshot")
	}
	t.Logf("snapshot with 5000 untracked node_modules files: %v", took)
	// Reference only (not asserted): the old implementation, run last because it hashes them.
	start = time.Now()
	oldTree(t, r, nil)
	t.Logf("0.3.8 implementation on the same tree: %v, %d objects added", time.Since(start), countObjects(t, r)-before)
}

func TestM39KeptFilesStillHashed(t *testing.T) {
	r := gitRepo(t)
	put(t, r, "web/app.js", "app")
	put(t, r, "web/node_modules/y/i.js", "y")
	before := countObjects(t, r)
	s := snap(t, r)
	if countObjects(t, r) <= before {
		t.Fatal("a kept untracked file must be in the tree")
	}
	out, _ := Git(context.Background(), r, nil, "ls-tree", "-r", "--name-only", s.Tree)
	if !strings.Contains(out, "web/app.js") || strings.Contains(out, "node_modules") {
		t.Fatalf("tree: %s", out)
	}
}
