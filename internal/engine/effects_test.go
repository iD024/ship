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
	r := h.repo()
	head, _ := r.RefCommit(ctx, "HEAD")
	wt := TW(e, repo, "it_x", "t1")
	// A completed effect.
	res, err := h.effect("add", map[string]string{"path": wt, "branch": taskBranch(item, "t1")}, func() (map[string]string, error) {
		return nil, r.Add(ctx, wt, taskBranch(item, "t1"), head, nil)
	})
	if err != nil || res != nil {
		t.Fatal(err)
	}
	if len(h.st.PendingEffects()) != 0 {
		t.Fatal("a finished effect isn't pending")
	}
	// The Lead died after an add took effect, and after a commit intent that didn't.
	wt2 := TW(e, repo, "it_x", "t2")
	if err := h.append("effect_intent", "", Effect{ID: "ef_A", Op: "add", Args: map[string]string{"path": wt2}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Add(ctx, wt2, taskBranch(item, "t2"), head, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.append("effect_intent", "", Effect{ID: "ef_B", Op: "commit", Args: map[string]string{"branch": taskBranch(item, "t2"), "from": head}}); err != nil {
		t.Fatal(err)
	}
	if p := h.st.PendingEffects(); len(p) != 2 || p[0].ID != "ef_A" {
		t.Fatalf("pending %+v", p)
	}
	notes, err := h.recoverEffects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 2 || !strings.Contains(notes[0], "had completed") || !strings.Contains(notes[1], "runs again") {
		t.Fatalf("notes %v", notes)
	}
	if len(h.st.PendingEffects()) != 0 {
		t.Fatal("recovery closes every intent")
	}
	if !h.st.Effects["ef_A"].Done || h.st.Effects["ef_A"].Error != "" || h.st.Effects["ef_B"].Error == "" {
		t.Fatalf("A %+v B %+v", h.st.Effects["ef_A"], h.st.Effects["ef_B"])
	}
}
