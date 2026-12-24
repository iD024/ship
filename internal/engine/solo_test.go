package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/policy"
)

func partItem(t *testing.T, f *conductFx, part string) string {
	t.Helper()
	for _, st := range f.e.projectStates(mustPid(t, f.e, f.repo)) {
		if st.SpecRole == "part" && st.SpecPart == part {
			return st.Item
		}
	}
	t.Fatalf("no item for %s", part)
	return ""
}

func TestM39FinishRefusesProductEditsWhileBuildersAreOut(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	write(t, f.repo, "a.txt", "alpha\n")
	_, _, err := f.e.Finish(ctx, FinishInput{Item: item})
	if err == nil || !strings.Contains(err.Error(), "Builders are still working") || !strings.Contains(err.Error(), "ask the owner") {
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

func (f *conductFx) charterOf(t *testing.T) policy.Charter {
	t.Helper()
	c, _, err := policy.Load(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	return c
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

func TestM39WaitingNextWakesWhenABuilderReports(t *testing.T) {
	f := newConduct(t, parallelCharter, true, twoParts())
	r := f.next(t, NextInput{})
	go func() {
		time.Sleep(300 * time.Millisecond)
		f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	}()
	start := time.Now()
	w := f.next(t, NextInput{WaitS: 20})
	if w.Action != "invoke" || w.Step != "P2 wave 1" || time.Since(start) > 15*time.Second {
		t.Fatalf("%+v after %v", w, time.Since(start))
	}
}

func TestM39WaitStepIsOneLineAndWaitsItsBudget(t *testing.T) {
	f := newConduct(t, parallelCharter, true, twoParts())
	f.next(t, NextInput{})
	start := time.Now()
	w := f.next(t, NextInput{WaitS: 2})
	if w.Action != "wait" || w.Next != waitLine || time.Since(start) < 1500*time.Millisecond {
		t.Fatalf("%+v after %v", w, time.Since(start))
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

// Who builds a part is decided when the part starts, recorded, and read by
// everything; going solo works in every state and loses no Builder's files.

const roleFile = ".agents/agents/ship-builder.md"

func (f *conductFx) goSolo(t *testing.T, item string) string {
	t.Helper()
	out, err := owner(f.e).Decide(ctx, item, "go-solo", "", "I'd rather you did it")
	if err != nil {
		t.Fatalf("go-solo: %v", err)
	}
	return out
}

// builderStarts counts the attempts that were a Builder's (not a task handed to the Lead).
func builderStarts(st *State) int {
	n := 0
	if st.Crew != nil {
		for _, a := range st.Crew.Attempts {
			if a.Wave > 0 {
				n++
			}
		}
	}
	return n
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
	if r.Action != "invoke" || r.Step != "P2 wave 1" {
		t.Fatalf("P2 uses the Builders: %+v", r)
	}
	if st := stateOf(t, f.e, p1); builderStarts(st) != 0 || st.BranchCommit == nil {
		t.Fatalf("P1: %d Builder starts, commit %+v", builderStarts(st), st.BranchCommit)
	}
}

func (f *conductFx) gate(t *testing.T, item string) (why string) {
	t.Helper()
	withHandle(t, f.e, item, func(h *handle) { why = f.e.conductorPartGate(ctx, h) })
	return why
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
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	if r = f.next(t, NextInput{}); r.Action != "do" || r.Step != "P2 build T1" {
		t.Fatalf("P2 is the Lead's: %+v", r)
	}
}

func TestM310GoSoloWithNoWaves(t *testing.T) {
	t.Parallel()
	// Before ship_next's first step, with the Builders installed.
	f := newConduct(t, parallelCharter, true, twoParts())
	item, _ := startPartItem(t, f.e, f.repo)
	for range 3 { // safe to repeat
		if out := f.goSolo(t, item); !strings.Contains(out, "you build") && !strings.Contains(out, "The Lead builds") {
			t.Fatalf("go-solo says who builds now: %s", out)
		}
	}
	r := f.next(t, NextInput{})
	if r.Action != "do" || r.Step != "P1 build T1" || !strings.Contains(r.Do, "the owner switched this part to solo") {
		t.Fatalf("after go-solo: %+v", r)
	}
	f.goSolo(t, item) // and again while the Lead holds the task
	if r = f.next(t, NextInput{}); r.Action != "do" || builderStarts(stateOf(t, f.e, item)) != 0 {
		t.Fatalf("a Builder started: %+v", r)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	if why := f.gate(t, item); why != "" {
		t.Fatalf("finish guard: %s", why)
	}
	// It is this part's setting: the next part starts with Builders again.
	if r = f.next(t, NextInput{Done: "T1"}); r.Action != "invoke" || r.Step != "P2 wave 1" {
		t.Fatalf("P2: %+v", r)
	}

	// A part the Lead was already building.
	g := newConduct(t, partsCharter, false, twoParts()[:1])
	g.next(t, NextInput{})
	g.goSolo(t, partItem(t, g, "P1"))
	if r := g.next(t, NextInput{}); r.Action != "do" || !strings.Contains(r.Do, "switched this part to solo") {
		t.Fatalf("%+v", r)
	}
}

func TestM310GoSoloKeepsABuildersFiles(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	pk := reTk.FindString(r.Invoke[0].Message)
	if _, err := f.b.BuilderPacket(ctx, pk); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.BuilderWrite(ctx, pk, "a.txt", "half done\n"); err != nil {
		t.Fatal(err)
	}
	item := partItem(t, f, "P1")
	out := f.goSolo(t, item)
	if !strings.Contains(out, "a.txt") || !strings.Contains(out, "in your checkout") {
		t.Fatalf("go-solo must say where T1's files are: %s", out)
	}
	if got := read(t, f.repo, "a.txt"); got != "half done\n" {
		t.Fatalf("checkout holds %q", got)
	}
	if got := gitOut(t, f.repo, "show", "ship/"+item+"/T1:a.txt"); got != "half done" {
		t.Fatalf("task branch holds %q", got)
	}
	if _, err := f.b.BuilderWrite(ctx, pk, "a.txt", "late\n"); err == nil {
		t.Fatal("the stopped Builder may not write")
	}
	n := builderStarts(stateOf(t, f.e, item))
	f.goSolo(t, item)
	r = f.next(t, NextInput{})
	if r.Action != "do" || r.Step != "P1 build T1" || !strings.Contains(r.Do, "already in the checkout: a.txt") {
		t.Fatalf("after go-solo: %+v", r)
	}
	if got := builderStarts(stateOf(t, f.e, item)); got != n {
		t.Fatalf("a new Builder was started (%d -> %d)", n, got)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	if r = f.next(t, NextInput{Done: "T1"}); r.Action != "done" {
		t.Fatalf("finish: %+v", r)
	}
	if refs := gitOut(t, f.repo, "for-each-ref", "refs/ship/saved"); refs != "" {
		t.Fatalf("files that reached the checkout need no saved copy after the commit: %s", refs)
	}
}

func TestM310GoSoloLeavesTheOwnersEditAndSaysWhereTheFilesAre(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	pk := reTk.FindString(r.Invoke[0].Message)
	f.b.BuilderPacket(ctx, pk)
	if _, err := f.b.BuilderWrite(ctx, pk, "a.txt", "the Builder's\n"); err != nil {
		t.Fatal(err)
	}
	write(t, f.repo, "a.txt", "mine\n")
	item := partItem(t, f, "P1")
	out := f.goSolo(t, item)
	ref := "refs/ship/saved/" + item + "/T1-1"
	if read(t, f.repo, "a.txt") != "mine\n" || !strings.Contains(out, ref) {
		t.Fatalf("checkout %q, said: %s", read(t, f.repo, "a.txt"), out)
	}
	if got := gitOut(t, f.repo, "show", ref+":a.txt"); got != "the Builder's" {
		t.Fatalf("saved copy: %q", got)
	}
	if r = f.next(t, NextInput{}); r.Action != "do" || !strings.Contains(r.Do, ref) {
		t.Fatalf("the Lead must hear where the files are: %+v", r)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	if r = f.next(t, NextInput{Done: "T1"}); r.Action != "done" {
		t.Fatalf("finish: %+v", r)
	}
	if got := gitOut(t, f.repo, "show", ref+":a.txt"); got != "the Builder's" {
		t.Fatalf("the copy must outlive the part: %q", got)
	}
}

// One task reported, one still out: both tasks' files reach the checkout.
func TestM310GoSoloKeepsReportedWorkOfAnOpenWave(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, pairPart())
	r := f.next(t, NextInput{})
	if len(r.Invoke) != 2 {
		t.Fatalf("%+v", r)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	pk := reTk.FindString(r.Invoke[1].Message)
	f.b.BuilderPacket(ctx, pk)
	if _, err := f.b.BuilderWrite(ctx, pk, "b.txt", "be\n"); err != nil {
		t.Fatal(err)
	}
	r = f.next(t, NextInput{Solo: "do it yourself"})
	if r.Action != "do" || read(t, f.repo, "a.txt") != "alpha\n" || read(t, f.repo, "b.txt") != "be\n" {
		t.Fatalf("%+v\na=%q b=%q", r, read(t, f.repo, "a.txt"), read(t, f.repo, "b.txt"))
	}
	if !strings.Contains(r.Say, "a.txt") || !strings.Contains(r.Say, "b.txt") {
		t.Fatalf("say: %s", r.Say)
	}
}

// A retry after a missed deadline removes the worktree too.
func TestM310RetryKeepsTheEarlierAttemptsFiles(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	pk := reTk.FindString(r.Invoke[0].Message)
	f.b.BuilderPacket(ctx, pk)
	if _, err := f.b.BuilderWrite(ctx, pk, "a.txt", "half done\n"); err != nil {
		t.Fatal(err)
	}
	f.e.Now = func() time.Time { return time.Now().Add(3 * time.Hour) }
	r = f.next(t, NextInput{})
	ref := "refs/ship/saved/" + partItem(t, f, "P1") + "/T1-1"
	if r.Action != "invoke" || !strings.Contains(r.Say, ref) {
		t.Fatalf("retry: %+v", r)
	}
	if got := gitOut(t, f.repo, "show", ref+":a.txt"); got != "half done" {
		t.Fatalf("saved copy: %q", got)
	}
}

func TestM310CleanKeepsUnsavedFiles(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	pk := reTk.FindString(r.Invoke[0].Message)
	f.b.BuilderPacket(ctx, pk)
	if _, err := f.b.BuilderWrite(ctx, pk, "a.txt", "half done\n"); err != nil {
		t.Fatal(err)
	}
	item := partItem(t, f, "P1")
	o := owner(f.e)
	if _, err := o.Decide(ctx, item, "cancel", "", "stop"); err != nil {
		t.Fatal(err)
	}
	out, err := o.Clean(ctx, f.repo, item)
	ref := "refs/ship/saved/" + item + "/T1-1"
	if err != nil || !strings.Contains(out, ref) {
		t.Fatalf("clean: %v\n%s", err, out)
	}
	if got := gitOut(t, f.repo, "show", ref+":a.txt"); got != "half done" {
		t.Fatalf("saved copy: %q", got)
	}
}

func TestM310FinishGuardRefusesWhenItCannotLook(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	f.next(t, NextInput{})
	withHandle(t, f.e, partItem(t, f, "P1"), func(h *handle) {
		h.st.BaseTree = strings.Repeat("1", 40)
		if why := f.e.conductorPartGate(ctx, h); !strings.Contains(why, "Refused") || !strings.Contains(why, "git") {
			t.Fatalf("gate: %q", why)
		}
	})
}

// The agents SHIP installed after the yes may not exist in the open conversation: when no
// Builder starts, the Lead builds, and nobody has to restart anything.
func TestM310LeadBuildsWhenInstalledBuildersNeverStart(t *testing.T) {
	noGitIdentity(t)
	t.Run("same conversation", func(t *testing.T) { neverStart(t, false) })
	t.Run("then a new one", func(t *testing.T) { neverStart(t, true) })
}

func neverStart(t *testing.T, newConversation bool) {
	repo := bareSpec(t)
	e := fastConduct(newEngine(t, connectedHome(t, Version)))
	zero := time.Duration(0)
	e.knobs.reinvokeAfter = &zero
	p2 := barePart("grep -q beta b.txt")
	p2["id"], p2["title"], p2["sections"], p2["accept"], p2["depends_on"] = "P2", "Checkout", []string{"S4"}, []string{"Pay by card"}, []string{"P1"}
	p1 := crewPart()
	p1["tasks"] = []obj{ptask("T1", "Alpha", []string{"a.txt", "c.txt"}, ac("AC1", "grep -q alpha a.txt", 1)),
		ptask("T2", "More", []string{"d.txt", "e.txt"}, ac("AC2", "grep -q more d.txt", 2))}
	p2["tasks"] = []obj{ptask("T1", "Beta", []string{"b.txt", "f.txt"}, ac("AC1", "grep -q beta b.txt", 1)),
		ptask("T2", "Rest", []string{"g.txt", "h.txt"}, ac("AC2", "grep -q rest g.txt", 1))}
	intake := bareIntake(t, e, repo, p1, p2)
	designAndYes(t, e, intake)
	if r, _, err := e.Finish(ctx, FinishInput{Item: intake, Summary: "planned"}); err != nil || r.Status != StAnswered {
		t.Fatalf("%v %+v", err, r)
	}
	f := &conductFx{e: e, b: New(e.Home, ActorBuilder), repo: repo}
	if r := f.next(t, NextInput{}); r.Action != "ask" {
		t.Fatalf("the owner hears it first: %+v", r)
	}
	for i := range maxReinvokes + 1 { // and goes on here
		if r := f.next(t, NextInput{}); r.Action != "invoke" {
			t.Fatalf("start %d: %+v", i, r)
		}
	}
	r := f.next(t, NextInput{})
	if r.Action != "do" || r.Step != "P1 build T1" || !strings.Contains(r.Say, "new conversation") {
		t.Fatalf("the Lead takes over: %+v", r)
	}
	write(t, repo, "a.txt", "alpha\n")
	f.next(t, NextInput{Done: "T1"})
	write(t, repo, "d.txt", "more\n")
	if newConversation { // the App's server is the same one
		if _, err := e.Start(ctx, StartInput{Project: repo, Continue: true}); err != nil {
			t.Fatal(err)
		}
		if r = f.next(t, NextInput{Done: "T2"}); r.Action != "invoke" || r.Step != "P2 wave 1" {
			t.Fatalf("a new conversation can use the Builders: %+v", r)
		}
		return
	}
	if r = f.next(t, NextInput{Done: "T2"}); r.Action != "do" || r.Step != "P2 build T1" || !strings.Contains(r.Do, whyNotSeen) {
		t.Fatalf("P2 stays with the Lead in this conversation: %+v", r)
	}
}

// A 0.3.9 run stopped part-way has no recorded setting: its log says who was building.
func TestM310OlderPartKeepsWhoWasBuilding(t *testing.T) {
	t.Parallel()
	f := newConduct(t, partsCharter, false, twoParts()[:1])
	f.next(t, NextInput{})
	write(t, f.repo, roleFile, "name: ship-builder\n")
	withHandle(t, f.e, partItem(t, f, "P1"), func(h *handle) {
		h.st.PartBuilder = nil
		if b := h.whoBuilds(); b.Who != "lead" {
			t.Fatalf("the Lead held T1: %+v", b)
		}
	})
	g := newConduct(t, parallelCharter, true, twoParts()[:1])
	g.next(t, NextInput{})
	os.RemoveAll(filepath.Join(g.repo, ".agents"))
	withHandle(t, g.e, partItem(t, g, "P1"), func(h *handle) {
		h.st.PartBuilder = nil
		if b := h.whoBuilds(); b.Who != "builders" {
			t.Fatalf("a Builder is out: %+v", b)
		}
	})
}

func TestM310StatusSaysWhoBuilds(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	if s := RenderHandoff(stateOf(t, f.e, item), f.charterOf(t)); !strings.Contains(s, "Crew: wave 1 of 1 running") {
		t.Fatalf("status:\n%s", s)
	}
	f.goSolo(t, item)
	if s := RenderHandoff(stateOf(t, f.e, item), f.charterOf(t)); !strings.Contains(s, "Built by: the Lead (the owner switched this part to solo)") {
		t.Fatalf("status:\n%s", s)
	}
}

// SHIP died right after recording go-solo: the next ship_next saves and places the files.
func TestM310InterruptedGoSoloIsFinishedByShipNext(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	pk := reTk.FindString(r.Invoke[0].Message)
	f.b.BuilderPacket(ctx, pk)
	if _, err := f.b.BuilderWrite(ctx, pk, "a.txt", "half done\n"); err != nil {
		t.Fatal(err)
	}
	item := partItem(t, f, "P1")
	withHandle(t, f.e, item, func(h *handle) {
		if err := h.append("part_builder", "", PartBuilder{Who: byLead, Why: whySoloPart}); err != nil {
			t.Fatal(err)
		}
		if err := h.append("crew_solo", "", map[string]any{"reason": "x", "keeps": true}); err != nil {
			t.Fatal(err)
		}
	})
	r = f.next(t, NextInput{})
	if r.Action != "do" || read(t, f.repo, "a.txt") != "half done\n" || !strings.Contains(r.Say, "a.txt") {
		t.Fatalf("%+v", r)
	}
	if r = f.next(t, NextInput{}); strings.Contains(r.Say, "a.txt") {
		t.Fatalf("said once: %s", r.Say)
	}
	if _, err := os.Stat(filepath.Join(f.e.Home, "wt", mustPid(t, f.e, f.repo), item)); !os.IsNotExist(err) {
		t.Fatalf("worktree left: %v", err)
	}
}
