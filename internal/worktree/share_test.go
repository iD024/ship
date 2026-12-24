package worktree

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The first retest of 0.3.10 stopped here: a Builder's finished work could not be committed,
// because `git add` refuses an exclude that lies below a link or names an ignored path.
func TestM310SharedFoldersNeverStopOrEnterACommit(t *testing.T) {
	for _, c := range []struct {
		name, ignore string
		tracked      map[string]string // in the repository before the worktree
		share        []string
		links        string // what the worktree must have as links
	}{
		{"a folder and one inside it", "node_modules/\nsource/\n", nil, []string{"node_modules", ".venv", "source", "source/photos"}, "node_modules source"},
		{"the inner one first", "node_modules/\nsource/\n", nil, []string{"source/photos", "source"}, "source"},
		{"nothing ignored", "", nil, []string{"node_modules", "source", "source/photos"}, "node_modules source"},
		{"node_modules ignored without a slash", "node_modules\n", nil, []string{"node_modules"}, "node_modules"},
		{"only the inner folder, the outer one ignored", "source/\n", nil, []string{"source/photos"}, "source/photos"},
		{"the outer folder is tracked", "", map[string]string{"source/plants.csv": "a,b\n"}, []string{"source", "source/photos"}, "source/photos"},
		{"the only folder is tracked", "", map[string]string{"source/plants.csv": "a,b\n", "source/photos/x.png": "png"}, []string{"source"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, d := newRepo(t)
			write(t, d, ".gitignore", c.ignore)
			for f, s := range c.tracked {
				write(t, d, f, s)
			}
			sh(t, d, "git add -A && git commit -qm more")
			b := base(t, r)
			write(t, d, "node_modules/a.js", "x\n")
			write(t, d, "source/plants.csv", "a,b\n")
			write(t, d, "source/photos/x.png", "png")
			wt := filepath.Join(t.TempDir(), "wt")
			if err := r.Add(ctx, wt, "ship/it/t1", b, c.share); err != nil {
				t.Fatal(err)
			}
			for _, l := range strings.Fields(c.links) {
				if fi, err := os.Lstat(filepath.Join(wt, l)); err != nil || fi.Mode()&os.ModeSymlink == 0 {
					t.Errorf("%s is not linked: %v", l, err)
				}
			}
			if strings.Contains(strings.Join(c.share, " "), "source") && read(t, filepath.Join(wt, "source/photos/x.png")) != "png" {
				t.Error("the worktree can't read the photo")
			}
			write(t, wt, "src/app.js", "// by t1\n")
			write(t, wt, "src/new file.js", "// by t1\n")
			os.Remove(filepath.Join(wt, "index.html"))
			got, made, err := r.Commit(ctx, wt, "t1", c.share)
			if err != nil || !made {
				t.Fatalf("made=%v: %v", made, err)
			}
			if ch := strings.TrimSpace(sh(t, d, "git diff --name-status "+b+" "+got)); ch != "D\tindex.html\nM\tsrc/app.js\nA\tsrc/new file.js" {
				t.Fatalf("committed:\n%s", ch)
			}
		})
	}
}

// A tracked shared folder keeps its files in the commit, also when the worktree has a link
// in its place or changed files in it.
func TestM310TrackedSharedFolderStaysAsItWas(t *testing.T) {
	r, d := newRepo(t)
	write(t, d, "vendor/a.txt", "a\n")
	sh(t, d, "git add -A && git commit -qm vendor")
	b := base(t, r)
	wt := filepath.Join(t.TempDir(), "wt")
	if err := r.Add(ctx, wt, "ship/it/t1", b, []string{"vendor"}); err != nil {
		t.Fatal(err)
	}
	sh(t, wt, "rm -r vendor && ln -s "+filepath.Join(d, "vendor")+" vendor && echo x > new.txt")
	c, _, err := r.Commit(ctx, wt, "t1", []string{"vendor"})
	if err != nil {
		t.Fatal(err)
	}
	if ch := strings.TrimSpace(sh(t, d, "git diff --name-status "+b+" "+c)); ch != "A\tnew.txt" {
		t.Fatalf("committed:\n%s", ch)
	}
	// The same for a tree that already holds the link.
	tree := strings.TrimSpace(sh(t, wt, "git add -A && git write-tree"))
	clean, err := r.WithoutShared(ctx, tree, b, []string{"vendor", "node_modules"})
	if err != nil {
		t.Fatal(err)
	}
	if ch := strings.TrimSpace(sh(t, d, "git diff --name-status "+b+" "+clean)); ch != "A\tnew.txt" {
		t.Fatalf("the cleaned tree holds:\n%s", ch)
	}
}
