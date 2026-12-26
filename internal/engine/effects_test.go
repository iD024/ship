package engine

import (
	"strings"
	"testing"
)

// M3 Day 3: an effect intent without its done event is inspected before anything is
// retried: one that took effect is recorded as done, one that didn't runs again.
func TestInterruptedEffectsAreInspected(t *testing.T) {
	t.Parallel()
	repo := todoRepo(t)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "standard")
	h, err := e.open(item, true, false)
	if err != nil {
		t.Fatal(err)
	}
	head, _ := h.repo().RefCommit(ctx, "HEAD")
	if res, err := h.effect("setup", nil, func() (map[string]string, error) { return nil, nil }); err != nil || res != nil || len(h.st.PendingEffects()) != 0 {
		t.Fatalf("a finished effect isn't pending: %v %v", res, err)
	}
	// The Lead died after a commit that was made, and in a setup command.
	for _, ef := range []Effect{{ID: "ef_A", Op: "owner_commit", Args: map[string]string{"from": head}}, {ID: "ef_B", Op: "setup"}} {
		if err := h.append("effect_intent", "", ef); err != nil {
			t.Fatal(err)
		}
	}
	sh(t, repo, "git commit -q --allow-empty -m x")
	if p := h.st.PendingEffects(); len(p) != 2 || p[0].ID != "ef_A" {
		t.Fatalf("pending %+v", p)
	}
	notes, err := h.recoverEffects(ctx)
	if err != nil || len(notes) != 2 || !strings.Contains(notes[0], "had completed") || !strings.Contains(notes[1], "runs again") {
		t.Fatalf("notes %v %v", notes, err)
	}
	if len(h.st.PendingEffects()) != 0 {
		t.Fatal("recovery closes every intent")
	}
	if !h.st.Effects["ef_A"].Done || h.st.Effects["ef_A"].Error != "" || h.st.Effects["ef_B"].Error == "" {
		t.Fatalf("A %+v B %+v", h.st.Effects["ef_A"], h.st.Effects["ef_B"])
	}
}
