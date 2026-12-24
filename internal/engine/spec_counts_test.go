package engine

import (
	"strings"
	"testing"
)

func lessonTable(rows int) string {
	var b strings.Builder
	b.WriteString("## Lesson map\n\n| Week | Lesson |\n|---|---|\n")
	for i := 0; i < rows; i++ {
		b.WriteString("| 1 | topic |\n")
	}
	return b.String()
}

func TestM39CountMismatchRaisesOneGap(t *testing.T) {
	t.Parallel()
	text := "# Course\nThe course has 39 lessons over 12 weeks.\n\n" + lessonTable(38)
	m := countMismatches(text)
	if len(m) != 1 || m[0].N != 39 || m[0].Rows != 38 || m[0].Noun != "lessons" || m[0].Line != 2 {
		t.Fatalf("%+v", m)
	}
}

func TestM39CountMatchOrUnrelatedRaisesNothing(t *testing.T) {
	t.Parallel()
	if m := countMismatches("# C\nThe course has 38 lessons.\n\n" + lessonTable(38)); len(m) != 0 {
		t.Fatalf("matching counts: %+v", m)
	}
	if m := countMismatches("# C\nIt runs 12 weeks, costs 40 dollars, needs 3 servers and 1 lesson plan.\n\n" + lessonTable(38)); len(m) != 0 {
		t.Fatalf("unrelated numbers: %+v", m)
	}
	if m := countMismatches("# C\nThe course has 39 lessons.\n"); len(m) != 0 {
		t.Fatalf("no table: %+v", m)
	}
	fenced := "# C\n```\n39 lessons\n```\n\n" + lessonTable(38)
	if m := countMismatches(fenced); len(m) != 0 {
		t.Fatalf("code fence: %+v", m)
	}
}

func TestM39CountColumnHeaderAndSingular(t *testing.T) {
	t.Parallel()
	text := "# Shop\nWe sell 5 products.\n\n## Catalog\n\n| Product | Price |\n|---|---|\n| a | 1 |\n| b | 2 |\n| c | 3 |\n"
	m := countMismatches(text)
	if len(m) != 1 || m[0].Rows != 3 {
		t.Fatalf("%+v", m)
	}
	if m := countMismatches("# Shop\nWe sell 3 product lines.\n\n## Catalog\n\n| Product | Price |\n|---|---|\n| a | 1 |\n| b | 2 |\n| c | 3 |\n"); len(m) != 0 {
		t.Fatalf("%+v", m)
	}
}

func TestM39CountGapBlocksFinishUntilRecorded(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	write(t, repo, "docs/shop.md", strings.Replace(shopSpec, "Weekly report.", "Weekly report covers 3 reports.\n\n| Report |\n|---|\n| a |\n| b |\n", 1))
	sh(t, repo, "git add -A && git commit -qm count")
	e := newEngine(t, t.TempDir())
	item, b := specIntake(t, e, repo)
	if !strings.Contains(b, "Count mismatch") || !strings.Contains(b, "3 reports") {
		t.Fatalf("briefing:\n%s", b)
	}
	st := stateOf(t, e, item)
	if got := countGapLines(st.Root, st.Spec, st.SpecPlan); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "gap", Gaps: rawJSON(t, []obj{{"id": "G1", "kind": "contradiction", "text": "spec says 3 reports but the table lists 2", "recommended": "2", "changes_build": false}})}); err != nil {
		t.Fatal(err)
	}
	st = stateOf(t, e, item)
	if got := countGapLines(st.Root, st.Spec, st.SpecPlan); len(got) != 0 {
		t.Fatalf("a gap naming the noun and a number resolves it: %v", got)
	}
}
