package engine

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/policy"
)

// M3 Day 6: ship_wave with fake Builders, which call the builder engine the way a
// ship-builder subagent calls its server.

var reInvoke = regexp.MustCompile(`- (\w+): "SHIP task packet (tk_[0-9A-Z]{20}) for task`)

func invoked(t *testing.T, txt string) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, x := range reInvoke.FindAllStringSubmatch(txt, -1) {
		m[x[1]] = x[2]
	}
	if len(m) == 0 {
		t.Fatalf("no Builder messages in:\n%s", txt)
	}
	return m
}

// crewRepoWithRole is crewRepo opted in to crews: the Builder role is committed.
func crewRepoWithRole(t *testing.T) string {
	t.Helper()
	d := crewRepo(t)
	write(t, d, ".agents/agents/ship-builder.md", "name: ship-builder\n")
	sh(t, d, "git add -A && git commit -qm role")
	return d
}

type crewFixture struct {
	e, b       *Engine
	item, repo string
}

func newCrew(t *testing.T, repo string, crit []Criterion, tasks []Task) *crewFixture {
	t.Helper()
	home := t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "build", "standard")
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crit, Tasks: tasks})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Crew: available.") {
		t.Fatalf("record:\n%s", out)
	}
	return &crewFixture{e: e, b: New(home, ActorBuilder), item: item, repo: repo}
}

func (f *crewFixture) wave(t *testing.T, in WaveInput) string {
	t.Helper()
	in.Item = f.item
	out, err := f.e.Wave(ctx, in)
	if err != nil {
		t.Fatalf("ship_wave %+v: %v", in, err)
	}
	return out
}

// build is a fake Builder: claim, RED (first attempts), write, GREEN, report.
func (f *crewFixture) build(t *testing.T, packet string, red bool, files map[string]string) {
	t.Helper()
	if _, err := f.b.BuilderPacket(ctx, packet); err != nil {
		t.Fatal(err)
	}
	if red {
		if out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: packet, Criterion: "all", Purpose: "red"}); err != nil || !strings.Contains(out, "valid RED") {
			t.Fatalf("red: %v %s", err, out)
		}
	}
	for p, c := range files {
		if _, err := f.b.BuilderWrite(ctx, packet, p, c); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: packet, Criterion: "all"}); err != nil || !strings.Contains(out, "GREEN") {
		t.Fatalf("green: %v %s", err, out)
	}
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: packet, Summary: "done"}); err != nil {
		t.Fatal(err)
	}
}

func (f *crewFixture) state(t *testing.T) *State {
	t.Helper()
	h, err := f.e.open(f.item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	return h.st
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The example plan runs to an applied integration: an early call changes nothing and
// reports states; the owner's unrelated edit during the wave survives.
func TestWaveRunsCrewToApply(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	if n := NextAction(f.state(t), policyOf(t, f.repo), ""); !strings.Contains(n, "start the crew: ship_wave(item="+f.item) {
		t.Fatalf("next before the crew: %s", n)
	}
	out := f.wave(t, WaveInput{})
	pk := invoked(t, out)
	if len(pk) != 2 || !strings.Contains(out, "Wave 1 of 1 started: 2 Builder(s)") || !strings.Contains(out, "NO TOOLS") {
		t.Fatalf("start:\n%s", out)
	}
	if _, err := os.Stat(taskWorktree(f.repo, f.item, "t1")); err != nil {
		t.Fatal("no worktree for t1")
	}
	if n := NextAction(f.state(t), policyOf(t, f.repo), ""); !strings.Contains(n, "The crew is working") {
		t.Fatalf("next: %s", n)
	}
	// An early call: states, a poll, nothing else.
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.b.BuilderPacket(ctx, pk["t2"])
	before := len(f.state(t).Crew.Attempts)
	out = f.wave(t, WaveInput{})
	if !strings.Contains(out, "Wave 1 is still running") || !strings.Contains(out, "- t1: reported") || !strings.Contains(out, "- t2: running: 0 write(s)") {
		t.Fatalf("early call:\n%s", out)
	}
	if st := f.state(t); st.Crew.Polls != 1 || len(st.Crew.Attempts) != before || st.Crew.Waves[0].Integrated != nil {
		t.Fatalf("early call changed the crew: %+v", st.Crew)
	}
	write(t, f.repo, "README.md", "the owner's note\n") // an unrelated edit during the wave
	f.build(t, pk["t2"], true, map[string]string{"b.txt": "beta\n", "d.txt": "delta\n"})
	out = f.wave(t, WaveInput{})
	for _, want := range []string{"Wave 1 integrated at", "t1, t2 merged", "AC1 pass", "AC2 pass", "Applied the crew's work to your checkout", "a.txt", "Your other changes are kept: README.md", "ship_run(criterion=all"} {
		if !strings.Contains(out, want) {
			t.Fatalf("integrate lacks %q:\n%s", want, out)
		}
	}
	if read(t, f.repo, "a.txt") != "alpha\n" || read(t, f.repo, "b.txt") != "beta\n" || read(t, f.repo, "d.txt") != "delta\n" || read(t, f.repo, "README.md") != "the owner's note\n" {
		t.Fatal("checkout doesn't hold the merged work and the owner's edit")
	}
	if staged := sh2(t, f.repo, "git diff --cached --name-only"); staged != "" {
		t.Fatalf("apply staged %q", staged)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".ship", "wt")); !os.IsNotExist(err) {
		t.Fatal("worktrees left after apply")
	}
	if b := sh2(t, f.repo, "git branch --list 'ship/*'"); !strings.Contains(b, "ship/"+f.item+"/integration") {
		t.Fatalf("branches must stay until ship clean: %q", b)
	}
	st := f.state(t)
	if st.Crew.Apply == nil || !st.Crew.Apply.Applied {
		t.Fatal("apply not recorded")
	}
	// Builder REDs are the criteria's REDs; the next step proves the checkout.
	if n := NextAction(st, policyOf(t, f.repo), ""); !strings.Contains(n, "prove it there with ship_run(criterion=all") {
		t.Fatalf("next after apply: %s", n)
	}
	if out := f.wave(t, WaveInput{}); !strings.Contains(out, "The crew is done") {
		t.Fatalf("after done: %s", out)
	}
}

// A seeded conflict (the write-set validation bypassed by amending a branch) aborts
// cleanly, retries the later task once from the merged code, and a second conflict
// raises an owner decision without another attempt.
func TestWaveConflictRetriesOnce(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.wave(t, WaveInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, pk["t2"], true, map[string]string{"b.txt": "beta\n", "d.txt": "x\n"})
	seed := func() {
		wt := taskWorktree(f.repo, f.item, "t2")
		os.WriteFile(filepath.Join(wt, "a.txt"), []byte("zzz\n"), 0o644)
		sh(t, wt, "git -c user.name=x -c user.email=x@x commit -qam seed")
	}
	seed()
	out := f.wave(t, WaveInput{})
	if !strings.Contains(out, "t2 conflicted in a.txt: an automatic retry") || !strings.Contains(out, "merged t1") {
		t.Fatalf("conflict:\n%s", out)
	}
	mpath := mergeWorktree(f.repo, f.item)
	if _, err := os.Stat(filepath.Join(mpath, ".git")); err != nil {
		t.Fatal("merge worktree missing")
	}
	if s := sh2(t, mpath, "git status --porcelain; ls $(git rev-parse --git-dir)/MERGE_HEAD 2>/dev/null || true"); s != "" {
		t.Fatalf("merge not aborted cleanly: %q", s)
	}
	pk2 := invoked(t, out)
	f.build(t, pk2["t2"], false, map[string]string{"b.txt": "beta\n"})
	// Attempt 2 starts from the merged code, so a second conflict needs the merged code
	// to move too.
	seed()
	os.WriteFile(filepath.Join(mpath, "a.txt"), []byte("yyy\n"), 0o644)
	sh(t, mpath, "git -c user.name=x -c user.email=x@x commit -qam moved")
	out = f.wave(t, WaveInput{})
	if !strings.Contains(out, "t2 conflicts again in a.txt") || !strings.Contains(out, "ship decide "+f.item+" retry-task TASK") {
		t.Fatalf("second conflict:\n%s", out)
	}
	if all, _ := f.state(t).Crew.AttemptsOf("t2"); all != 2 {
		t.Fatalf("t2 attempts %d, want 2", all)
	}
	if read(t, f.repo, "a.txt") != "old\n" {
		t.Fatal("a conflict touched the checkout")
	}
}

// Each task passes alone; merged, t2's check fails. Integration catches it and gives
// t2 exactly one fix attempt from the merged code, whose packet carries the failure.
func TestWaveIntegrationFailureGetsOneFix(t *testing.T) {
	repo := crewRepoWithRole(t)
	write(t, repo, "pair.sh", "#!/bin/sh\n# AC2: b.txt says beta, and if a.txt says alpha it must say beta-with-alpha\nok=0\nif grep -q beta b.txt; then ok=1; fi\nif grep -q alpha a.txt && ! grep -q beta-with-alpha b.txt; then ok=0; fi\nif [ $ok = 1 ]; then printf 'ok 1 - pair\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0; fi\nprintf 'not ok 1 - pair\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n'; exit 1\n")
	os.Chmod(filepath.Join(repo, "pair.sh"), 0o755)
	sh(t, repo, "git add -A && git commit -qm pair")
	crit := crewCriteria()
	crit[1].Check = "./pair.sh"
	f := newCrew(t, repo, crit, crewTasks())
	pk := invoked(t, f.wave(t, WaveInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, pk["t2"], true, map[string]string{"b.txt": "beta\n"})
	out := f.wave(t, WaveInput{})
	if !strings.Contains(out, "checks fail on the merged code") || !strings.Contains(out, "AC2 fail") || !strings.Contains(out, "t2 gets one fix attempt") {
		t.Fatalf("integration failure:\n%s", out)
	}
	pk2 := invoked(t, out)
	txt, err := f.b.BuilderPacket(ctx, pk2["t2"])
	if err != nil || !strings.Contains(txt, "## Why this attempt") || !strings.Contains(txt, "not ok 1 - pair") {
		t.Fatalf("fix packet: %v\n%s", err, txt)
	}
	if read(t, taskWorktree(f.repo, f.item, "t2"), "a.txt") != "alpha\n" {
		t.Fatal("the fix attempt doesn't start from the merged code")
	}
	f.build(t, pk2["t2"], false, map[string]string{"b.txt": "beta-with-alpha\n"})
	out = f.wave(t, WaveInput{})
	if !strings.Contains(out, "Wave 1 integrated") || !strings.Contains(out, "Applied the crew's work") || read(t, f.repo, "b.txt") != "beta-with-alpha\n" {
		t.Fatalf("after fix:\n%s", out)
	}
	if n := f.state(t).Crew.attemptsFor("t2", "fix"); n != 1 {
		t.Fatalf("fix attempts %d", n)
	}
}

// retry replaces a stalled attempt once; the old packet is dead; a second retry needs
// the owner's grant; a reported task can't be retried.
func TestWaveRetry(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.wave(t, WaveInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.b.BuilderPacket(ctx, pk["t2"])
	if _, err := f.e.Wave(ctx, WaveInput{Item: f.item, Retry: "t1"}); err == nil || !strings.Contains(err.Error(), "already reported") {
		t.Fatalf("retry of a reported task: %v", err)
	}
	f.e.Now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	if out := f.wave(t, WaveInput{}); !strings.Contains(out, "- t2: stalled: no SHIP call for 11 min") {
		t.Fatalf("stall:\n%s", out)
	}
	f.e.Now = time.Now
	out := f.wave(t, WaveInput{Retry: "t2", Reason: "it went quiet"})
	pk2 := invoked(t, out)
	if !strings.Contains(out, "Retry of t2 started (attempt 2") || pk2["t2"] == pk["t2"] {
		t.Fatalf("retry:\n%s", out)
	}
	if _, err := f.b.BuilderWrite(ctx, pk["t2"], "b.txt", "x"); err == nil || !strings.Contains(err.Error(), "superseded") {
		t.Fatalf("old packet still writes: %v", err)
	}
	txt, _ := f.b.BuilderPacket(ctx, pk2["t2"])
	if !strings.Contains(txt, "The Lead says: it went quiet") {
		t.Fatalf("retry packet:\n%s", txt)
	}
	if _, err := f.e.Wave(ctx, WaveInput{Item: f.item, Retry: "t2"}); err == nil || !strings.Contains(err.Error(), "ship decide "+f.item+" retry-task t2") {
		t.Fatalf("second retry: %v", err)
	}
	h, _ := f.e.open(f.item, true, false)
	h.append("crew_grant", "", map[string]string{"task": "t2"})
	if _, err := f.e.Wave(ctx, WaveInput{Item: f.item, Retry: "t2"}); err != nil {
		t.Fatalf("granted retry: %v", err)
	}
}

// solo stops the crew: worktrees go, unreported attempts die, a Builder's RED counts.
func TestWaveSolo(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.wave(t, WaveInput{}))
	f.b.BuilderPacket(ctx, pk["t1"])
	f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk["t1"], Criterion: "AC1", Purpose: "red"})
	out := f.wave(t, WaveInput{Solo: true, Reason: "the Builder couldn't start"})
	if !strings.Contains(out, "The crew stopped (the Builder couldn't start)") || !strings.Contains(out, "t1 Alpha, t2 Beta") {
		t.Fatalf("solo:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".ship", "wt")); !os.IsNotExist(err) {
		t.Fatal("worktrees left after solo")
	}
	if _, err := f.b.BuilderWrite(ctx, pk["t1"], "a.txt", "x"); err == nil {
		t.Fatal("a Builder still writes after solo")
	}
	n := NextAction(f.state(t), policyOf(t, f.repo), "")
	if strings.Contains(n, "failing test for AC1") || !strings.Contains(n, "RED checkpoint for AC1 is in place") {
		t.Fatalf("next after solo (AC1's RED carries over, AC2 needs one): %s", n)
	}
	if _, err := f.e.Wave(ctx, WaveInput{Item: f.item}); err == nil || !strings.Contains(err.Error(), "the crew stopped") {
		t.Fatalf("wave after solo: %v", err)
	}
}

// An edit to a crew file in the checkout during the wave holds the apply: nothing is
// touched and the branch is named.
func TestWaveApplyHeldOnOverlap(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.wave(t, WaveInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, pk["t2"], true, map[string]string{"b.txt": "beta\n"})
	write(t, f.repo, "a.txt", "mine\n")
	out := f.wave(t, WaveInput{})
	if !strings.Contains(out, "held on branch ship/"+f.item+"/integration") || !strings.Contains(out, "(a.txt)") || !strings.Contains(out, "apply-integration") {
		t.Fatalf("held:\n%s", out)
	}
	if read(t, f.repo, "a.txt") != "mine\n" || read(t, f.repo, "b.txt") != "old\n" {
		t.Fatal("a held apply touched the checkout")
	}
	if n := NextAction(f.state(t), policyOf(t, f.repo), ""); !strings.Contains(n, "held on branch") {
		t.Fatalf("next: %s", n)
	}
}

// A criterion no task owns is proven at integration, so its RED comes first, in the
// checkout, before wave 1.
func TestWaveIntegrationCriterionNeedsRedFirst(t *testing.T) {
	crit := append(crewCriteria(), Criterion{ID: "AC3", Expect: "c.txt says gamma", Check: "./check.sh c.txt gamma", ExpectRed: true})
	f := newCrew(t, crewRepoWithRole(t), crit, crewTasks())
	if n := NextAction(f.state(t), policyOf(t, f.repo), ""); !strings.Contains(n, "Before the crew starts, write the failing test for AC3") {
		t.Fatalf("next: %s", n)
	}
	if _, err := f.e.Wave(ctx, WaveInput{Item: f.item}); err == nil || !strings.Contains(err.Error(), "AC3 belongs to no task") {
		t.Fatalf("wave before AC3's RED: %v", err)
	}
	if st := f.state(t); st.Crew != nil {
		t.Fatal("a refused start recorded crew events")
	}
}

func policyOf(t *testing.T, root string) policy.Charter {
	t.Helper()
	c, _, err := policy.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
