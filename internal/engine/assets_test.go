package engine

import (
	"strings"
	"testing"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/snapshot"
)

func TestM39ShareDirsExtendDefaults(t *testing.T) {
	t.Parallel()
	got := policy.Team{ShareDirs: []string{"vendor", "node_modules"}}.Shared()
	want := []string{"node_modules", ".venv", "venv", "vendor"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v want %v", got, want)
	}
	if len(policy.Team{}.Shared()) != 3 {
		t.Fatal("defaults changed")
	}
}

func TestM39PlanAssetsRunEndToEnd(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	write(t, repo, "docs/shop.md", strings.Replace(strings.Replace(shopSpec, " TBD: max items.", "", 1), "Overview.", "Overview. Source files are in assets/raw/.", 1))
	sh(t, repo, "git add -A && git commit -qm spec")
	write(t, repo, "assets/raw/seed.txt", "alpha\n") // untracked
	e := newEngine(t, t.TempDir())
	intake, _ := specIntake(t, e, repo)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, []obj{crewPart()}), Context: []string{"S2"}}); err != nil {
		t.Fatal(err)
	}
	ist := stateOf(t, e, intake)
	if len(ist.SpecPlan.Assets) != 1 || ist.SpecPlan.Assets[0] != "assets/raw" {
		t.Fatalf("assets: %v", ist.SpecPlan.Assets)
	}
	has(t, e.plannedText(ist), "The build reads assets/raw/, which git doesn't track")
	designAndYes(t, e, intake)
	if r, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil || r.Status != StAnswered {
		t.Fatalf("finish intake: %v %+v", err, r)
	}
	inNewConversation(e)
	f := &conductFx{e: e, repo: repo}
	f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	if st := stateOf(t, e, item); len(st.RunAssets) != 1 {
		t.Fatalf("part run assets: %v", st.RunAssets)
	}
	// A changed asset voids earlier snapshots; an untracked one stays out of the tree.
	withHandle(t, e, item, func(h *handle) {
		s1, err := h.snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if out, _ := snapshot.Git(ctx, repo, nil, "ls-tree", "-r", "--name-only", s1.Tree); strings.Contains(out, "assets/raw") {
			t.Fatalf("the untracked asset is in the snapshot tree:\n%s", out)
		}
		write(t, repo, "assets/raw/seed.txt", "changed asset!\n")
		s2, err := h.snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if s1.Tree != s2.Tree || s1.ID == s2.ID {
			t.Fatalf("a changed asset must change the id and not the tree: %v %v", s1, s2)
		}
	})
}
