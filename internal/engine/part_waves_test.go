package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/record"
)

// With team.parallel auto, a wave with one task is the Lead's and a wave with
// two or more goes to Builders. The layout is recorded when the part starts.

func after(task obj, deps ...string) obj {
	task["depends_on"] = deps
	return task
}

// mixedPart has three waves: T1, then T2 with T3, then T4.
func mixedPart() []obj {
	return []obj{{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"},
		"accept": []string{"Items can be added", "Items can be listed"},
		"tasks": []obj{
			ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./check.sh a.txt alpha", 1)),
			after(ptask("T2", "Beta", []string{"b.txt"}, ac("AC2", "./check.sh b.txt beta", 1)), "T1"),
			after(ptask("T3", "Gamma", []string{"c.txt"}, ac("AC3", "./check.sh c.txt gamma", 2)), "T1"),
			after(ptask("T4", "Delta", []string{"d.txt"}, ac("AC4", "./check.sh d.txt delta", 2)), "T2", "T3"),
		}}}
}

// sixTasks is mixedPart with a second wide wave, T5 with T6, at the end.
func sixTasks() []obj {
	parts := mixedPart()
	parts[0]["tasks"] = append(parts[0]["tasks"].([]obj),
		after(ptask("T5", "Eps", []string{"e.txt"}, ac("AC5", "./check.sh e.txt eps", 2)), "T4"),
		after(ptask("T6", "Zeta", []string{"f.txt"}, ac("AC6", "./check.sh f.txt zeta", 2)), "T4"))
	return parts
}

func (f *conductFx) stats(t *testing.T) string {
	t.Helper()
	out, err := owner(f.e).SpecStats(ctx, f.repo, "docs/shop.md")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func has(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Fatalf("missing %q in:\n%s", w, text)
		}
	}
}

// dropEvents rewrites item's log without the events of one kind, as an older version left it.
func dropEvents(t *testing.T, f *conductFx, item, kind string) {
	t.Helper()
	p := filepath.Join(f.e.itemDir(mustPid(t, f.e, f.repo), item), "events.jsonl")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	seq, prev := 0, ""
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var ev record.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Kind == kind {
			continue
		}
		seq++
		ev.Seq, ev.Prev, ev.Hash = seq, prev, ""
		raw, _ := json.Marshal(&ev)
		sum := sha256.Sum256(raw)
		ev.Hash = hex.EncodeToString(sum[:])
		prev = ev.Hash
		raw, _ = json.Marshal(&ev)
		out.Write(append(raw, '\n'))
	}
	if err := os.WriteFile(p, []byte(out.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestM310AutoGivesOneTaskWavesToTheLead(t *testing.T) {
	t.Parallel()
	f := newConduct(t, autoCharter, true, twoParts())
	r := f.next(t, NextInput{})
	if r.Action != "do" || r.Step != "P1 build T1" || !strings.Contains(r.Do, "one task at a time") {
		t.Fatalf("a part of one-task waves is the Lead's: %+v", r)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	if r = f.next(t, NextInput{Done: "T1"}); r.Action != "do" || r.Step != "P2 build T1" {
		t.Fatalf("%+v", r)
	}
	write(t, f.repo, "b.txt", "beta\n")
	if r = f.next(t, NextInput{Done: "T1"}); r.Action != "done" || !strings.Contains(r.Report, "SPEC VERIFIED") {
		t.Fatalf("%+v", r)
	}
	out := f.stats(t)
	has(t, out, "wave 1: T1 by the Lead (one task at a time", "builders none")
}

func TestM310AutoMixedPartUsesBuildersForTheWideWaveOnly(t *testing.T) {
	t.Parallel()
	f := newConduct(t, autoCharter, true, mixedPart())
	head := gitOut(t, f.repo, "rev-parse", "HEAD")
	r := f.next(t, NextInput{})
	if r.Action != "do" || r.Step != "P1 build T1" {
		t.Fatalf("wave 1 is the Lead's: %+v", r)
	}
	item := partItem(t, f, "P1")
	if n := NextAction(stateOf(t, f.e, item), policyOf(t, f.repo), ""); !strings.Contains(n, "ship_next") {
		t.Fatalf("next action: %s", n)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	r = f.next(t, NextInput{Done: "T1"})
	if r.Action != "invoke" || len(r.Invoke) != 2 || r.Step != "P1 wave 2" {
		t.Fatalf("wave 2 has two tasks: %+v", r)
	}
	// The Builders start from the Lead's work.
	if got := read(t, stateOf(t, f.e, item).Crew.Latest("T2").Worktree, "a.txt"); got != "alpha\n" {
		t.Fatalf("T2's worktree lacks wave 1: %q", got)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
	f.build(t, r.Invoke[1], true, map[string]string{"c.txt": "gamma\n"})
	r = f.next(t, NextInput{})
	if r.Action != "do" || r.Step != "P1 build T4" {
		t.Fatalf("wave 3 is the Lead's: %+v", r)
	}
	if read(t, f.repo, "b.txt") != "beta\n" || read(t, f.repo, "c.txt") != "gamma\n" {
		t.Fatal("the Builders' work must be in the checkout before the Lead goes on")
	}
	st := stateOf(t, f.e, item)
	if n := NextAction(st, policyOf(t, f.repo), ""); !strings.Contains(n, "ship_next") {
		t.Fatalf("next action in wave 3: %s", n)
	}
	if b := crewBlock(st); strings.Contains(b, "Crew: done") || !strings.Contains(b, "T4 Delta: the Lead's") {
		t.Fatalf("handoff: %s", b)
	}
	if why := f.gate(t, item); why != "" {
		t.Fatalf("finish guard: %s", why)
	}
	write(t, f.repo, "d.txt", "delta\n")
	r = f.next(t, NextInput{Done: "T4"})
	if r.Action != "done" || !strings.Contains(r.Report, "SPEC VERIFIED") {
		t.Fatalf("%+v", r)
	}
	if n := gitOut(t, f.repo, "rev-list", "--count", head+"..ship/shop"); n != "1" {
		t.Fatalf("%s commits for one part", n)
	}
	if got := gitOut(t, f.repo, "ls-tree", "--name-only", "ship/shop", "a.txt", "b.txt", "c.txt", "d.txt"); strings.Count(got, ".txt") != 4 {
		t.Fatalf("committed: %s", got)
	}
	out := f.stats(t)
	has(t, out, "wave 1: T1 by the Lead (one task)", "wave 2: T2, T3 by Builders (2 tasks at once)", "wave 3: T4 by the Lead (one task)", "ship-builder 2")
}

// SHIP killed while it starts a later Builder wave: the next call starts it again from the
// checkout as it is then.
func TestM310InterruptedStartOfALaterWave(t *testing.T) {
	t.Parallel()
	f := newConduct(t, autoCharter, true, sixTasks())
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	r := f.next(t, NextInput{Done: "T1"})
	f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
	f.build(t, r.Invoke[1], true, map[string]string{"c.txt": "gamma\n"})
	f.next(t, NextInput{})
	write(t, f.repo, "d.txt", "delta\n")
	f.next(t, NextInput{Done: "T4"})
	p := filepath.Join(f.e.itemDir(mustPid(t, f.e, f.repo), partItem(t, f, "P1")), "events.jsonl")
	log := read(t, filepath.Dir(p), "events.jsonl")
	cut := strings.LastIndex(log[:strings.LastIndex(log, `"kind":"wave_started"`)], "\n") + 1
	if err := os.WriteFile(p, []byte(log[:cut]), 0o600); err != nil {
		t.Fatal(err)
	}
	write(t, f.repo, "d.txt", "delta, and more\n")
	r = f.next(t, NextInput{})
	if r.Action != "invoke" || r.Step != "P1 wave 4" || len(r.Invoke) != 2 {
		t.Fatalf("%+v", r)
	}
	if got := read(t, stateOf(t, f.e, partItem(t, f, "P1")).Crew.Latest("T5").Worktree, "d.txt"); got != "delta, and more\n" {
		t.Fatalf("T5 starts from an old copy: %q", got)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"e.txt": "eps\n"})
	f.build(t, r.Invoke[1], true, map[string]string{"f.txt": "zeta\n"})
	if r = f.next(t, NextInput{}); r.Action != "done" || !strings.Contains(r.Report, "SPEC VERIFIED") {
		t.Fatalf("%+v", r)
	}
}

// Two wide waves with a Lead wave between them: each starts from what is in the checkout.
func TestM310TwoWideWavesAroundALeadWave(t *testing.T) {
	t.Parallel()
	f := newConduct(t, autoCharter, true, sixTasks())
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	r := f.next(t, NextInput{Done: "T1"})
	f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
	f.build(t, r.Invoke[1], true, map[string]string{"c.txt": "gamma\n"})
	item := partItem(t, f, "P1")
	first := ""
	if r = f.next(t, NextInput{}); r.Step != "P1 build T4" {
		t.Fatalf("%+v", r)
	}
	first = stateOf(t, f.e, item).Crew.Head()
	write(t, f.repo, "d.txt", "delta\n")
	r = f.next(t, NextInput{Done: "T4"})
	if r.Action != "invoke" || len(r.Invoke) != 2 || r.Step != "P1 wave 4" {
		t.Fatalf("%+v", r)
	}
	wt := stateOf(t, f.e, item).Crew.Latest("T5").Worktree
	for name, want := range map[string]string{"a.txt": "alpha\n", "c.txt": "gamma\n", "d.txt": "delta\n"} {
		if got := read(t, wt, name); got != want {
			t.Fatalf("T5's %s: %q", name, got)
		}
	}
	// Going solo here keeps what is merged and asks only for what is open.
	f.build(t, r.Invoke[0], true, map[string]string{"e.txt": "eps\n"})
	f.build(t, r.Invoke[1], true, map[string]string{"f.txt": "zeta\n"})
	if r = f.next(t, NextInput{}); r.Action != "done" || !strings.Contains(r.Report, "SPEC VERIFIED") {
		t.Fatalf("%+v", r)
	}
	if read(t, f.repo, "e.txt") != "eps\n" || read(t, f.repo, "f.txt") != "zeta\n" {
		t.Fatal("wave 4 didn't reach the checkout")
	}
	if got := gitOut(t, f.repo, "cat-file", "-t", first); got != "commit" {
		t.Fatalf("wave 2's integration: %s", got)
	}
}

func TestM310MixedPartGoSoloMidWave(t *testing.T) {
	t.Parallel()
	f := newConduct(t, autoCharter, true, mixedPart())
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	r := f.next(t, NextInput{Done: "T1"})
	f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
	pk := reTk.FindString(r.Invoke[1].Message)
	f.b.BuilderPacket(ctx, pk)
	if _, err := f.b.BuilderWrite(ctx, pk, "c.txt", "gam\n"); err != nil {
		t.Fatal(err)
	}
	item := partItem(t, f, "P1")
	f.goSolo(t, item)
	var steps []string
	for _, w := range []struct{ task, file, text string }{{"T2", "b.txt", "beta\n"}, {"T3", "c.txt", "gamma\n"}, {"T4", "d.txt", "delta\n"}} {
		r = f.next(t, NextInput{})
		steps = append(steps, r.Step)
		if r.Action != "do" || r.Step != "P1 build "+w.task || len(r.Invoke) != 0 {
			t.Fatalf("%v: %+v", steps, r)
		}
		write(t, f.repo, w.file, w.text)
		r = f.next(t, NextInput{Done: w.task})
	}
	if r.Action != "done" || !strings.Contains(r.Report, "SPEC VERIFIED") {
		t.Fatalf("%+v", r)
	}
	has(t, f.stats(t), "wave 1: T1 by the Lead (one task)", "wave 2: T2, T3 started by Builders, finished by the Lead (the owner switched this part to solo)", "wave 3: T4 by the Lead")
}

// A failed finish in a mixed part goes to a Builder, also for a task the Lead built.
func TestM310MixedPartFinishFix(t *testing.T) {
	t.Parallel()
	f := newConduct(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[{"name":"lint","command":"./lint.sh"}]}`, true, mixedPart())
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	r := f.next(t, NextInput{Done: "T1"})
	f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
	f.build(t, r.Invoke[1], true, map[string]string{"c.txt": "gamma\n"})
	f.next(t, NextInput{})
	write(t, f.repo, "d.txt", "delta\n")
	r = f.next(t, NextInput{Done: "T4"})
	if r.Action != "invoke" || r.Step != "P1 finish fix" || len(r.Invoke) != 1 || !strings.Contains(r.Invoke[0].Message, "task T1") {
		t.Fatalf("lint names a.txt, T1's file: %+v", r)
	}
	f.build(t, r.Invoke[0], false, map[string]string{"a.txt": "alpha fixed\n"})
	if r = f.next(t, NextInput{}); r.Action != "done" || read(t, f.repo, "a.txt") != "alpha fixed\n" {
		t.Fatalf("%+v", r)
	}
}

func TestM310LayoutIsFixedWhenThePartStarts(t *testing.T) {
	t.Parallel()
	f := newConduct(t, autoCharter, true, mixedPart())
	f.next(t, NextInput{})
	write(t, f.repo, ".ship/charter.json", parallelCharter)
	write(t, f.repo, "a.txt", "alpha\n")
	for range 2 {
		if r := f.next(t, NextInput{}); r.Action != "do" || r.Step != "P1 build T1" {
			t.Fatalf("the charter changed the running part: %+v", r)
		}
	}
	os.RemoveAll(filepath.Join(f.repo, ".agents"))
	if r := f.next(t, NextInput{Done: "T1"}); r.Action != "invoke" || len(r.Invoke) != 2 {
		t.Fatalf("wave 2 stays the Builders': %+v", r)
	}
}

func TestM310ParallelOnAndOff(t *testing.T) {
	t.Parallel()
	on := newConduct(t, parallelCharter, true, mixedPart())
	if r := on.next(t, NextInput{}); r.Action != "invoke" || len(r.Invoke) != 1 {
		t.Fatalf("on always uses Builders: %+v", r)
	}
	has(t, on.stats(t), "wave 1: T1 by Builders (team.parallel is on)")
	off := newConduct(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"off"}}`, true, mixedPart())
	if r := off.next(t, NextInput{}); r.Action != "do" || !strings.Contains(r.Do, "team.parallel is off") {
		t.Fatalf("off never does: %+v", r)
	}
	has(t, off.stats(t), "T1 by the Lead (team.parallel is off)")
}

func TestM310LeadCannotReportABuildersTask(t *testing.T) {
	t.Parallel()
	f := newConduct(t, autoCharter, true, mixedPart())
	f.next(t, NextInput{})
	if _, err := f.e.Next(ctx, NextInput{Project: f.repo, Done: "T2"}); err == nil || !strings.Contains(err.Error(), "Builder") {
		t.Fatalf("T2 isn't the Lead's: %v", err)
	}
}

// A part 0.3.9 left with a Builder out has no recorded layout: its Builders finish it.
func TestM310PartStartedWithoutALayoutKeepsItsBuilders(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, mixedPart())
	r := f.next(t, NextInput{})
	dropEvents(t, f, partItem(t, f, "P1"), "part_builder")
	write(t, f.repo, ".ship/charter.json", autoCharter)
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	if r = f.next(t, NextInput{}); r.Action != "invoke" || len(r.Invoke) != 2 {
		t.Fatalf("wave 2: %+v", r)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
	f.build(t, r.Invoke[1], true, map[string]string{"c.txt": "gamma\n"})
	if r = f.next(t, NextInput{}); r.Action != "invoke" || r.Step != "P1 wave 3" {
		t.Fatalf("wave 3: %+v", r)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"d.txt": "delta\n"})
	write(t, f.repo, ".ship/charter.json", parallelCharter)
	if r = f.next(t, NextInput{}); r.Action != "done" {
		t.Fatalf("%+v", r)
	}
	has(t, f.stats(t), "wave 1: T1 by Builders", "wave 3: T4 by Builders")
}

// The solo note in the figures covers one part's go-solo too, not only the whole run's.
func TestM310StatsShowAPartsGoSolo(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	f.next(t, NextInput{})
	f.goSolo(t, partItem(t, f, "P1"))
	has(t, f.stats(t), "owner switched to solo", "started by Builders")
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
	if r = f.next(t, NextInput{Done: "T4"}); r.Action != "do" || r.Step != "P2 build T1" || strings.Contains(r.Do, "checks fail") {
		t.Fatalf("%+v", r)
	}

	g := newConduct(t, autoCharter, false, twoParts())
	g.next(t, NextInput{})
	write(t, g.repo, "a.txt", "alpha\n")
	if r = g.next(t, NextInput{Done: "T1"}); r.Step != "P2 build T1" || strings.Contains(r.Do, "checks fail") {
		t.Fatalf("P2's T1 is judged before it was handed out: %+v", r)
	}
}
