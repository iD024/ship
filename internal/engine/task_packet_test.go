package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/assets"
)

const uiBriefTitle = "UI brief"

func TestM35BriefSizes(t *testing.T) {
	t.Parallel()
	if n := len(assets.Brief); n != 1549 {
		t.Errorf("builder brief is %d bytes, want 1549", n)
	}
	if n := len(assets.UIBrief); n == 0 || n > 1300 {
		t.Errorf("UI brief is %d bytes, want 1..1300", n)
	}
	if !strings.HasPrefix(string(assets.UIBrief), uiBriefTitle) {
		t.Errorf("UI brief title: %.40q", assets.UIBrief)
	}
}

func TestM35IsUIPath(t *testing.T) {
	t.Parallel()
	cases := []struct {
		p     string
		globs []string
		want  bool
	}{
		{"web/app.css", nil, true},
		{"src/App.tsx", nil, true},
		{"lib/screens/home.dart", nil, true},
		{"lib/widgets/card.dart", nil, true},
		{"lib/ui/theme.dart", nil, true},
		{"lib/models/user.dart", nil, false},
		{"lib/build_utils.dart", nil, false},
		{"lib/services/guide_service.dart", nil, false},
		{"lib/home_page.dart", nil, true},
		{"test/screen_test.dart", nil, false},
		{"main.go", nil, false},
		{"views/a.tpl", []string{"views/**"}, true},
		{"views/a.tpl", nil, false},
	}
	for _, c := range cases {
		if got := isUIPath(c.p, c.globs); got != c.want {
			t.Errorf("isUIPath(%q,%v)=%v want %v", c.p, c.globs, got, c.want)
		}
	}
}

func TestM35PacketOrderAndUIBrief(t *testing.T) {
	t.Parallel()
	p := &TaskPacket{ID: "tk_X", Task: "t1", Attempt: 1, Wave: 1, Deadline: time.Now(), Goal: "GOALTEXT", Request: "REQ",
		Criteria:     []Criterion{{ID: "AC1", Expect: "e", Check: "go test ./..."}},
		Writes:       []string{"a.go"},
		Consumes:     []string{"CONSUMESX"},
		Produces:     []string{"PRODUCESX"},
		Constraints:  []string{"CONSTRAINTX"},
		DesignRanges: []string{"docs/ship/x-design.md:12-30 (Data model)"},
		SpecLines:    []string{"SPECLINEX"},
		Standards:    "STANDARDSX", Fix: "FIXX", Brief: true, UIBrief: true}
	got := RenderTaskPacket(p)
	order := []string{"GOALTEXT", "go test ./...", "CONSUMESX", "PRODUCESX", "## Global constraints", "CONSTRAINTX",
		"## Read only these design lines", "x-design.md:12-30", "## Spec lines your criteria cover", "SPECLINEX",
		briefTitle, uiBriefTitle, "STANDARDSX", "## Why this attempt"}
	last := -1
	for _, s := range order {
		i := strings.Index(got, s)
		if i < 0 || i < last {
			t.Fatalf("%q out of order or missing (at %d, previous %d):\n%s", s, i, last, got)
		}
		last = i
	}
	p.UIBrief = false
	if strings.Contains(RenderTaskPacket(p), uiBriefTitle) {
		t.Error("UI brief must appear only when UIBrief is set")
	}
	q := &TaskPacket{ID: "tk_Y", Deadline: time.Now(), Writes: []string{"a.go"}}
	if s := RenderTaskPacket(q); strings.Contains(s, "## Global constraints") || strings.Contains(s, "design lines") {
		t.Errorf("empty sections are omitted:\n%s", s)
	}
}

func TestM35PacketUIBriefOnlyForUITasks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		charter string
		want    bool
	}{{`{"done_checks":[]}`, false}, {`{"ui":["a.txt"]}`, true}} {
		repo := crewRepoWithRole(t)
		write(t, repo, ".ship/charter.json", tc.charter)
		sh(t, repo, "git add -A && git commit -qm charter")
		f := newCrew(t, repo, crewCriteria(), crewTasks())
		pk := invoked(t, f.next(t, NextInput{}))
		got, err := f.b.BuilderPacket(ctx, pk["t1"])
		if err != nil || !strings.Contains(got, briefTitle) {
			t.Fatalf("%s: brief on by default: %v", tc.charter, err)
		}
		if has := strings.Contains(got, uiBriefTitle); has != tc.want {
			t.Errorf("%s: UI brief present=%v want %v", tc.charter, has, tc.want)
		}
		got2, _ := f.b.BuilderPacket(ctx, pk["t2"])
		if strings.Contains(got2, uiBriefTitle) {
			t.Errorf("%s: t2 writes no UI file", tc.charter)
		}
	}
}

func TestM35CheckWithNoTestsNote(t *testing.T) {
	t.Parallel()
	if got := noTestsNote("check", 0); got != "Check passed (no tests in this command)." {
		t.Errorf("got %q", got)
	}
	for _, c := range []struct {
		purpose string
		exit    int
	}{{"check", 5}, {"red", 0}, {"green", 0}, {"explore", 0}} {
		if got := noTestsNote(c.purpose, c.exit); !strings.Contains(got, "proves nothing") {
			t.Errorf("%s/%d: %q", c.purpose, c.exit, got)
		}
	}
}
