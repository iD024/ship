package engine

import (
	"strings"
	"testing"
)

// 0.3.6 phase 7 (§4.6): the plan file carries the engine's ticks.

func TestM36PlanFileTicksProvenTasks(t *testing.T) {
	t.Parallel()
	f := newConduct(t, partsCharter, false, twoParts())
	plan := func() string { return read(t, f.repo, "docs/ship/shop-plan.md") }
	if !strings.Contains(plan(), "- [ ] ") || strings.Contains(plan(), "- [x] ") {
		t.Fatalf("fresh plan:\n%s", plan())
	}
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	f.next(t, NextInput{Done: "T1"}) // finishes P1, starts P2
	p := plan()
	if strings.Count(p, "- [x] ") != 1 || strings.Count(p, "- [ ] ") != 1 {
		t.Fatalf("after P1:\n%s", p)
	}
	if i, j := strings.Index(p, "- [x] "), strings.Index(p, "#### T1 Beta"); i < 0 || j < 0 || i > j {
		t.Fatalf("the tick belongs to P1's task:\n%s", p)
	}
	// The ticks are the engine's own: the next call sees no hand edit.
	if r := f.next(t, NextInput{}); r.Action != "do" {
		t.Fatalf("next: %+v", r)
	}
}

func TestM36PlanHashIgnoresCheckboxState(t *testing.T) {
	t.Parallel()
	a := []byte("x\n- [ ] T1 one\n- [x] T2 two\ny\n")
	b := []byte("x\n- [x] T1 one\n- [ ] T2 two\ny\n")
	c := []byte("x\n- [x] T1 one\n- [ ] T2 changed\ny\n")
	if planHash(a) != planHash(b) || planHash(a) == planHash(c) {
		t.Fatal("hash must ignore only the box")
	}
}

func TestM36OwnerTickIsNotAHandEdit(t *testing.T) {
	t.Parallel()
	f := newConduct(t, partsCharter, false, twoParts())
	p := read(t, f.repo, "docs/ship/shop-plan.md")
	write(t, f.repo, "docs/ship/shop-plan.md", strings.Replace(p, "- [ ] ", "- [x] ", 1))
	if r := f.next(t, NextInput{}); r.Action != "do" {
		t.Fatalf("a hand tick must not stop the build: %+v", r)
	}
}
