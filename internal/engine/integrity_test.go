package engine

import (
	"strings"
	"testing"
)

// 0.3.6 phase 7 (§4.8): charter integrity.

const strictCharter = `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[],"integrity":"strict"}`

func testPart() []obj {
	t := ptask("T1", "Alpha", []string{"a.txt", "a_test.go"}, ac("AC1", "./check.sh a.txt alpha", 1))
	return []obj{{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"}, "tasks": []obj{t}}}
}

// buildChangingTest is a Builder that writes its test, runs RED, then edits the test again.
func (f *conductFx) buildChangingTest(t *testing.T, inv Invocation, risks string) error {
	t.Helper()
	pk := reTk.FindString(inv.Message)
	if _, err := f.b.BuilderPacket(ctx, pk); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.BuilderWrite(ctx, pk, "a_test.go", "package a\n// v1\n"); err != nil {
		t.Fatal(err)
	}
	if out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all", Purpose: "red"}); err != nil || !strings.Contains(out, "valid RED") {
		t.Fatalf("red: %v %s", err, out)
	}
	for p, c := range map[string]string{"a.txt": "alpha\n", "a_test.go": "package a\n// v2, weaker\n"} {
		if _, err := f.b.BuilderWrite(ctx, pk, p, c); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all"}); err != nil || !strings.Contains(out, "GREEN") {
		t.Fatalf("green: %v %s", err, out)
	}
	_, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "done", Risks: risks})
	return err
}

func TestM36StrictRefusesTestChangedAfterRed(t *testing.T) {
	t.Parallel()
	f := newConduct(t, strictCharter, true, testPart())
	r := f.next(t, NextInput{})
	err := f.buildChangingTest(t, r.Invoke[0], "")
	if err == nil || !strings.Contains(err.Error(), "a_test.go") || !strings.Contains(err.Error(), "strict") {
		t.Fatalf("strict report: %v", err)
	}
	// Naming the file in Risks lets the same report through.
	pk := reTk.FindString(r.Invoke[0].Message)
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "done", Risks: "a_test.go was edited after RED to cover the new case"}); err != nil {
		t.Fatalf("named in Risks: %v", err)
	}
}

func TestM36NormalIntegrityLetsItThrough(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, testPart())
	r := f.next(t, NextInput{})
	if err := f.buildChangingTest(t, r.Invoke[0], ""); err != nil {
		t.Fatalf("normal: %v", err)
	}
}

func TestM36CharterIntegrityIsValidated(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	write(t, repo, ".ship/charter.json", `{"schema":"ship.charter/1","preset":"none","done_checks":[],"integrity":"paranoid"}`)
	if _, err := New(t.TempDir(), "lead").Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"}); err == nil || !strings.Contains(err.Error(), "integrity") {
		t.Fatalf("bad integrity: %v", err)
	}
}

func TestM36StrictDoFallbackAsksForDisclosures(t *testing.T) {
	t.Parallel()
	f := newConduct(t, strictCharter, false, twoParts()[:1])
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	r := f.next(t, NextInput{Done: "T1"})
	if r.Action != "ask" || !strings.Contains(r.Ask, "disclosures") || !strings.Contains(r.Next, "disclosures") {
		t.Fatalf("without disclosures: %+v", r)
	}
	d := f.next(t, NextInput{Disclosures: "none"})
	if d.Action != "done" {
		t.Fatalf("with disclosures: %+v", d)
	}
}

func TestM36StrictEngineFinishComposesDisclosuresFromBuilders(t *testing.T) {
	t.Parallel()
	f := newConduct(t, strictCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("crew finish under strict: %+v", d)
	}
}
