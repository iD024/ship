package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// In the retest the design was given as docs/ship/design.md. SHIP recorded the path as the
// design, and the draft was still there after the build.
func TestM310DesignDraftIsRecordedAndRemovedAfterTheYes(t *testing.T) {
	t.Parallel()
	there := func(repo, f string) bool {
		_, err := os.Stat(filepath.Join(repo, f))
		return err == nil
	}
	for name, c := range map[string]struct {
		in      RecordInput
		file    string
		before  bool   // the file was in the project already
		edit    string // what it holds by the time of the yes
		removed bool
	}{
		"path as text":        {in: RecordInput{Text: "docs/ship/design.md"}, file: "docs/ship/design.md", removed: true},
		"path as file":        {in: RecordInput{File: "docs/ship/design.md"}, file: "docs/ship/design.md", removed: true},
		"then as text":        {in: RecordInput{Text: " ./docs/ship/design.md\n"}, file: "docs/ship/design.md", removed: true},
		"changed since":       {in: RecordInput{Text: "docs/ship/design.md"}, file: "docs/ship/design.md", edit: "# Mine now\n"},
		"the owner's own":     {in: RecordInput{Text: "docs/ship/design.md"}, file: "docs/ship/design.md", before: true},
		"not a draft's place": {in: RecordInput{Text: "docs/design.md"}, file: "docs/design.md"},
		"SHIP's own name":     {in: RecordInput{Text: "docs/ship/shop-design.md"}, file: "docs/ship/shop-design.md"},
	} {
		for kind, repoOf := range map[string]func(t *testing.T) string{
			"with git":    func(t *testing.T) string { return partsRepo(t, partsCharter, false) },
			"without git": bareSpec,
		} {
			t.Run(name+" "+kind, func(t *testing.T) {
				t.Parallel()
				repo := repoOf(t)
				if c.before {
					write(t, repo, c.file, testDesign)
				}
				e := fastConduct(newEngine(t, t.TempDir()))
				intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
				write(t, repo, c.file, testDesign)
				c.in.Item, c.in.Kind = intake, "design"
				if out, err := e.Record(ctx, c.in); err != nil || !strings.Contains(out, "sections") {
					t.Fatalf("%v %s", err, out)
				}
				if d := stateOf(t, e, intake).SpecDesign; d == nil || strings.TrimSpace(d.Text) != strings.TrimSpace(testDesign) {
					t.Fatalf("the design is what the file holds: %+v", d)
				}
				if name == "then as text" {
					if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
						t.Fatal(err)
					}
				}
				if c.edit != "" {
					write(t, repo, c.file, c.edit)
				}
				yes(t, e, intake)
				if !there(repo, c.file) {
					t.Fatal("removed before the plan was finished")
				}
				if _, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil {
					t.Fatal(err)
				}
				if there(repo, c.file) == c.removed {
					t.Fatalf("removed: %v, want %v", !there(repo, c.file), c.removed)
				}
				if !there(repo, "docs/ship/shop-design.md") {
					t.Fatal("SHIP's own design file is gone")
				}
				if got := e.plannedText(stateOf(t, e, intake)); strings.Contains(got, "Removed "+c.file) != c.removed {
					t.Fatalf("not said, or said for nothing:\n%s", got)
				}
			})
		}
	}
}

// The path is a link in docs/ship to notes made in the same run: the notes are no draft.
func TestM310DesignDraftBehindALinkStays(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := fastConduct(newEngine(t, t.TempDir()))
	intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
	write(t, repo, "docs/notes.md", testDesign)
	if err := os.MkdirAll(filepath.Join(repo, "docs/ship"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../notes.md", filepath.Join(repo, "docs/ship/design.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: "docs/ship/design.md"}); err != nil {
		t.Fatal(err)
	}
	yes(t, e, intake)
	if _, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, repo, "docs/notes.md"); got != testDesign {
		t.Fatalf("the notes: %q", got)
	}
}

func TestM310DesignPathThatCantBeRead(t *testing.T) {
	t.Parallel()
	e := fastConduct(newEngine(t, t.TempDir()))
	repo := bareSpec(t)
	intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
	out := filepath.Join(t.TempDir(), "design.md")
	write(t, filepath.Dir(out), "design.md", testDesign)
	for _, in := range []RecordInput{{Text: "docs/ship/design.md"}, {File: "docs/ship/design.md"}, {Text: "../design.md"}, {File: out}} {
		in.Item, in.Kind = intake, "design"
		if _, err := e.Record(ctx, in); err == nil {
			t.Fatalf("%+v was recorded as the design", in)
		}
	}
	if stateOf(t, e, intake).SpecDesign != nil {
		t.Fatal("a path was recorded as the design")
	}
}
