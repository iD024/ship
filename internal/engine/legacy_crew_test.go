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
	legacyT4   = "tk_01MAJ7D8K096357WKXC9"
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
	return &crewFixture{e: newEngine(t, home), b: New(home, ActorBuilder), repo: root, item: legacyItem}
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
	if st := f.state(t); st.Crew == nil || len(st.Crew.Waves) != 2 || st.Crew.Waves[0].Integrated == nil || st.Crew.Solo != "" {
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
	has(t, out, "Applied the crew's work to your checkout", "t3's files so far are in your checkout: c.txt", "t4's files so far are in your checkout: d.txt, e.txt",
		"Next: RED checkpoint for AC1")
	if strings.Count(out, "Next: ") != 1 || strings.Contains(out, "ship_next") {
		t.Fatalf("one next step, and no spec tool:\n%s", out)
	}
	f.hasFiles(t, legacyFiles)
	if _, err := os.Stat(filepath.Join(f.e.Home, "wt", legacyPid)); !os.IsNotExist(err) {
		t.Fatal("worktrees left")
	}
	if sh2(t, f.repo, "git show refs/ship/saved/"+f.item+"/t4-1:e.txt") != "new\n" {
		t.Fatal("t4's unreported files aren't kept")
	}
	if a := f.state(t).Crew.attempt(legacyT4); a.Superseded == "" {
		t.Fatal("t4's Builder may still write after the takeover")
	}

	// Another resume moves nothing, also over later edits.
	write(t, f.repo, "d.txt", "delta\n")
	n := len(f.state(t).Crew.Attempts)
	if again := f.resume(t); strings.Contains(again, "Applied the crew's work") || strings.Contains(again, "files so far") {
		t.Fatalf("a second resume moved files again:\n%s", again)
	}
	if f.hasFiles(t, map[string]string{"d.txt": "delta\n"}); len(f.state(t).Crew.Attempts) != n {
		t.Fatal("a second resume started something")
	}
	res, _, err = f.e.Finish(ctx, FinishInput{Item: f.item, Summary: "four words"})
	if err != nil || res.Status != StVerified {
		t.Fatalf("finish: %v %+v", err, res)
	}
}

// A takeover that stopped right after it was recorded is finished by the next resume.
func TestLegacyCrewTakeoverInterrupted(t *testing.T) {
	t.Parallel()
	f := legacyCrew(t)
	withHandle(t, f.e, f.item, func(h *handle) {
		if err := h.append("crew_solo", "", map[string]any{"reason": "stopped here", "keeps": true}); err != nil {
			t.Fatal(err)
		}
	})
	f.resume(t)
	f.hasFiles(t, legacyFiles)
}

// The owner's edit in a file the crew also changed holds the merged work, as it did
// before; apply-integration still puts it in once the edit is gone.
func TestLegacyCrewHeldWorkStaysTheOwners(t *testing.T) {
	t.Parallel()
	f := legacyCrew(t)
	write(t, f.repo, "a.txt", "mine\n")
	has(t, f.resume(t), "held on branch ship/"+f.item+"/integration", "`ship decide "+f.item+" apply-integration`")
	f.hasFiles(t, map[string]string{"a.txt": "mine\n", "b.txt": "old\n"})
	write(t, f.repo, "a.txt", "old\n")
	if out, err := owner(f.e).Decide(ctx, f.item, "apply-integration", "", ""); err != nil || !strings.Contains(out, "Applied the crew's work") {
		t.Fatalf("%v\n%s", err, out)
	}
	f.hasFiles(t, map[string]string{"a.txt": "alpha\n", "b.txt": "beta\n"})
}

// The owner's own go-solo still works on such an item, before any resume.
func TestLegacyCrewOwnerGoSolo(t *testing.T) {
	t.Parallel()
	f := legacyCrew(t)
	if _, err := owner(f.e).Decide(ctx, f.item, "retry-task", "t4", "x"); err == nil {
		t.Fatal("no Builder can be started again outside a spec")
	}
	if out, err := owner(f.e).Decide(ctx, f.item, "go-solo", "", "enough"); err != nil || !strings.Contains(out, "The crew stopped (the owner stopped the crew: enough)") {
		t.Fatalf("%v\n%s", err, out)
	}
	f.hasFiles(t, legacyFiles)
}
