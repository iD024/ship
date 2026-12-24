package engine

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files")

var (
	reGoldSnap = regexp.MustCompile(`\b(sn|ev|pk|rn)_[0-9A-Za-z]{6,}\b`)
	reGoldHex  = regexp.MustCompile(`\b[0-9a-f]{7,64}\b`)
	reGoldDate = regexp.MustCompile(`\d{1,2} [A-Z][a-z]{2} \d{4} \d\d:\d\d( [A-Z]{2,5})?`)
	reGoldTime = regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d(:\d\d)?(\.\d+)?(Z|[+-]\d\d:?\d\d| UTC)?`)
	reGoldDur  = regexp.MustCompile(`\b\d+(\.\d+)?(ms|s|m|h)\b`)
)

func normalizeGolden(s, repo, home, item string) string {
	s = strings.ReplaceAll(s, item, "<ITEM>")
	s = strings.ReplaceAll(s, repo, "<REPO>")
	s = strings.ReplaceAll(s, home, "<HOME>")
	s = reGoldSnap.ReplaceAllString(s, "<$1>")
	s = reGoldHex.ReplaceAllString(s, "<HEX>")
	s = reGoldTime.ReplaceAllString(s, "<TIME>")
	s = reGoldDate.ReplaceAllString(s, "<DATE>")
	s = reGoldDur.ReplaceAllString(s, "<DUR>")
	return s
}

func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != got {
		t.Fatalf("%s changed.\n--- want\n%s\n--- got\n%s", name, want, got)
	}
}

// M3 Day 2: an item that records criteria and plan steps only (no tasks) replays and
// briefs exactly as 0.2.8 did. The golden files were generated on the 0.2.8 commit.
func TestStepsOnlyItemBriefsAsBefore(t *testing.T) {
	t.Parallel()
	repo := fixture(t)
	home := t.TempDir()
	e := newEngine(t, home)
	e.Session = "" // no MCP session: the briefing prints in full, as in 0.2.8
	item := start(t, e, repo, "debug", "routine")
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria",
		Criteria: []Criterion{{ID: "AC1", Expect: "Add(2,3) == 5", Check: check, ExpectRed: true}},
		Steps:    []Step{{ID: "S1", Title: "Write the failing test"}, {ID: "S2", Title: "Fix Add"}}})
	if err != nil {
		t.Fatal(err)
	}
	st, err := e.Status(ctx, item, "")
	if err != nil {
		t.Fatal(err)
	}
	full, err := e.Handoff(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	got := "== record\n" + out + "\n== status\n" + st + "\n== handoff\n" + full + "\n"
	checkGolden(t, "steps_only_briefing.golden", normalizeGolden(got, repo, home, item))
}
