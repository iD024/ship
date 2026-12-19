package snapshot

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitRepo(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.email", "t@t"}, {"config", "user.name", "t"}} {
		c := exec.Command("git", args...)
		c.Dir = d
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	os.WriteFile(filepath.Join(d, "a.txt"), []byte("one\n"), 0o644)
	os.WriteFile(filepath.Join(d, ".gitignore"), []byte("ignored/\n.env.test\n"), 0o644)
	c := exec.Command("sh", "-c", "git add -A && git commit -qm init")
	c.Dir = d
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	return d
}

func snap(t *testing.T, root string, extras ...string) Snapshot {
	t.Helper()
	s, err := Compute(context.Background(), root, extras, nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSnapshotIdentity(t *testing.T) {
	r := gitRepo(t)
	s1 := snap(t, r)
	if s2 := snap(t, r); s2.ID != s1.ID {
		t.Fatal("unchanged tree must give the same snapshot")
	}
	os.WriteFile(filepath.Join(r, "a.txt"), []byte("two\n"), 0o644)
	s3 := snap(t, r)
	if s3.ID == s1.ID {
		t.Fatal("tracked edit must change snapshot")
	}
	os.WriteFile(filepath.Join(r, "new.txt"), []byte("x"), 0o644)
	s4 := snap(t, r)
	if s4.ID == s3.ID {
		t.Fatal("untracked file must change snapshot")
	}
	os.MkdirAll(filepath.Join(r, "ignored"), 0o755)
	os.WriteFile(filepath.Join(r, "ignored", "big.bin"), []byte("x"), 0o644)
	if s5 := snap(t, r); s5.ID != s4.ID {
		t.Fatal("ignored file must not change snapshot")
	}
	files, err := ChangedFiles(context.Background(), r, s1.Tree, s4.Tree)
	if err != nil || strings.Join(files, ",") != "a.txt,new.txt" {
		t.Fatalf("changed files = %v %v", files, err)
	}
	added, _ := AddedLines(context.Background(), r, s1.Tree, s4.Tree)
	if len(added) != 2 || added[0] != "a.txt:1: two" {
		t.Fatalf("added = %q", added)
	}
}

func TestExtraInputsCount(t *testing.T) {
	r := gitRepo(t)
	os.WriteFile(filepath.Join(r, ".env.test"), []byte("A=1"), 0o644)
	s1 := snap(t, r, ".env.test")
	os.WriteFile(filepath.Join(r, ".env.test"), []byte("A=2"), 0o644)
	if s2 := snap(t, r, ".env.test"); s2.ID == s1.ID {
		t.Fatal("declared extra input edit must change snapshot")
	}
}

func TestRealIndexUntouched(t *testing.T) {
	r := gitRepo(t)
	os.WriteFile(filepath.Join(r, "new.txt"), []byte("x"), 0o644)
	snap(t, r)
	out, _ := Git(context.Background(), r, nil, "status", "--porcelain")
	if !strings.Contains(out, "?? new.txt") {
		t.Fatalf("real index changed: %q", out)
	}
}

func TestEnvIdentity(t *testing.T) {
	bin := t.TempDir()
	tool := filepath.Join(bin, "mytool")
	os.WriteFile(tool, []byte("#!/bin/sh\necho 1\n"), 0o755)
	env := []string{"PATH=" + bin}
	e1 := EnvFor("mytool test ./...", "/", env, nil)
	if e1.Desc["tool_path"] != tool {
		t.Fatalf("desc = %v", e1.Desc)
	}
	if e2 := EnvFor("FOO=1 mytool other", "/", env, nil); e2.ID != e1.ID {
		t.Fatal("same tool and env must give the same environment id")
	}
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(tool, []byte("#!/bin/sh\necho 22\n"), 0o755)
	os.Chtimes(tool, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	if e3 := EnvFor("mytool test", "/", env, nil); e3.ID == e1.ID {
		t.Fatal("tool upgrade must change environment id")
	}
	if e4 := EnvFor("mytool test", "/", append(env, "CGO=1"), []string{"CGO"}); e4.ID == EnvFor("mytool test", "/", env, []string{"CGO"}).ID {
		t.Fatal("declared env var must count")
	}
}

// A same-size edit right after a commit must still change the snapshot (racy-git case).
func TestSameSizeEditRightAfterCommit(t *testing.T) {
	r := gitRepo(t)
	for i := 0; i < 20; i++ {
		os.WriteFile(filepath.Join(r, "a.txt"), []byte("one\n"), 0o644)
		c := exec.Command("sh", "-c", "git add -A && git commit -qm x --allow-empty")
		c.Dir = r
		c.Run()
		s1 := snap(t, r)
		os.WriteFile(filepath.Join(r, "a.txt"), []byte("two\n"), 0o644)
		s2 := snap(t, r)
		if s1.ID == s2.ID {
			t.Fatalf("iteration %d: same-size edit not seen", i)
		}
		s3 := snap(t, r)
		if s3.ID != s2.ID {
			t.Fatalf("iteration %d: snapshot unstable", i)
		}
	}
}

func TestNoRealIndex(t *testing.T) {
	root := t.TempDir()
	if _, err := Git(context.Background(), root, nil, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	first := snap(t, root)
	if err := os.WriteFile(filepath.Join(root, "new"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if second := snap(t, root); first.ID == second.ID {
		t.Fatal("missing input")
	}
	if _, err := os.Stat(filepath.Join(root, ".git", "index")); !os.IsNotExist(err) {
		t.Fatalf("real index was touched: %v", err)
	}
}

func TestCosmetic(t *testing.T) {
	ctx := context.Background()
	r := gitRepo(t)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(r, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.py", "def f():\n    return 1\n")
	base := snap(t, r)
	cases := []struct {
		name, body string
		want       bool
	}{
		{"extra blank line at end", "def f():\n    return 1\n\n", true},
		{"trailing spaces", "def f():   \n    return 1\n", true},
		{"crlf", "def f():\r\n    return 1\r\n", true},
		{"indentation", "def f():\n  return 1\n", false},
		{"code", "def f():\n    return 2\n", false},
	}
	for _, c := range cases {
		write("a.py", c.body)
		got, err := Cosmetic(ctx, r, base.Tree, snap(t, r).Tree)
		if err != nil || got != c.want {
			t.Errorf("%s: Cosmetic = %v, %v; want %v", c.name, got, err, c.want)
		}
	}
	write("a.py", "def f():\n    return 1\n")
	write("new.txt", "\n")
	if got, _ := Cosmetic(ctx, r, base.Tree, snap(t, r).Tree); got {
		t.Error("an added file must not be cosmetic")
	}
	os.Remove(filepath.Join(r, "new.txt"))
	if got, _ := Cosmetic(ctx, r, base.Tree, snap(t, r).Tree); !got {
		t.Error("identical trees are cosmetic")
	}
	if got, _ := Cosmetic(ctx, r, "", base.Tree); got {
		t.Error("an unknown tree is never cosmetic")
	}
}

func TestIDForMatchesCompute(t *testing.T) {
	r := gitRepo(t)
	os.WriteFile(filepath.Join(r, ".env.test"), []byte("X=1\n"), 0o644)
	s := snap(t, r, ".env.test")
	if IDFor(s.Tree, s.Extras) != s.ID {
		t.Fatal("IDFor disagrees with Compute")
	}
}

func TestScratchUntrackedLeftOut(t *testing.T) {
	r := gitRepo(t)
	globs := []string{"notes/**", "scratch/**", "**/*.notes.md"}
	scr := func() Snapshot {
		t.Helper()
		s, err := Compute(context.Background(), r, nil, globs, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s1 := scr()
	os.MkdirAll(filepath.Join(r, "notes"), 0o755)
	os.WriteFile(filepath.Join(r, "notes", "test-3.md"), []byte("my notes"), 0o644)
	os.MkdirAll(filepath.Join(r, "src"), 0o755)
	os.WriteFile(filepath.Join(r, "src", "todo.notes.md"), []byte("more"), 0o644)
	if s2 := scr(); s2.ID != s1.ID {
		t.Fatal("untracked scratch files must not change the snapshot")
	}
	if s := snap(t, r); s.ID == s1.ID {
		t.Fatal("without scratch globs the same files count")
	}
	os.WriteFile(filepath.Join(r, "notes.md"), []byte("not scratch"), 0o644)
	s3 := scr()
	if s3.ID == s1.ID {
		t.Fatal("a file outside the scratch globs must change the snapshot")
	}
	// Once tracked, a scratch path is ordinary work.
	c := exec.Command("git", "add", "notes/test-3.md")
	c.Dir = r
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	if s4 := scr(); s4.ID == s3.ID {
		t.Fatal("a staged scratch file must count")
	}
	if got := ScratchFiles([]string{"notes/a.md", "a/b.notes.md", "src/x.go", ""}, globs); strings.Join(got, ",") != "notes/a.md,a/b.notes.md" {
		t.Fatalf("scratch files = %v", got)
	}
}

// 0.3.5 fix: untracked tool output (`flutter test` in a repo without a .gitignore)
// never enters a snapshot, so running a check doesn't void its own proof.
func TestM35ToolArtifactsLeftOut(t *testing.T) {
	r := gitRepo(t)
	os.WriteFile(filepath.Join(r, "pubspec.yaml"), []byte("name: app\n"), 0o644)
	s1 := snap(t, r)
	for _, f := range []string{".dart_tool/package_config.json", "build/unit_test_assets/x", ".flutter-plugins-dependencies"} {
		os.MkdirAll(filepath.Dir(filepath.Join(r, f)), 0o755)
		os.WriteFile(filepath.Join(r, f), []byte("generated"), 0o644)
	}
	if s2 := snap(t, r); s2.ID != s1.ID {
		t.Fatal("tool output must not change the snapshot")
	}
	os.MkdirAll(filepath.Join(r, "lib"), 0o755)
	os.WriteFile(filepath.Join(r, "lib", "main.dart"), []byte("void main() {}\n"), 0o644)
	if s3 := snap(t, r); s3.ID == s1.ID {
		t.Fatal("real work must change the snapshot")
	}
}
