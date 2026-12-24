package engine

import (
	"testing"
	"time"

	"github.com/iD024/ship/internal/diagnose"
)

func TestM39DefaultDebugScopeIsNewestSpecRun(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	mk := func(id, role, intake string, at time.Duration) *debugItem {
		return &debugItem{st: &State{Item: id, Spec: "docs/spec.md", SpecRole: role, SpecIntake: intake, Created: t0.Add(at), Updated: t0.Add(at + time.Minute)}}
	}
	intake := mk("it_in", "intake", "", 0)
	p1 := mk("it_p1", "part", "it_in", time.Minute)
	p2 := mk("it_p2", "part", "it_in", 2*time.Minute)
	old := mk("it_old", "intake", "", -48*time.Hour)
	plain := &debugItem{st: &State{Item: "it_plain", Created: t0.Add(time.Hour), Updated: t0.Add(time.Hour + time.Minute)}}
	all := []*debugItem{old, intake, p1, p2, plain}

	in := &diagnose.Input{Root: "/r"}
	got := selectItems(all, DebugScope{}, t0.Add(2*time.Hour), in)
	ids := ""
	for _, d := range got {
		ids += d.st.Item + " "
	}
	if ids != "it_in it_p1 it_p2 " {
		t.Fatalf("the newest spec run, intake to last part, expected; got %q (%s)", ids, in.Scope)
	}
	// With no spec run at all, the newest item is the scope.
	in = &diagnose.Input{}
	if got := selectItems([]*debugItem{plain}, DebugScope{}, t0, in); len(got) != 1 || got[0].st.Item != "it_plain" {
		t.Fatalf("fallback: %v", got)
	}
}
