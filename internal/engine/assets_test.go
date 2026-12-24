package engine

import (
	"os"
	"path/filepath"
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
	home := t.TempDir()
	e := newEngine(t, home)
	intake, _ := specIntake(t, e, repo)
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "spec", Parts: rawJSON(t, []obj{crewPart()}), Context: []string{"S2"}}); err != nil {
		t.Fatal(err)
	}
	ist := stateOf(t, e, intake)
	if len(ist.SpecPlan.Assets) != 1 || ist.SpecPlan.Assets[0] != "assets/raw" {
		t.Fatalf("assets: %v", ist.SpecPlan.Assets)
	}
	if txt := e.plannedText(ist); !strings.Contains(txt, "Builders will see assets/raw/ read-only") {
		t.Fatalf("summary lacks the asset line:\n%s", txt)
	}
	designAndYes(t, e, intake)
	if r, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil || r.Status != StAnswered {
		t.Fatalf("finish intake: %v %+v", err, r)
	}
	f := &conductFx{e: e, b: New(home, ActorBuilder), repo: repo}
	r := f.next(t, NextInput{})
	if len(r.Invoke) != 2 {
		t.Fatalf("invoke: %+v", r)
	}
	item := ""
	for _, st := range e.projectStates(mustPid(t, e, repo)) {
		if st.SpecRole == "part" {
			item = st.Item
			if len(st.RunAssets) != 1 {
				t.Fatalf("part run assets: %v", st.RunAssets)
			}
		}
	}
	wt := TW(e, repo, item, "T1")
	link, err := os.Lstat(filepath.Join(wt, "assets/raw"))
	if err != nil || link.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the asset isn't linked into the worktree: %v", err)
	}
	var inv1 Invocation
	for _, iv := range r.Invoke {
		if strings.Contains(iv.Message, "T1") {
			inv1 = iv
		}
	}
	pk := reTk.FindString(inv1.Message)
	if _, err := f.b.BuilderPacket(ctx, pk); err != nil {
		t.Fatal(err)
	}
	if out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all", Purpose: "red"}); err != nil {
		t.Logf("red: %v %s", err, out)
	}
	// The Builder reads the asset and uses it.
	seed, err := os.ReadFile(filepath.Join(wt, "assets/raw/seed.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.BuilderWrite(ctx, pk, "a.txt", string(seed)); err != nil {
		t.Fatal(err)
	}
	// A write into the asset is refused.
	if _, err := f.b.BuilderWrite(ctx, pk, "assets/raw/seed.txt", "evil\n"); err == nil {
		t.Fatal("a write into the asset was accepted")
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "assets/raw/seed.txt")); string(b) != "alpha\n" {
		t.Fatalf("the asset changed: %q", b)
	}
	// Part commit leaves it out.
	if out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all"}); err != nil || !strings.Contains(out, "GREEN") {
		t.Fatalf("green: %v %s", err, out)
	}
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "done"}); err != nil {
		t.Fatal(err)
	}
	if files := sh2(t, repo, "git ls-tree -r --name-only refs/heads/ship/"+item+"/T1"); strings.Contains(files, "assets/raw") {
		t.Fatalf("the Builder commit holds the asset:\n%s", files)
	}

	// A changed asset voids earlier snapshots; an untracked one stays out of the tree.
	h, err := e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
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
}
