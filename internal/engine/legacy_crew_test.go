package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/record"
)

// testdata/legacy-crew is a build outside a spec that SHIP 0.3.10 ran with its old crew
// tool and left half-way: wave 1 (t1, t2) is merged but not in the checkout, and in wave 2
// t3 has reported while t4 has written d.txt and e.txt and reported nothing. Paths are
// @ROOT@ and @HOME@; repo.export is the output of git fast-export.
const (
	legacyItem = "it_01MAJ7D888SY63PWJV8Y"
	legacyPid  = "pr_26ED3F4E94E3A5C5"
)

func legacyCrew(t *testing.T) *crewFixture {
	t.Helper()
	root, home := t.TempDir(), t.TempDir()
	src, err := filepath.Abs("testdata/legacy-crew")
	if err != nil {
		t.Fatal(err)
	}
	sh(t, root, "git init -q -b main && git config user.email t@t && git config user.name t && git fast-import --quiet < "+src+"/repo.export"+
		" && git reset -q --hard main && git checkout -q refs/ship/"+legacyItem+"/base -- .ship && git reset -q"+
		" && git update-ref refs/ship/tree/"+legacyItem+"/base 'refs/ship/"+legacyItem+"/base^{tree}'")
	here := func(b []byte) []byte {
		b = bytes.ReplaceAll(b, []byte("@ROOT@"), []byte(root))
		return bytes.ReplaceAll(b, []byte("@HOME@"), []byte(home))
	}
	proj := filepath.Join(home, "projects", legacyPid)
	copyIn := func(rel, to string, change func([]byte) []byte) {
		b, err := os.ReadFile(filepath.Join(src, rel))
		if err != nil {
			t.Fatal(err)
		}
		write(t, proj, to, string(change(b)))
	}
	copyIn("project.json", "project.json", here)
	copyIn("charter-approved.json", "charter-approved.json", here)
	copyIn("events.jsonl", "items/"+legacyItem+"/events.jsonl", func(b []byte) []byte { return rechain(t, here(b)) })
	blobs, _ := os.ReadDir(filepath.Join(src, "blobs"))
	for _, b := range blobs {
		copyIn("blobs/"+b.Name(), "blobs/"+b.Name(), bytes.Clone)
	}
	for task, branch := range map[string]string{"t3": "t3", "t4": "t4", "_merge": "integration"} {
		sh(t, root, "git worktree add -q "+filepath.Join(home, "wt", legacyPid, legacyItem, task)+" ship/"+legacyItem+"/"+branch)
	}
	t4 := filepath.Join(home, "wt", legacyPid, legacyItem, "t4")
	write(t, t4, "d.txt", "delta, half\n")
	write(t, t4, "e.txt", "new\n")
	return &crewFixture{e: newEngine(t, home), repo: root, item: legacyItem}
}

// rechain hashes the events again after their paths changed.
func rechain(t *testing.T, log []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	prev := ""
	for _, line := range bytes.Split(bytes.TrimSpace(log), []byte("\n")) {
		var e record.Event
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatal(err)
		}
		e.Prev, e.Hash = prev, ""
		b, _ := json.Marshal(&e)
		sum := sha256.Sum256(b)
		e.Hash = hex.EncodeToString(sum[:])
		prev = e.Hash
		b, _ = json.Marshal(&e)
		out.Write(append(b, '\n'))
	}
	return out.Bytes()
}

func (f *crewFixture) resume(t *testing.T) string {
	t.Helper()
	b, err := f.e.Start(ctx, StartInput{Project: f.repo, Item: f.item})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *crewFixture) hasFiles(t *testing.T, files map[string]string) {
	t.Helper()
	for p, want := range files {
		if got := read(t, f.repo, p); got != want {
			t.Errorf("%s is %q, want %q", p, got, want)
		}
	}
}

var legacyFiles = map[string]string{"a.txt": "alpha\n", "b.txt": "beta\n", "c.txt": "gamma\n", "d.txt": "delta, half\n", "e.txt": "new\n"}

// The Lead takes an old crew's item over when it resumes: everything the Builders made is
// in the checkout, and the item finishes the ordinary way.
func TestLegacyCrewIsTakenOverOnResume(t *testing.T) {
	t.Parallel()
	f := legacyCrew(t)
	if st := f.state(t); st.Crew == nil || len(st.Crew.Waves) != 2 || len(st.Crew.Waves[0].Merged) != 2 || st.Crew.Solo != "" {
		t.Fatalf("the recording: %+v", st.Crew)
	}
	// Before the resume: finish and the next step say what to do.
	call := "ship_start(project=" + f.repo + ", item=" + f.item + ")"
	has(t, NextAction(f.state(t), policyOf(t, f.repo), ""), call)
	res, _, err := New(f.e.Home, "lead").Finish(ctx, FinishInput{Item: f.item, Summary: "x"})
	if err != nil || res.Status == StVerified {
		t.Fatalf("finish before the resume: %v %+v", err, res)
	}
	has(t, strings.Join(res.Missing, "\n"), call)

	f.e = New(f.e.Home, "lead")
	sh(t, f.repo, "rm -f "+filepath.Join(f.e.Home, "projects", legacyPid, "items", legacyItem, "lease.json"))
	out := f.resume(t)
	has(t, out, "t1 and t2's files so far are in your checkout: a.txt, b.txt", "t3's files so far are in your checkout: c.txt", "t4's files so far are in your checkout: d.txt, e.txt",
		"Next: RED checkpoint for AC1")
	if strings.Count(out, "Next: ") != 1 || strings.Contains(out, "ship_next") {
		t.Fatalf("one next step, and no spec tool:\n%s", out)
	}
	f.hasFiles(t, legacyFiles)
	if _, err := os.Stat(filepath.Join(f.e.Home, "wt", legacyPid)); !os.IsNotExist(err) {
		t.Fatal("worktrees left")
	}

	// Another resume moves nothing, also over later edits.
	write(t, f.repo, "d.txt", "delta\n")
	if again := f.resume(t); strings.Contains(again, "files so far") {
		t.Fatalf("a second resume moved files again:\n%s", again)
	}
	f.hasFiles(t, map[string]string{"d.txt": "delta\n"})
	res, _, err = f.e.Finish(ctx, FinishInput{Item: f.item, Summary: "four words"})
	if err != nil || res.Status != StVerified {
		t.Fatalf("finish: %v %+v", err, res)
	}
}

// A takeover that stopped half-way is finished by the next resume.
func TestLegacyCrewTakeoverInterrupted(t *testing.T) {
	t.Parallel()
	f := legacyCrew(t)
	write(t, f.repo, "a.txt", "alpha\n") // it had put one file in the checkout
	write(t, f.repo, "e.txt", "new\n")
	has(t, f.resume(t), "t1 and t2's files so far are in your checkout", "t4's files so far are in your checkout")
	f.hasFiles(t, legacyFiles)
}

// The owner's edit in a file the crew also changed stays; the crew's version is kept.
func TestLegacyCrewOwnersEditIsNotOverwritten(t *testing.T) {
	t.Parallel()
	f := legacyCrew(t)
	write(t, f.repo, "a.txt", "mine\n")
	ref := "refs/ship/saved/" + f.item + "/t1-t2"
	has(t, f.resume(t), "t1 and t2's files are kept in "+ref, "your checkout has its own version of a.txt")
	f.hasFiles(t, map[string]string{"a.txt": "mine\n", "b.txt": "old\n", "c.txt": "gamma\n"})
	if got := gitOut(t, f.repo, "show", ref+":a.txt"); got != "alpha" {
		t.Fatalf("%q", got)
	}
}

// Cancelling and cleaning such an item loses no file.
func TestLegacyCrewCancelledAndCleaned(t *testing.T) {
	t.Parallel()
	f := legacyCrew(t)
	o := owner(f.e)
	if _, err := o.Clean(ctx, f.repo, f.item); err == nil || !strings.Contains(err.Error(), "isn't in the checkout yet") {
		t.Fatalf("clean of an open item: %v", err)
	}
	if _, err := o.Decide(ctx, f.item, "cancel", "", "stop"); err != nil {
		t.Fatal(err)
	}
	out, err := o.Clean(ctx, f.repo, f.item)
	if err != nil {
		t.Fatal(err)
	}
	has(t, out, "refs/ship/saved/"+f.item+"/t4", "removed worktree")
	if got := gitOut(t, f.repo, "show", "refs/ship/saved/"+f.item+"/t4:d.txt"); got != "delta, half" {
		t.Fatalf("saved copy: %q", got)
	}
	f.hasFiles(t, map[string]string{"a.txt": "old\n"})
}
