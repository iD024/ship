package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/spec"
)

func TestM39CriterionClass(t *testing.T) {
	t.Parallel()
	for cmd, want := range map[string]string{
		"npm test": "", "npm run test:unit": "", "npx vitest run": "", "pytest -q": "", "go test ./...": "", "flutter test": "",
		"cargo test": "", "node --test": "", "yarn test": "", "jest": "",
		"node -e \"process.exit(1)\"": "check", "test -f a.txt": "check", "grep -q x a.txt": "check", "./check.sh a": "check",
		"npm run build": "check", "npm run lint": "check", "flutter analyze": "check",
	} {
		if got := criterionClass(cmd); got != want {
			t.Errorf("%q: class %q, want %q", cmd, got, want)
		}
	}
}

// 0.3.9 A3: checks that aren't tests get an engine-run RED; a Builder needs none.
func TestM39CheckRedByEngine(t *testing.T) {
	t.Parallel()
	p1 := obj{"id": "P1", "title": "Files", "goal": "Add files", "sections": []string{"S3"}, "accept": []string{"Items can be added"},
		"tasks": []obj{ptask("T1", "Files", []string{"a.txt", "ready.txt"},
			ac("AC1", "test -f a.txt", 1),
			ac("AC2", "test -f ready.txt || ! test -f never.txt", 1))}}
	f := newConduct(t, parallelCharter, true, []obj{p1})
	r := f.next(t, NextInput{})
	txt, err := f.b.BuilderPacket(ctx, reTk.FindString(r.Invoke[0].Message))
	if err != nil || !strings.Contains(txt, "AC2 already passes: it can't prove this task") || strings.Contains(txt, "AC1 already passes") {
		t.Fatalf("packet: %v\n%s", err, txt)
	}
	if !strings.Contains(txt, "SHIP already ran this check before your work") {
		t.Fatalf("AC1 should say the engine ran it:\n%s", txt)
	}
	f.build(t, r.Invoke[0], false, map[string]string{"a.txt": "alpha\n", "ready.txt": "ok\n"})
	d := f.next(t, NextInput{})
	if d.Action != "done" {
		t.Fatalf("a Builder with no RED runs must be accepted: %+v", d)
	}
	st := stateOf(t, f.e, stateItemOf(t, f, "P1"))
	var weak, red int
	for _, c := range st.Criteria {
		s := statusOf(st, c, "", nil)
		if s.weak != nil {
			weak++
		}
		if s.red != nil {
			red++
		}
	}
	if weak != 1 || red != 1 {
		t.Fatalf("want AC1 RED and AC2 weak, got red %d weak %d", red, weak)
	}
}

// A spec part never needs the owner to waive a failing-test run. SHIP
// records it when the test comes first, derives it when the code is already there, and
// calls a check that passes either way weak proof.

const (
	cartCode     = "package cart\n\nfunc Add(a, b int) int { return a + b }\n"
	cartTest     = "package cart\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(1, 2) != 3 {\n\t\tt.Fatal(\"Add(1, 2) is wrong\")\n\t}\n}\n"
	cartStub     = "package cart\n\nfunc Add(a, b int) int { return 0 }\n"
	cartWeakTest = "package cart\n\nimport \"testing\"\n\nfunc TestNothing(t *testing.T) {}\n"
)

var goModule = map[string]string{"go.mod": "module shop\n\ngo 1.21\n"}

// cartPart is a part whose one criterion is a Go test it writes itself.
func cartPart(crit ...obj) []obj {
	if len(crit) == 0 {
		crit = []obj{ac("AC1", "go test ./cart", 1)}
	}
	return []obj{{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"},
		"tasks": []obj{ptask("T1", "Cart", []string{"cart/**", "ready.txt"}, crit...)}}}
}

func noWaivers(t *testing.T, f *conductFx) *State {
	t.Helper()
	st := stateOf(t, f.e, partItem(t, f, "P1"))
	if len(st.Waivers) != 0 || !finished(st) {
		t.Fatalf("status %s, waivers %+v", st.Status, st.Waivers)
	}
	return st
}

// Study site AC2/AC3: the engine ran the check before the test file existed, got no parsed
// failure, and only a waiver let the part finish.
func TestM310LeadTaskWithCodeAndTestAtOnceDerivesItsRed(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, partsCharter, false, cartPart(), goModule)
	r := f.next(t, NextInput{})
	if r.Action != "do" {
		t.Fatalf("%+v", r)
	}
	if len(stateOf(t, f.e, partItem(t, f, "P1")).Runs) != 0 {
		t.Fatal("a test nobody wrote yet has nothing to run")
	}
	write(t, f.repo, "cart/cart.go", cartCode)
	write(t, f.repo, "cart/cart_test.go", cartTest)
	d := f.next(t, NextInput{Done: "T1"})
	if d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") || !strings.Contains(d.Report, "derived") {
		t.Fatalf("%+v", d)
	}
	st := noWaivers(t, f)
	if s := statusOf(st, st.Criteria[0], "", nil); s.red == nil || s.red.Derived != "red" {
		t.Fatalf("red: %+v", s.red)
	}
	if p := strings.Join(st.LastFinish.Proof, "\n"); !strings.Contains(p, "AC1: pass") || !strings.Contains(p, "derived") {
		t.Fatalf("proof lines:\n%s", p)
	}
	if left, _ := filepath.Glob(filepath.Join(f.e.Home, "wt", "*", "*", "*")); len(left) != 0 {
		t.Fatalf("worktrees left: %v", left)
	}
	if b := gitOut(t, f.repo, "branch", "--list", "ship/it_*"); b != "" {
		t.Fatalf("branches left: %s", b)
	}
}

// The task text asks for the test first and says how SHIP records its failure.
func TestM310LeadTaskTextAsksForTheTestFirst(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, partsCharter, false, cartPart(), goModule)
	r := f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	if strings.Contains(r.Do, "ignore") && !strings.Contains(r.Do, "never follow") || strings.Contains(r.Do, "ship_report") || strings.Contains(r.Do, "Worktree:") {
		t.Fatalf("a Lead's task is not a Builder's packet:\n%s", r.Do)
	}
	i, j, k := strings.Index(r.Do, "test for AC1"), strings.Index(r.Do, "purpose=red"), strings.Index(r.Do, "write the code")
	if i < 0 || j < i || k < j || !strings.Contains(r.Do, item) || !strings.Contains(r.Do, "done=\"T1\"") {
		t.Fatalf("steps in order (%d %d %d):\n%s", i, j, k, r.Do)
	}
	write(t, f.repo, "cart/cart.go", cartStub)
	write(t, f.repo, "cart/cart_test.go", cartTest)
	out, err := f.e.RunCriteria(ctx, item, "red")
	if err != nil || !strings.Contains(out, "Every criterion that needs one has a valid RED") {
		t.Fatalf("%v\n%s", err, out)
	}
	write(t, f.repo, "cart/cart.go", cartCode)
	d := f.next(t, NextInput{Done: "T1"})
	if d.Action != "done" || strings.Contains(d.Report, "derived") || strings.Contains(d.Report, "eak proof") {
		t.Fatalf("a recorded RED needs no note: %+v", d)
	}
	noWaivers(t, f)
}

// ship_run(criterion=all) covers the tasks handed out so far, not tests nobody wrote yet.
func TestM310RunAllCoversTheTasksHandedOut(t *testing.T) {
	t.Parallel()
	parts := cartPart()
	parts[0]["tasks"] = append(parts[0]["tasks"].([]obj), obj{"id": "T2", "title": "Pay", "writes": []string{"pay/**"}, "depends_on": []string{"T1"},
		"criteria": []obj{ac("AC2", "go test ./pay", 1)}})
	f := newConductWith(t, partsCharter, false, parts, goModule)
	f.next(t, NextInput{})
	write(t, f.repo, "cart/cart.go", cartStub)
	write(t, f.repo, "cart/cart_test.go", cartTest)
	out, err := f.e.RunCriteria(ctx, partItem(t, f, "P1"), "red")
	if err != nil || strings.Contains(out, "AC2") || !strings.Contains(out, "AC1") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// Study site AC16: the Lead built the part and called ship_finish itself.
func TestM310ShipFinishDerivesTheRedItself(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, parallelCharter, true, cartPart(ac("AC1", "go test ./cart", 1), ac("AC2", "test -f ready.txt", 1), ac("AC3", "test -f go.mod", 1)), goModule)
	item, _ := startPartItem(t, f.e, f.repo)
	write(t, f.repo, "cart/cart.go", cartCode)
	write(t, f.repo, "cart/cart_test.go", cartTest)
	write(t, f.repo, "ready.txt", "ok\n")
	r, _, err := f.e.Finish(ctx, FinishInput{Item: item, Summary: "built"})
	if err != nil || r.Status != StVerified && r.Status != StChecked {
		t.Fatalf("%v %+v", err, r)
	}
	noWaivers(t, f)
	// Study site AC23/AC24: checks that aren't tests get their base run here too.
	want := map[string]string{"AC1": "derived", "AC2": "derived", "AC3": "Weak proof"}
	for _, l := range r.Proof {
		id, _, _ := strings.Cut(l, ":")
		if w := want[id]; w != "" && strings.Contains(l, w) {
			delete(want, id)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing notes %v in:\n%s", want, strings.Join(r.Proof, "\n"))
	}
}

func TestM310CheckThatPassesAnywayIsWeakProofNotAWaiver(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, partsCharter, false, cartPart(), goModule)
	f.next(t, NextInput{})
	write(t, f.repo, "cart/cart.go", cartCode)
	write(t, f.repo, "cart/cart_test.go", cartWeakTest)
	d := f.next(t, NextInput{Done: "T1"})
	if d.Action != "done" || !strings.Contains(d.Say, "AC1 also passes without this part's code") || !strings.Contains(d.Report, "Weak proof") {
		t.Fatalf("%+v", d)
	}
	noWaivers(t, f)
}

// The test needs a file git ignores: SHIP can't try it elsewhere, and says that.
func TestM310UntriedRedIsSaidHonestly(t *testing.T) {
	t.Parallel()
	mod := map[string]string{"go.mod": goModule["go.mod"], ".gitignore": "secret.txt\n"}
	f := newConductWith(t, partsCharter, false, cartPart(), mod)
	write(t, f.repo, "secret.txt", "x\n")
	f.next(t, NextInput{})
	write(t, f.repo, "cart/cart.go", cartCode)
	write(t, f.repo, "cart/cart_test.go", "package cart\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestAdd(t *testing.T) {\n\tif _, err := os.Stat(\"../secret.txt\"); err != nil || Add(1, 2) != 3 {\n\t\tt.Fatal(\"no\")\n\t}\n}\n")
	d := f.next(t, NextInput{Done: "T1"})
	if d.Action != "done" || !strings.Contains(d.Say, "couldn't be tried without this part's code") {
		t.Fatalf("%+v", d)
	}
	noWaivers(t, f)
}

func TestM310StrictCharterKeepsTheHardGate(t *testing.T) {
	t.Parallel()
	charter := `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[],"integrity":"strict"}`
	f := newConductWith(t, charter, true, cartPart(), goModule)
	item, _ := startPartItem(t, f.e, f.repo)
	write(t, f.repo, "cart/cart.go", cartCode)
	write(t, f.repo, "cart/cart_test.go", cartTest)
	r, _, err := f.e.Finish(ctx, FinishInput{Item: item, Summary: "built", Disclosures: "none"})
	if err != nil || !strings.Contains(strings.Join(r.Missing, "\n"), "AC1 has no valid RED") {
		t.Fatalf("%v %+v", err, r)
	}
}

// A Builder that wrote test and code together isn't sent round again for the RED.
func TestM310BuilderReportDerivesTheRed(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, parallelCharter, true, cartPart(), goModule)
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], false, map[string]string{"cart/cart.go": cartCode, "cart/cart_test.go": cartTest})
	d := f.next(t, NextInput{})
	if d.Action != "done" || !strings.Contains(d.Report, "derived") {
		t.Fatalf("%+v", d)
	}
	noWaivers(t, f)
}

// A task whose files a Builder already half wrote has no honest "before" in the checkout.
func TestM310NoBaseRunOnATaskAlreadyStarted(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	pk := reTk.FindString(r.Invoke[0].Message)
	f.b.BuilderPacket(ctx, pk)
	if _, err := f.b.BuilderWrite(ctx, pk, "a.txt", "alpha\n"); err != nil {
		t.Fatal(err)
	}
	f.next(t, NextInput{Solo: "you do it"})
	d := f.next(t, NextInput{Done: "T1"})
	if d.Action != "done" || strings.Contains(d.Report, "Weak proof") {
		t.Fatalf("%+v", d)
	}
}

func TestM310PartTestFiles(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]bool{"cart/cart_test.go": true, "src/a.test.ts": true, "tests/fixtures/x.json": true, "src/a.ts": false, "scripts/count.mjs": true, "a.txt": false, "scripts/other.mjs": false} {
		crit := []Criterion{specCriterion(spec.TaskCriterion{ID: "AC1", Check: "node scripts/count.mjs public"}), specCriterion(spec.TaskCriterion{ID: "AC2", Check: "grep -q x a.txt"})}
		if got := provesOnly(path, crit); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}
