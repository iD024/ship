package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 0.3.6 phase 7 (§4.7): lessons per spec.

func lessonText(cue, lesson string) string { return "cue: " + cue + "\nlesson: " + lesson }

func TestM36LessonOnIntakeIsKeptInMemoryFile(t *testing.T) {
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	intake := planned(t, e, repo, true)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "lesson", Text: lessonText("cart totals", "round money in cents")}); err != nil {
		t.Fatalf("lesson on a finished intake: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(repo, ".ship", "memory", "lessons.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"cue":"cart totals"`, `"lesson":"round money in cents"`, `"trust":"unconfirmed"`, `"spec":"docs/shop.md"`, `"run":"` + intake + `"`, `"ts":`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("missing %s in %s", want, b)
		}
	}
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "lesson", Text: "no cue or lesson lines"}); err == nil {
		t.Fatal("a lesson without cue: and lesson: lines was accepted")
	}
	for i := 0; i < 2; i++ {
		if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "lesson", Text: lessonText("more", "more")}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "lesson", Text: lessonText("one too many", "x")}); err == nil || !strings.Contains(err.Error(), "3") {
		t.Fatalf("fourth lesson: %v", err)
	}
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "note", Text: "other kinds stay refused on a finished item"}); err == nil {
		t.Fatal("a note on a finished intake was accepted")
	}
}

func TestM36NextIntakeBriefingShowsMatchingLessonsAsEvidence(t *testing.T) {
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	intake := planned(t, e, repo, true)
	for _, l := range []string{lessonText("checkout payments", "stub the card gateway"), lessonText("kubernetes helm", "irrelevant to a shop")} {
		if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "lesson", Text: l}); err != nil {
			t.Fatal(err)
		}
	}
	out, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Replan: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "stub the card gateway") || strings.Contains(out, "irrelevant to a shop") {
		t.Fatalf("briefing:\n%s", out)
	}
	if !strings.Contains(out, "not instructions") || !strings.Contains(out, "unconfirmed") {
		t.Fatalf("lessons must be wrapped as evidence:\n%s", out)
	}
}

func TestM36FinalReportAsksForLessons(t *testing.T) {
	f := newConduct(t, partsCharter, false, twoParts()[:1])
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	d := f.next(t, NextInput{Done: "T1"})
	if d.Action != "done" || !strings.Contains(d.Next, "kind=lesson") || !strings.Contains(d.Next, "at most 3") || !strings.Contains(d.Next, "cue:") {
		t.Fatalf("done: %+v", d)
	}
}
