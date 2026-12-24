package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/spec"
	"github.com/iD024/ship/internal/trace"
)

// 0.3.10 after its first real run (a plant shop, 23 Dec 2026): one test per thing that went
// wrong there. The fixtures are small copies of that run's shape.

// The project's parent held an empty .git folder. git walks past it; SHIP took it for a
// repository and refused to start.
func TestM310HollowGitFolderIsNoRepository(t *testing.T) {
	t.Parallel()
	for name, hollow := range map[string]func(dir string) string{
		"in the parent": func(dir string) string { return filepath.Join(filepath.Dir(dir), ".git") },
		"in the folder": func(dir string) string { return filepath.Join(dir, ".git") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := bareSpec(t)
			if err := os.Mkdir(hollow(repo), 0o755); err != nil {
				t.Fatal(err)
			}
			e := fastConduct(newEngine(t, t.TempDir()))
			intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
			if w := stateOf(t, e, intake).SpecSetup; w == nil || !w.Git || !w.Commit {
				t.Fatalf("git init is not offered: %+v", w)
			}
			finishIntake(t, e, intake)
			if top := gitOut(t, repo, "rev-parse", "--show-toplevel"); top != repo {
				t.Fatalf("the repository is %q", top)
			}
			if n, err := e.Next(ctx, NextInput{Project: repo}); err != nil || !strings.HasPrefix(n.Step, "P1") {
				t.Fatalf("P1 did not start: %v %+v", err, n)
			}
		})
	}
}

// A repository above the folder is still the project's repository, and one that is damaged
// is never taken for a folder without git.
func TestM310RealGitStillCounts(t *testing.T) {
	t.Parallel()
	repo := bareSpec(t)
	up := filepath.Dir(repo)
	sh(t, up, "git init -q")
	e := newEngine(t, t.TempDir())
	rel, _ := filepath.Rel(up, filepath.Join(repo, "docs/shop.md"))
	b, err := e.Start(ctx, StartInput{Project: repo, Spec: rel})
	if err != nil {
		t.Fatal(err)
	}
	if st := stateOf(t, e, reItem.FindString(b)); st.Root != up || st.SpecSetup == nil || st.SpecSetup.Git {
		t.Fatalf("root %q, setup %+v", st.Root, st.SpecSetup)
	}

	broken := bareSpec(t)
	sh(t, broken, "git init -q && rm .git/HEAD")
	if _, err := newEngine(t, t.TempDir()).Start(ctx, StartInput{Project: broken, Spec: "docs/shop.md"}); err == nil {
		t.Fatal("a damaged repository was read as a folder without git")
	}
}

// "category" is not a piece of "categories": the count check asked for the same gap again
// and again. Both sides are compared as singulars, word by word.
func TestM310CountGapMatchesThePlural(t *testing.T) {
	t.Parallel()
	table := func(noun string) string {
		return "# Shop\nIt has 5 " + noun + ".\n\n## " + strings.ToUpper(noun[:1]) + noun[1:] + "\n\n| Code | Shown as |\n|---|---|\n| a | A |\n| b | B |\n| c | C |\n| d | D |\n| e | E |\n| f | F |\n"
	}
	open := func(text, gap string) int {
		root := t.TempDir()
		write(t, root, "spec.md", text)
		return len(unresolvedCounts(root, "spec.md", spec.Plan{Gaps: []spec.Gap{{ID: "G1", Text: gap}}}))
	}
	for plural, singular := range map[string]string{
		"categories": "category", "movies": "movie", "boxes": "box", "dishes": "dish", "classes": "class",
		"caches": "cache", "houses": "house", "buses": "bus", "heroes": "hero", "children": "child",
		"people": "person", "indices": "index", "analyses": "analysis", "criteria": "criterion", "shelves": "shelf",
		"series": "series", "lenses": "lens", "lessons": "lesson",
	} {
		for _, noun := range []string{plural, singular} {
			if n := open(table(plural), "The spec says 5 "+noun+" but the table has 6."); n != 0 {
				t.Errorf("%s: a gap that says %q does not settle it", plural, noun)
			}
		}
		if n := open(table(plural), "The spec says 5 things but the table has 6."); n != 1 {
			t.Errorf("%s: a gap that does not name it settles it (%d open)", plural, n)
		}
	}
	// The texts of the run.
	shop := "# Plant shop\n\nThe shop sorts its plants into 5 categories.\n\n## Categories\n\n| Category | Shown as |\n|---|---|\n| herbs | Herbs |\n| indoor | Indoor |\n| flowering | Flowering |\n| succulents | Succulents |\n| bonsai | Bonsai |\n| outdoor | Outdoor |\n"
	for _, g := range []string{
		"Line 45 says the shop sorts plants into 5 categories, but the Categories table has 6 rows (Herbs, Indoor, Flowering, Succulents, Bonsai, Outdoor). All 6 appear in source/plants.csv.",
		"Line 45 says 5 categories, but the Categories table has 6 rows (Herbs, Indoor, Flowering, Succulents, Bonsai, Outdoor). Approved by owner: support all 6 categories.",
		"Line 45 says 5 categories, but the \"Categories\" table has 6 rows (Herbs, Indoor, Flowering, Succulents, Bonsai, Outdoor).",
	} {
		if n := open(shop, g); n != 0 {
			t.Errorf("still open after: %s", g)
		}
	}
	// A number is a whole number: 5 is not a piece of 15 or of 2026.
	if n := open(shop, "15 categories were planned in 2056."); n != 1 {
		t.Error("a piece of another number settled the count")
	}
}

// Any recorded gap cancelled the user's yes, also the same gap sent again. The yes now
// stands while what will be built is unchanged.
func TestM310YesSurvivesAReworkedGap(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*Engine, string, func(kind string, in RecordInput) string, func() bool) {
		repo := partsRepo(t, partsCharter, false)
		e := newEngine(t, t.TempDir())
		it := intakeWith(t, e, repo, twoParts())
		rec := func(kind string, in RecordInput) string {
			t.Helper()
			in.Item, in.Kind = it, kind
			out, err := e.Record(ctx, in)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		rec("gap", RecordInput{Gaps: gapJSON(t,
			spec.Gap{ID: "G1", Line: 8, Kind: "contradiction", Text: "5 categories or 6?", Recommended: "Support all 6 in the table order.", ChangesBuild: true},
			spec.Gap{ID: "G2", Line: 9, Kind: "state", Text: "Empty basket", Recommended: "Show a hint"})})
		rec("decision", RecordInput{Source: "user_chat", Ref: "Q901", Text: "yes"})
		designAndYes(t, e, it)
		standing := func() bool { return specYes(stateOf(t, e, it)) != nil }
		if !standing() {
			t.Fatal("no yes to begin with")
		}
		return e, it, rec, standing
	}
	g1 := spec.Gap{ID: "G1", Line: 8, Kind: "contradiction", Text: "5 categories or 6?", Recommended: "Support all 6 in the table order.", ChangesBuild: true}
	g2 := spec.Gap{ID: "G2", Line: 9, Kind: "state", Text: "Empty basket", Recommended: "Show a hint"}

	t.Run("unchanged build", func(t *testing.T) {
		t.Parallel()
		e, it, rec, standing := setup(t)
		rec("gap", RecordInput{Gaps: gapJSON(t, g1, g2)})
		if !standing() {
			t.Fatal("the same gaps again cancelled the yes")
		}
		re2 := g2
		re2.Text, re2.Line = "The basket is empty at first", 10
		rec("gap", RecordInput{Gaps: gapJSON(t, re2)})
		if !standing() {
			t.Fatal("other words for the problem cancelled the yes")
		}
		// As in the run: answered, sent again as settled, with other words for the answer.
		out := rec("gap", RecordInput{Gaps: gapJSON(t, spec.Gap{ID: "G1", Line: 8, Kind: "contradiction", Text: "5 or 6 categories. Approved: 6.", Recommended: "Support 6 categories in table order."})})
		st := stateOf(t, e, it)
		if !standing() || len(openQuestions(st)) != 0 {
			t.Fatalf("an answered gap cancelled the yes (open %v)", openQuestions(st))
		}
		if g := st.SpecPlan.Gaps[0]; g.Recommended != g1.Recommended || g.Text != "5 or 6 categories. Approved: 6." || !strings.Contains(out, "agreed") {
			t.Fatalf("the plan must keep what the user agreed to: %+v\n%s", g, out)
		}
		rec("design", RecordInput{Text: testDesign})
		if !standing() {
			t.Fatal("the same design again cancelled the yes")
		}
		if r := finish(t, e, it); r.Status != StAnswered {
			t.Fatalf("%+v", r)
		}
	})
	for name, change := range map[string]func(rec func(string, RecordInput) string){
		"assumption changed": func(rec func(string, RecordInput) string) {
			g := g2
			g.Recommended = "Hide the basket"
			rec("gap", RecordInput{Gaps: gapJSON(t, g)})
		},
		"new gap": func(rec func(string, RecordInput) string) {
			rec("gap", RecordInput{Gaps: gapJSON(t, spec.Gap{ID: "G3", Kind: "state", Text: "Slow network", Recommended: "Show a spinner"})})
		},
		"assumption becomes a question": func(rec func(string, RecordInput) string) {
			g := g2
			g.ChangesBuild = true
			rec("gap", RecordInput{Gaps: gapJSON(t, g)})
		},
		"answer changed": func(rec func(string, RecordInput) string) {
			rec("decision", RecordInput{Source: "user_chat", Ref: "Q901", Text: "no, only 5"})
			g := g1
			g.Recommended = "Support 5"
			rec("gap", RecordInput{Gaps: gapJSON(t, g)})
		},
		"answer changed, plan not touched": func(rec func(string, RecordInput) string) {
			rec("decision", RecordInput{Source: "user_chat", Ref: "Q901", Text: "no, only 5"})
		},
		"part": func(rec func(string, RecordInput) string) {
			p := twoParts()[0]
			p["goal"] = "Another goal"
			rec("spec", RecordInput{Parts: rawJSON(t, []obj{p})})
		},
		"done check": func(rec func(string, RecordInput) string) {
			rec("spec", RecordInput{DoneChecks: rawJSON(t, []obj{{"name": "alpha", "command": "./check.sh a.txt alpha"}})})
		},
		"constraint": func(rec func(string, RecordInput) string) {
			rec("spec", RecordInput{Constraints: []string{"No network"}})
		},
		"design": func(rec func(string, RecordInput) string) {
			rec("design", RecordInput{Text: testDesign + "\nAnd a database.\n"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, rec, standing := setup(t)
			change(rec)
			if standing() {
				t.Fatal("a real change kept the old yes")
			}
		})
	}
}

// heldRun is a two-part run whose last part waits for the owner: P1 is on ship/shop, P2 is
// sensitive and built, not yet reviewed. checks are the plan's done checks.
func heldRun(t *testing.T, checks ...obj) (e *Engine, repo, p2 string) {
	t.Helper()
	repo = partsRepo(t, `{"schema":"ship.charter/1","preset":"none","review":"on","done_checks":[]}`, false)
	e = newEngine(t, t.TempDir())
	parts := twoParts()
	parts[1]["risk"] = "sensitive"
	intake := intakeWith(t, e, repo, parts)
	if len(checks) > 0 {
		if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "spec", DoneChecks: rawJSON(t, checks)}); err != nil {
			t.Fatal(err)
		}
	}
	finishIntake(t, e, intake)
	p1, _ := startPartItem(t, e, repo)
	buildPart(t, e, repo, p1, [][2]string{{"a.txt", "alpha\n"}}, [][2]string{{"AC1", "./check.sh a.txt alpha"}})
	passReview(t, e, p1)
	if r, out := finishText(t, e, p1); r.Status != StVerified {
		t.Fatalf("P1:\n%s", out)
	}
	p2, _ = startPartItem(t, e, repo)
	buildPart(t, e, repo, p2, [][2]string{{"b.txt", "beta\n"}}, [][2]string{{"AC1", "./check.sh b.txt beta"}})
	return e, repo, p2
}

// passReview has an independent Reviewer pass the item as it is now.
func passReview(t *testing.T, e *Engine, item string) string {
	t.Helper()
	pk := requestReview(t, e, item, "")
	if _, err := New(e.Home, ActorReviewer).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "reads well"}); err != nil {
		t.Fatal(err)
	}
	return pk
}

// `ship commit` named SHIP's own plan file and said to put it back, while the real reason
// was a part that waited for the owner.
func TestM310EarlyLandingNamesThePartThatWaits(t *testing.T) {
	t.Parallel()
	e, repo, p2 := heldRun(t)
	land := func() string {
		t.Helper()
		_, err := owner(e).CommitSpec(ctx, repo, "docs/shop.md", false)
		if err == nil {
			t.Fatal("landed too early")
		}
		if strings.Contains(err.Error(), "shop-plan.md") {
			t.Fatalf("the owner must not touch SHIP's files: %v", err)
		}
		return err.Error()
	}
	if msg := land(); strings.Contains(msg, "files back") || !strings.Contains(msg, "P2 is not finished") || !strings.Contains(msg, "continue") {
		t.Fatalf("still being built: %s", msg)
	}
	passReview(t, e, p2)
	if r, out := finishText(t, e, p2); r.Status != StReadyForReview {
		t.Fatalf("P2:\n%s", out)
	}
	if msg := land(); strings.Contains(msg, "files back") || !strings.Contains(msg, "P2 waits for your review") || !strings.Contains(msg, "ship decide "+p2+" review-accept") {
		t.Fatalf("waiting for review: %s", msg)
	}
	if _, err := owner(e).Decide(ctx, p2, "review-accept", "", "fine"); err != nil {
		t.Fatal(err)
	}
	// SHIP ticks the plan file whenever it likes: other ticks never stop the landing.
	plan := read(t, repo, "docs/ship/shop-plan.md")
	if !strings.Contains(plan, "- [ ]") {
		t.Fatalf("no box to tick:\n%s", plan)
	}
	write(t, repo, "docs/ship/shop-plan.md", strings.Replace(plan, "- [ ]", "- [x]", 1))
	write(t, repo, "b.txt", "beta, and my edit\n")
	if msg := land(); !strings.Contains(msg, "b.txt") {
		t.Fatalf("an owner's edit must still be named: %s", msg)
	}
	write(t, repo, "b.txt", "beta\n")
	res, err := owner(e).CommitSpec(ctx, repo, "docs/shop.md", false)
	if err != nil || !strings.Contains(res.Landed, "Landed") {
		t.Fatalf("%v %+v", err, res)
	}
}

// One finish ran a done check, cited it, and ran the same command again for an earlier
// part: the owner's accept was refused right after READY FOR REVIEW.
func TestM310AcceptWorksRightAfterTheFinish(t *testing.T) {
	t.Parallel()
	e, repo, p2 := heldRun(t, obj{"name": "typecheck", "command": "./check.sh a.txt alpha"}, obj{"name": "again", "command": "./check.sh  a.txt alpha"})
	passReview(t, e, p2)
	before := len(stateOf(t, e, p2).Runs)
	if r, out := finishText(t, e, p2); r.Status != StReadyForReview {
		t.Fatalf("P2:\n%s", out)
	}
	seen := map[string]bool{}
	for _, r := range stateOf(t, e, p2).Runs[before:] {
		if seen[r.CommandKey] {
			t.Errorf("one finish ran `%s` twice", r.Command)
		}
		seen[r.CommandKey] = true
	}
	if len(seen) != 1 {
		t.Errorf("a done check runs fresh in every finish, once: %d commands", len(seen))
	}
	if _, err := owner(e).Decide(ctx, p2, "review-accept", "", "fine"); err != nil {
		t.Fatalf("accept right after READY FOR REVIEW: %v", err)
	}
	if gitOut(t, repo, "show", "ship/shop:b.txt") != "beta" {
		t.Fatal("the accepted part is not on the branch")
	}
}

// A shared command that fails is still a regression of the earlier part, not run again.
func TestM310SharedCheckStillGuardsEarlierParts(t *testing.T) {
	t.Parallel()
	e, repo, p2 := heldRun(t, obj{"name": "typecheck", "command": "./check.sh a.txt alpha"})
	write(t, repo, "a.txt", "broken\n")
	before := len(stateOf(t, e, p2).Runs)
	r, out := finishText(t, e, p2)
	if r.Status != StActive || !strings.Contains(out, "typecheck") {
		t.Fatalf("a broken earlier part passed:\n%s", out)
	}
	n := 0
	for _, x := range stateOf(t, e, p2).Runs[before:] {
		if strings.Contains(x.Command, "a.txt") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("ran %d times", n)
	}
}

// A look-around run said nothing about the reviewed files, yet it took READY FOR REVIEW away.
func TestM310LookingAroundKeepsTheReview(t *testing.T) {
	t.Parallel()
	e, repo, p2 := heldRun(t)
	passReview(t, e, p2)
	if r, out := finishText(t, e, p2); r.Status != StReadyForReview {
		t.Fatalf("P2:\n%s", out)
	}
	accept := func() error {
		_, err := owner(e).Decide(ctx, p2, "review-accept", "", "fine")
		return err
	}
	run(t, e, p2, "ls", "explore", "")
	run(t, e, p2, "./check.sh b.txt beta", "explore", "") // also the cited check, still passing
	if st := stateOf(t, e, p2); st.Status != StReadyForReview {
		t.Fatalf("a look-around run made the item %s", st.Status)
	}
	run(t, e, p2, "echo more >> b.txt", "explore", "")
	if st := stateOf(t, e, p2); st.Status != StActive {
		t.Fatalf("a run that changed b.txt left the item %s", st.Status)
	}
	write(t, repo, "b.txt", "beta\n")
	if err := accept(); err == nil {
		t.Fatal("accepted after the files changed")
	}
	if r, out := finishText(t, e, p2); r.Status != StReadyForReview {
		t.Fatalf("P2 again:\n%s", out)
	}
	run(t, e, p2, "true", "explore", "")
	if err := accept(); err != nil {
		t.Fatalf("accept after a look-around run: %v", err)
	}
}

// READY FOR REVIEW is never the answer while the accept would be refused.
func TestM310ReadyForReviewIsAlwaysAcceptable(t *testing.T) {
	t.Parallel()
	e, _, p2 := heldRun(t)
	h, err := e.open(p2, true, false)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	res, _, err := h.conclude(FinishResult{Status: StReadyForReview, Snapshot: snap.ID, Tree: snap.Tree, PolicyID: policyID(h.charter), EvidenceIDs: []string{"ev_gone"}}, "done")
	if err != nil || res.Status != StActive || len(res.Missing) != 1 || h.st.Status != StActive {
		t.Fatalf("%v %+v (item %s)", err, res, h.st.Status)
	}
}

// plantParts is the shape of the run: P1 makes package.json, P2's three tasks only read it.
func plantParts() []obj {
	uses := func(t obj, names ...string) obj { t["consumes"] = names; return t }
	base := ptask("T1", "Base", []string{"package.json", "a.txt"}, ac("AC1", "./check.sh a.txt alpha", 1))
	base["produces"] = []string{"package.json", "a.txt:alpha"}
	return []obj{
		{"id": "P1", "title": "Base", "goal": "Set up", "sections": []string{"S3"}, "accept": []string{"Items can be added"}, "tasks": []obj{base}},
		{"id": "P2", "title": "Money, search, delivery", "goal": "Three modules", "sections": []string{"S4"}, "depends_on": []string{"P1"}, "accept": []string{"Pay by card"}, "tasks": []obj{
			uses(ptask("T1", "Money", []string{"b.txt", "b2.txt"}, ac("AC1", "./check.sh b.txt beta", 1)), "package.json"),
			uses(ptask("T2", "Search", []string{"c.txt", "c2.txt"}, ac("AC2", "./check.sh c.txt gamma", 1)), "package.json", "a.txt:alpha"),
			uses(ptask("T3", "Delivery", []string{"d.txt", "d2.txt"}, ac("AC3", "./check.sh d.txt delta", 1)), "package.json"),
		}},
	}
}

// Three independent tasks were built one at a time because each reads package.json, which
// an earlier part made.
func TestM310TasksThatReadAnEarlierPartsFileRunTogether(t *testing.T) {
	t.Parallel()
	f := newConduct(t, autoCharter, true, plantParts())
	r := f.next(t, NextInput{})
	if r.Action != "do" || r.Step != "P1 build T1" {
		t.Fatalf("%+v", r)
	}
	write(t, f.repo, "package.json", "{}\n")
	write(t, f.repo, "a.txt", "alpha\n")
	if r = f.next(t, NextInput{Done: "T1"}); r.Action != "invoke" || r.Step != "P2 wave 1" || len(r.Invoke) != 2 {
		t.Fatalf("P2's independent tasks must run together: %+v", r)
	}

	// A name nobody made still forces one at a time.
	have := func(n string) bool { return n == "package.json" }
	l := PlanLayout{Waves: [][]string{{"T1", "T2"}}, Files: 4}
	if ok, why := ParallelPart(l, []Task{{ID: "T1", Consumes: []string{"package.json"}}, {ID: "T2"}}, "auto", have); !ok {
		t.Errorf("a file the repository has: %s", why)
	}
	if ok, why := ParallelPart(l, []Task{{ID: "T1", Consumes: []string{"Z"}}, {ID: "T2"}}, "auto", have); ok || !strings.Contains(why, "Z") {
		t.Errorf("a name nobody made: %v %q", ok, why)
	}
}

// The owner learned only from the stats that a part was built one task at a time.
func TestM310SummarySaysWhyTasksRunOneAtATime(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, autoCharter, true)
	e := newEngine(t, t.TempDir())
	parts := plantParts()
	p3 := obj{"id": "P3", "title": "Chain", "goal": "Steps", "sections": []string{"S4"}, "depends_on": []string{"P1"}, "accept": []string{"Pay later"}, "tasks": []obj{
		ptask("T1", "One", []string{"e.txt"}, ac("AC1", "./check.sh e.txt eps", 1)),
		after(ptask("T2", "Two", []string{"f.txt"}, ac("AC2", "./check.sh f.txt zeta", 1)), "T1")}}
	p4 := obj{"id": "P4", "title": "Small", "goal": "Small", "sections": []string{"S4"}, "depends_on": []string{"P1"}, "accept": []string{"Pay never"}, "tasks": []obj{
		ptask("T1", "One", []string{"g.txt"}, ac("AC1", "./check.sh g.txt eta", 1)),
		ptask("T2", "Two", []string{"h.txt"}, ac("AC2", "./check.sh h.txt theta", 1))}}
	item := intakeWith(t, e, repo, append(parts, p3, p4))
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "design", Text: testDesign}); err != nil {
		t.Fatal(err)
	}
	ask := intakeNext(stateOf(t, e, item))
	has(t, ask, "P3's tasks are built one after another: T2 needs T1 first", "P4's tasks are built one after another: they write only 2 files")
	if strings.Contains(ask, "P1's tasks") || strings.Contains(ask, "P2's tasks") {
		t.Fatalf("only parts that go one at a time are named:\n%s", ask)
	}
	yes(t, e, item)
	_, out := finishText(t, e, item)
	has(t, out, "P3's tasks are built one after another")
}

// The agents SHIP installs after the yes can't start in the turn that is running: the run
// stopped with "ship-reviewer not found", and nobody had told the owner.
func TestM310YesMessageSaysTheReviewerNeedsANewConversation(t *testing.T) {
	t.Parallel()
	ask := func(home string) string {
		repo := bareSpec(t)
		e := fastConduct(newEngine(t, home))
		intake := bareIntake(t, e, repo, barePart("grep -q alpha a.txt"))
		if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "design", Text: testDesign}); err != nil {
			t.Fatal(err)
		}
		return intakeNext(stateOf(t, e, intake))
	}
	if a := ask(connectedHome(t, Version)); strings.Count(a, "new conversation") != 1 || !strings.Contains(a, "/ship continue") {
		t.Fatalf("say it once:\n%s", a)
	}
	if a := ask(t.TempDir()); strings.Contains(a, "new conversation") {
		t.Fatalf("no agents are installed here:\n%s", a)
	}
}

func TestM310ReviewerThatNeverStartsIsRetriedOnceThenAsked(t *testing.T) {
	t.Parallel()
	parts := twoParts()[:1]
	parts[0]["risk"] = "sensitive"
	f := newConduct(t, `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[],"review":"on"}`, true, parts)
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	f.reinvokeAfter(0)
	first := f.next(t, NextInput{})
	if first.Action != "invoke" || first.Invoke[0].Agent != "ship-reviewer" || !strings.Contains(first.Next, "not found") {
		t.Fatalf("%+v", first)
	}
	again := f.next(t, NextInput{}) // it replied NO PACKET, or the host could not find it
	if again.Action != "invoke" || again.Invoke[0] != first.Invoke[0] {
		t.Fatalf("one retry with the same message: %+v", again)
	}
	a := f.next(t, NextInput{})
	if a.Action != "ask" {
		t.Fatalf("then the owner: %+v", a)
	}
	has(t, a.Ask, "new conversation", "/ship continue", "waive review")
	// The owner opened a new conversation: the Reviewer gets its chance again.
	if r = f.next(t, NextInput{}); r.Action != "invoke" || r.Invoke[0] != first.Invoke[0] {
		t.Fatalf("after the owner's reply: %+v", r)
	}
	pk := rePacketRef.FindString(r.Invoke[0].Message)
	if _, err := reviewer(f.e).ReviewPacketText(ctx, pk); err != nil {
		t.Fatal(err)
	}
	if w := f.next(t, NextInput{}); w.Action != "wait" {
		t.Fatalf("a Reviewer that has its packet is at work: %+v", w)
	}
	if _, err := reviewer(f.e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "fine"}); err != nil {
		t.Fatal(err)
	}
	if d := f.next(t, NextInput{}); d.Action != "ask" || !strings.Contains(d.Ask, "passed") {
		t.Fatalf("%+v", d)
	}
}

// Three criteria share one test file. One call with criterion=all ran it three times and
// used up the limit for the same failure, so the next run was refused.
func TestM310SharedCommandIsOneAttempt(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	e := newEngine(t, t.TempDir())
	part := twoParts()[0]
	part["tasks"] = []obj{ptask("T1", "Alpha", []string{"a.txt"},
		ac("AC1", "./check.sh a.txt alpha", 1), ac("AC2", "./check.sh a.txt alpha", 1), ac("AC3", "./check.sh a.txt alpha", 1))}
	plannedWith(t, e, repo, []obj{part}, nil, nil)
	item, _ := startPartItem(t, e, repo)
	key := func() string { return stateOf(t, e, item).Runs[0].CommandKey }
	streak := func() int { n, _ := sameFailureStreak(stateOf(t, e, item), key()); return n }
	all := func(purpose string) string {
		t.Helper()
		out, err := e.RunCriteria(ctx, item, purpose)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := all("red"); !strings.Contains(out, "Every criterion that needs one has a valid RED") || streak() != 1 {
		t.Fatalf("%d attempts after one call:\n%s", streak(), out)
	}
	runs := stateOf(t, e, item).ran()
	if out := all("green"); strings.Contains(out, "refused") || streak() != 2 {
		t.Fatalf("%d attempts after two calls:\n%s", streak(), out)
	}
	if n := stateOf(t, e, item).ran() - runs; n != 1 {
		t.Errorf("a shared command that fails ran %d times in one call", n)
	}
	// Running it again and again is still a loop.
	all("green")
	if out := all("green"); !strings.Contains(out, "failed the same way 3 times") {
		t.Fatalf("the limit is gone:\n%s", out)
	}
}

// The same criterion failing over and over on the same files is not one attempt.
func TestM310SameCriterionAgainStillCounts(t *testing.T) {
	t.Parallel()
	fail := func(crit, snap, purpose string) evidence.Record {
		return evidence.Record{CommandKey: "k", Criterion: crit, Snapshot: snap, Purpose: purpose, Verdict: evidence.Fail, Signature: "s"}
	}
	for want, runs := range map[int][]evidence.Record{
		1: {fail("AC1", "a", "red"), fail("AC2", "a", "red"), fail("AC3", "a", "red")},
		2: {fail("AC1", "a", "red"), fail("AC2", "a", "red"), fail("AC1", "a", "red"), fail("AC2", "a", "red")},
		3: {fail("AC1", "a", "green"), fail("AC1", "a", "green"), fail("AC1", "a", "green")},
		4: {fail("", "a", "explore"), fail("", "a", "explore"), fail("AC1", "a", "red"), fail("AC2", "b", "red")},
	} {
		if n, _ := sameFailureStreak(&State{Runs: runs}, "k"); n != want {
			t.Errorf("want %d, got %d", want, n)
		}
	}
}

// The Lead's own JSON files stayed in docs/ship after the yes, and the owner had to ask
// what they were. SHIP removes a file it recorded, made in this run and not changed since.
func TestM310IntakeFilesAreRemovedAfterTheYes(t *testing.T) {
	t.Parallel()
	for name, repoOf := range map[string]func(t *testing.T) string{
		"with git":    func(t *testing.T) string { return partsRepo(t, partsCharter, false) },
		"without git": bareSpec,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := repoOf(t)
			gaps := `{"gaps":[{"id":"%s","line":8,"kind":"state","text":"%s","recommended":"Show a hint","changes_build":false}]}`
			write(t, repo, "docs/ship/mine.json", fmt.Sprintf(gaps, "G1", "Empty basket"))
			e := fastConduct(newEngine(t, t.TempDir()))
			intake, _ := specIntake(t, e, repo)
			spec, _ := json.Marshal(obj{"parts": []obj{barePart("grep -q alpha a.txt")}, "context": []string{"S2"}})
			write(t, repo, "docs/ship/spec.json", string(spec))
			write(t, repo, "docs/ship/gaps.json", fmt.Sprintf(gaps, "G2", "Full basket"))
			write(t, repo, "docs/ship/edited.json", fmt.Sprintf(gaps, "G3", "Old basket"))
			write(t, repo, "docs/ship/unread.json", "{}")
			write(t, repo, "docs/extra.json", fmt.Sprintf(gaps, "G4", "Lost basket"))
			for _, in := range []RecordInput{{Kind: "spec", File: "docs/ship/spec.json"}, {Kind: "gap", File: "docs/ship/mine.json"},
				{Kind: "gap", File: "docs/ship/gaps.json"}, {Kind: "gap", File: "docs/ship/edited.json"}, {Kind: "gap", File: "docs/extra.json"}} {
				in.Item = intake
				if out, err := e.Record(ctx, in); err != nil || strings.Contains(out, "NOT RECORDED") {
					t.Fatalf("%s: %v\n%s", in.File, err, out)
				}
			}
			write(t, repo, "docs/ship/edited.json", "{\"mine\":1}\n")
			designAndYes(t, e, intake)
			if _, err := os.Stat(filepath.Join(repo, "docs/ship/spec.json")); err != nil {
				t.Fatal("removed before the plan was finished")
			}
			_, out, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"})
			if err != nil {
				t.Fatal(err)
			}
			left := map[string]bool{"docs/ship/spec.json": false, "docs/ship/gaps.json": false, "docs/ship/mine.json": true,
				"docs/ship/edited.json": true, "docs/ship/unread.json": true, "docs/extra.json": true, "docs/ship/shop-plan.md": true}
			for f, want := range left {
				if _, err := os.Stat(filepath.Join(repo, f)); (err == nil) != want {
					t.Errorf("%s is there: %v, want %v", f, err == nil, want)
				}
			}
			st := stateOf(t, e, intake)
			if res := e.plannedText(st); !strings.Contains(res, "Removed docs/ship/gaps.json, docs/ship/spec.json") {
				t.Errorf("not said:\n%s\n%s", out, res)
			}
			for _, f := range st.IntakeFiles {
				if f.Path == "docs/ship/spec.json" && read(t, e.projectDir(st.Project), "blobs/"+f.SHA) != string(spec) {
					t.Error("SHIP's records don't hold the removed file")
				}
			}
			if n, err := e.Next(ctx, NextInput{Project: repo}); err != nil || !strings.HasPrefix(n.Step, "P1") {
				t.Fatalf("P1 did not start: %v %+v", err, n)
			}
		})
	}
}

// A check whose script is still to be written printed a stack trace into every part's proof.
func TestM310CheckThatIsNotBuiltYetSaysSo(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, partsCharter, false)
	write(t, repo, "package.json", `{"scripts":{"check:data":"node scripts/check-data.mjs"}}`)
	sh(t, repo, "git add -A && git commit -qm package")
	e := newEngine(t, t.TempDir())
	intake := intakeWith(t, e, repo, twoParts())
	if _, err := e.Record(ctx, RecordInput{Item: intake, Kind: "spec", DoneChecks: rawJSON(t, []obj{{"name": "data", "command": "npm run check:data"}})}); err != nil {
		t.Fatal(err)
	}
	finishIntake(t, e, intake)
	p1, _ := startPartItem(t, e, repo)
	buildPart(t, e, repo, p1, [][2]string{{"a.txt", "alpha\n"}}, [][2]string{{"AC1", "./check.sh a.txt alpha"}})
	r, out := finishText(t, e, p1)
	if len(r.Missing) > 0 {
		t.Fatalf("P1:\n%s", out)
	}
	proof := strings.Join(r.Proof, "\n")
	has(t, proof, "`npm run check:data`", "not built yet", "scripts/check-data.mjs")
	if strings.Contains(proof, "First lines") || strings.Contains(proof, " at ") {
		t.Fatalf("shows the failure of a file that isn't there:\n%s", proof)
	}
}

// A landing left no line in the trace, only refusals did.
func TestM310LandingIsTraced(t *testing.T) {
	t.Parallel()
	e, repo, p2 := heldRun(t)
	passReview(t, e, p2)
	if r, out := finishText(t, e, p2); r.Status != StReadyForReview {
		t.Fatalf("P2:\n%s", out)
	}
	if _, err := owner(e).Decide(ctx, p2, "review-accept", "", "fine"); err != nil {
		t.Fatal(err)
	}
	landings := func() (n int, text string) {
		for _, l := range trace.Read(e.projectDir(stateOf(t, e, p2).Project)) {
			if l.Kind == trace.KindGit && l.Event == "landed" {
				n, text = n+1, l.Text
			}
		}
		return n, text
	}
	if _, err := owner(e).CommitSpec(ctx, repo, "docs/shop.md", true); err != nil {
		t.Fatal(err)
	}
	if n, _ := landings(); n != 0 {
		t.Fatal("a dry run is no landing")
	}
	if _, err := owner(e).CommitSpec(ctx, repo, "docs/shop.md", false); err != nil {
		t.Fatal(err)
	}
	if n, text := landings(); n != 1 || !strings.Contains(text, "ship/shop") {
		t.Fatalf("%d landings traced: %q", n, text)
	}
}

// While the last part waited for the owner, the final report said its files "differ" and that
// the owner should put them back.
func TestM310WaitingPartIsNotReportedAsChangedFiles(t *testing.T) {
	t.Parallel()
	e, repo, p2 := heldRun(t)
	passReview(t, e, p2)
	_, out := finishText(t, e, p2)
	if strings.Contains(out, "puts them back") || strings.Contains(out, "The user commits") {
		t.Fatalf("P2's own files:\n%s", out)
	}
	has(t, out, "SPEC FINISHED, NOT FULLY VERIFIED", "Awaiting the owner's review: P2", "once no part waits")
	write(t, repo, "a.txt", "alpha\nchanged by hand\n") // a finished part's file still counts
	h, err := e.open(p2, false, false)
	if err != nil {
		t.Fatal(err)
	}
	v := e.specViewOf(h.st.Project, h.st.Spec)
	_, plan, _ := v.planFor(h.st)
	has(t, strings.Join(h.specProblems(ctx, v, plan), "\n"), "a.txt")
}
