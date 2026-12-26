package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The solo note in the figures covers one part's go-solo too, not only the whole run's.
func TestM310StatsShowAPartsGoSolo(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	f.next(t, NextInput{})
	f.goSolo(t, partItem(t, f, "P1"))
	has(t, f.stats(t), "owner switched to solo", "built by one Builder at first, then the Lead")
}

// `done` is about the part that was open when the Lead called, not the one that opens next.
func TestM310DoneDoesNotReachTheNextPart(t *testing.T) {
	t.Parallel()
	parts := append(mixedPart(), twoParts()[1])
	parts[1]["tasks"] = []obj{ptask("T1", "Eps", []string{"e.txt"}, ac("AC1", "./check.sh e.txt eps", 1))}
	f := newConduct(t, autoCharter, false, parts)
	var r NextResult
	done := ""
	for _, w := range []struct{ task, file, text string }{{"T1", "a.txt", "alpha\n"}, {"T2", "b.txt", "beta\n"}, {"T3", "c.txt", "gamma\n"}, {"T4", "d.txt", "delta\n"}} {
		if r = f.next(t, NextInput{Done: done}); r.Step != "P1 build "+w.task {
			t.Fatalf("%+v", r)
		}
		write(t, f.repo, w.file, w.text)
		done = w.task
	}
	// P2 has no T4: closing P1 must not fail on it.
	if r = f.next(t, NextInput{Done: "T4", WaitS: 60}); r.Action != "do" || r.Step != "P2 build T1" || strings.Contains(r.Do, "checks fail") {
		t.Fatalf("%+v", r)
	}

	g := newConduct(t, autoCharter, false, twoParts())
	g.next(t, NextInput{})
	write(t, g.repo, "a.txt", "alpha\n")
	if r = g.next(t, NextInput{Done: "T1", WaitS: 60}); r.Step != "P2 build T1" || strings.Contains(r.Do, "checks fail") {
		t.Fatalf("P2's T1 is judged before it was handed out: %+v", r)
	}
}

func TestM39FinishRefusesProductEditsWhileBuildersAreOut(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	write(t, f.repo, "a.txt", "alpha\n")
	_, _, err := f.e.Finish(ctx, FinishInput{Item: item})
	if err == nil || !strings.Contains(err.Error(), "P1's Builder has work it hasn't answered") || !strings.Contains(err.Error(), "ship_next") {
		t.Fatalf("finish: %v", err)
	}
}

func TestM39FinishRefusesFilesOutsideThePartsTasks(t *testing.T) {
	t.Parallel()
	f := newConduct(t, partsCharter, false, twoParts())
	if r := f.next(t, NextInput{}); r.Action != "do" {
		t.Fatalf("%+v", r)
	}
	item := partItem(t, f, "P1")
	write(t, f.repo, "a.txt", "alpha\n")
	write(t, f.repo, "b.txt", "beta\n") // P2's file
	_, _, err := f.e.Finish(ctx, FinishInput{Item: item})
	if err == nil || !strings.Contains(err.Error(), "may not write b.txt") {
		t.Fatalf("finish: %v", err)
	}
}

func TestM39OwnerSoloBuildsRestPartByPartWithCommits(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	if r := f.next(t, NextInput{}); r.Action != "invoke" {
		t.Fatalf("%+v", r)
	}
	r := f.next(t, NextInput{Solo: "just do it yourself"})
	if r.Action != "do" || r.Step != "P1 build T1" || !strings.Contains(r.Say, "switched the rest of this run to solo") {
		t.Fatalf("after solo: %+v", r)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	r = f.next(t, NextInput{Done: "T1"})
	if r.Action != "do" || r.Step != "P2 build T1" || !strings.Contains(r.Say, "committed to ship/shop") {
		t.Fatalf("P2: %+v", r)
	}
	write(t, f.repo, "b.txt", "beta\n")
	r = f.next(t, NextInput{Done: "T1"})
	if r.Action != "done" {
		t.Fatalf("done: %+v", r)
	}
	if n := gitOut(t, f.repo, "rev-list", "--count", "HEAD..ship/shop"); n != "2" {
		t.Fatalf("want one commit per part, got %s", n)
	}
	st := f.e.projectStates(mustPid(t, f.e, f.repo))
	got := 0
	for _, s := range st {
		got += countReason(s.Takeovers, reasonOwnerSolo)
		if s.SpecRole == "part" && s.SpecPart == "P1" && !strings.Contains(RenderHandoff(s, f.charterOf(t)), "switched this run") {
			t.Fatal("handoff must show the owner's solo")
		}
	}
	if got != 1 {
		t.Fatalf("owner_solo recorded %d times", got)
	}
	if again := f.next(t, NextInput{Solo: "again"}); again.Action != "done" {
		t.Fatalf("%+v", again)
	}
}

func TestM39NoEngineTextOffersSolo(t *testing.T) {
	t.Parallel()
	err := filepath.Walk("..", func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), "solo=true") {
			t.Errorf("%s offers solo=true", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestM39SetupRunTakesNoCriterionAndIsNoProof(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	if _, err := e.Run(ctx, RunInput{Item: item, Purpose: "setup", Command: "true", Criterion: "AC1"}, nil); err == nil || !strings.Contains(err.Error(), "takes no criterion") {
		t.Fatalf("%v", err)
	}
	out, err := e.Run(ctx, RunInput{Item: item, Purpose: "setup", Command: "true"}, nil)
	if err != nil || out.Evidence.Purpose != "setup" {
		t.Fatalf("%v %+v", err, out)
	}
}

func TestM310AgentsInstalledMidPartWaitForTheNextPart(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, false, twoParts())
	if r := f.next(t, NextInput{}); r.Action != "do" || r.Step != "P1 build T1" {
		t.Fatalf("start: %+v", r)
	}
	p1 := partItem(t, f, "P1")
	write(t, f.repo, roleFile, "name: ship-builder\n")
	sh(t, f.repo, "echo .agents >> .git/info/exclude")
	r := f.next(t, NextInput{})
	if r.Action != "do" || r.Step != "P1 build T1" || len(r.Invoke) != 0 {
		t.Fatalf("P1 changed hands: %+v", r)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	if why := f.gate(t, p1); why != "" {
		t.Fatalf("the finish guard counts the Lead's own packets: %s", why)
	}
	r = f.next(t, NextInput{Done: "T1"})
	if r.Action != "invoke" || r.Step != "P2 builder" {
		t.Fatalf("P2 uses the Builders: %+v", r)
	}
	if st := stateOf(t, f.e, p1); len(st.Handouts) != 0 || st.BranchCommit == nil {
		t.Fatalf("P1: %d Builder starts, commit %+v", len(st.Handouts), st.BranchCommit)
	}
}

func TestM310RemovingTheRoleMidPartChangesTheNextPartOnly(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	r := f.next(t, NextInput{})
	if r.Action != "invoke" {
		t.Fatalf("%+v", r)
	}
	sh(t, f.repo, "git rm -q --cached "+roleFile+" && git commit -qm x && echo .agents >> .git/info/exclude")
	os.RemoveAll(filepath.Join(f.repo, ".agents"))
	if w := f.next(t, NextInput{}); w.Action != "wait" {
		t.Fatalf("the Builder is still out: %+v", w)
	}
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	if r = f.next(t, NextInput{}); r.Action != "ask" || !strings.Contains(r.Ask, roleFile) {
		t.Fatalf("a file outside the part changed: %+v", r)
	}
	if r = f.next(t, NextInput{}); r.Action != "do" || r.Step != "P2 build T1" {
		t.Fatalf("P2 is the Lead's: %+v", r)
	}
}

func TestM310FinishGuardRefusesWhenItCannotLook(t *testing.T) {
	t.Parallel()
	f := newConduct(t, partsCharter, false, twoParts())
	f.next(t, NextInput{})
	withHandle(t, f.e, partItem(t, f, "P1"), func(h *handle) {
		h.st.BaseTree = strings.Repeat("1", 40)
		if why := f.e.conductorPartGate(ctx, h); !strings.Contains(why, "Refused") || !strings.Contains(why, "git") {
			t.Fatalf("gate: %q", why)
		}
	})
}

func TestM310StatusSaysWhoBuilds(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	if s := RenderHandoff(stateOf(t, f.e, item), f.charterOf(t)); !strings.Contains(s, "Built by: one Builder, from a task file.") {
		t.Fatalf("status:\n%s", s)
	}
	f.goSolo(t, item)
	if s := RenderHandoff(stateOf(t, f.e, item), f.charterOf(t)); !strings.Contains(s, "Built by: one Builder at first, then the Lead (the owner switched this part to solo)") {
		t.Fatalf("status:\n%s", s)
	}
}
