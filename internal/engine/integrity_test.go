package engine

import (
	"strings"
	"testing"
)

// 0.3.6 phase 7 (§4.8): charter integrity.

const strictCharter = `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[],"integrity":"strict"}`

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
