package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/policy"
)

// The crew mechanics (merge, apply, retries, deadlines) driven by ship_next with fake
// Builders, which call the builder engine the way a ship-builder subagent calls its server.

var reInvoke = regexp.MustCompile(`^SHIP task packet (tk_[0-9A-Z]{20}) for task (\w+) `)

// invoked maps each task of an invoke result to its packet.
func invoked(t *testing.T, r NextResult) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, inv := range r.Invoke {
		x := reInvoke.FindStringSubmatch(inv.Message)
		if x == nil {
			t.Fatalf("message %q", inv.Message)
		}
		m[x[2]] = x[1]
	}
	if r.Action != "invoke" || len(m) == 0 {
		t.Fatalf("no Builder messages in %+v", r)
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

// crewFixture is a spec with one part whose tasks Builders do, driven by ship_next.
type crewFixture struct {
	e, b       *Engine
	item, repo string
}

func newCrew(t *testing.T, repo string, crit []Criterion, tasks []Task) *crewFixture {
	t.Helper()
	return newCrewRisk(t, repo, "", crit, tasks)
}

// newCrewRisk plans the tasks as part P1 of a spec and starts the part. The repository's
// charter is kept; only what it leaves open is set, so every wave goes to Builders.
func newCrewRisk(t *testing.T, repo, risk string, crit []Criterion, tasks []Task) *crewFixture {
	t.Helper()
	charter := map[string]any{"schema": "ship.charter/1", "preset": "none", "done_checks": []any{}, "team": map[string]any{"parallel": "on"}}
	if b, err := os.ReadFile(filepath.Join(repo, ".ship/charter.json")); err == nil {
		if err := json.Unmarshal(b, &charter); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := json.Marshal(charter)
	write(t, repo, ".ship/charter.json", string(b))
	write(t, repo, "docs/shop.md", strings.Replace(shopSpec, " TBD: max items.", "", 1))
	sh(t, repo, "git add -A && git commit -qm spec")

	var accept []string
	covers := map[string]int{}
	for i, c := range crit {
		accept = append(accept, c.Expect)
		covers[c.ID] = i + 1
	}
	var pts []obj
	for _, tk := range tasks {
		var cs []obj
		for _, c := range crit {
			for _, id := range tk.Criteria {
				if id == c.ID {
					cs = append(cs, obj{"id": c.ID, "expect": c.Expect, "check": c.Check, "covers": []int{covers[c.ID]}})
				}
			}
		}
		pt := ptask(tk.ID, tk.Title, tk.Writes, cs...)
		if len(tk.DependsOn) > 0 {
			pt["depends_on"] = tk.DependsOn
		}
		if len(tk.Pre) > 0 {
			pt["pre"] = tk.Pre
		}
		pts = append(pts, pt)
	}
	part := obj{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": accept, "tasks": pts}
	if risk != "" {
		part["risk"] = risk
	}
	home := t.TempDir()
	e := newEngine(t, home)
	quickNext(e)
	plannedWith(t, e, repo, []obj{part}, nil, nil)
	item, briefing := startPartItem(t, e, repo)
	if !strings.Contains(briefing, "Crew: available.") || strings.Contains(briefing, briefTitle) {
		t.Fatalf("no crew, or the Builders' brief went to the Lead:\n%s", briefing)
	}
	return &crewFixture{e: e, b: New(home, ActorBuilder), item: item, repo: repo}
}

func (f *crewFixture) next(t *testing.T, in NextInput) NextResult {
	t.Helper()
	return (&conductFx{e: f.e, b: f.b, repo: f.repo}).next(t, in)
}

// build is a fake Builder: claim, RED (first attempts), write, GREEN, report.
func (f *crewFixture) build(t *testing.T, packet string, red bool, files map[string]string) {
	t.Helper()
	(&conductFx{e: f.e, b: f.b, repo: f.repo}).build(t, Invocation{Agent: agentBuilder, Message: packet}, red, files)
}

func (f *crewFixture) state(t *testing.T) *State {
	t.Helper()
	return stateOf(t, f.e, f.item)
}

// done takes the ship_next result that closes the part.
func (f *crewFixture) done(t *testing.T, r NextResult) *State {
	t.Helper()
	st := f.state(t)
	if r.Action != "done" || !finished(st) {
		t.Fatalf("the part isn't finished (%s): %+v", st.Status, r)
	}
	return st
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Two tasks run to an applied integration: an early call changes nothing; the owner's
// unrelated edit during the wave survives; nothing is staged.
func TestCrewRunsToApply(t *testing.T) {
	t.Parallel()
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	if n := NextAction(f.state(t), policyOf(t, f.repo), ""); !strings.Contains(n, "Call ship_next(project)") {
		t.Fatalf("next before the crew: %s", n)
	}
	pk := invoked(t, f.next(t, NextInput{}))
	if st := f.state(t); len(pk) != 2 || len(st.Crew.Waves) != 1 || len(st.Crew.wavePlan()) != 1 {
		t.Fatalf("start: %v %+v", pk, st.Crew)
	}
	if _, err := os.Stat(TW(f.e, f.repo, f.item, "t1")); err != nil {
		t.Fatal("no worktree for t1")
	}
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.b.BuilderPacket(ctx, pk["t2"])
	before := len(f.state(t).Crew.Attempts)
	if r := f.next(t, NextInput{WaitS: 1}); r.Action != "wait" {
		t.Fatalf("early call: %+v", r)
	}
	if st := f.state(t); len(st.Crew.Attempts) != before || st.Crew.Waves[0].Integrated != nil {
		t.Fatalf("an early call changed the crew: %+v", st.Crew)
	}
	write(t, f.repo, "README.md", "the owner's note\n") // an unrelated edit during the wave
	f.build(t, pk["t2"], true, map[string]string{"b.txt": "beta\n", "d.txt": "delta\n"})
	st := f.done(t, f.next(t, NextInput{}))
	in := st.Crew.Waves[0].Integrated
	if in == nil || strings.Join(in.Merged, ",") != "t1,t2" || len(in.Checks) != 2 || !strings.HasPrefix(in.Checks[0], "AC1 pass") || !strings.HasPrefix(in.Checks[1], "AC2 pass") {
		t.Fatalf("integration: %+v", in)
	}
	if ap := st.Crew.Apply; ap == nil || !ap.Applied || strings.Join(ap.Files, ",") != "a.txt,b.txt,d.txt" {
		t.Fatalf("apply: %+v", ap)
	}
	f.hasFiles(t, map[string]string{"a.txt": "alpha\n", "b.txt": "beta\n", "d.txt": "delta\n", "README.md": "the owner's note\n"})
	if staged := sh2(t, f.repo, "git diff --cached --name-only"); staged != "" {
		t.Fatalf("apply staged %q", staged)
	}
	if _, err := os.Stat(filepath.Join(f.e.Home, "wt")); err == nil {
		if ents, _ := os.ReadDir(filepath.Join(f.e.Home, "wt")); len(ents) > 0 {
			t.Fatal("worktrees left after apply")
		}
	}
}

// seedConflict commits an edit of t1's file on t2's branch, past the write-set check.
func (f *crewFixture) seedConflict(t *testing.T) {
	t.Helper()
	wt := TW(f.e, f.repo, f.item, "t2")
	write(t, wt, "a.txt", "zzz\n")
	sh(t, wt, "git -c user.name=x -c user.email=x@x commit -qam seed")
}

// A conflict aborts cleanly, retries the later task once from the merged code, and a
// second conflict raises an owner decision without another attempt.
func TestCrewConflictRetriesOnce(t *testing.T) {
	t.Parallel()
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.next(t, NextInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, pk["t2"], true, map[string]string{"b.txt": "beta\n", "d.txt": "x\n"})
	f.seedConflict(t)
	pk2 := invoked(t, f.next(t, NextInput{}))
	if len(pk2) != 1 || pk2["t2"] == "" || pk2["t2"] == pk["t2"] {
		t.Fatalf("only t2 is started again: %v", pk2)
	}
	if a := f.state(t).Crew.Current("t2"); a.Reason != "conflict" || a.Attempt != 2 {
		t.Fatalf("attempt: %+v", a)
	}
	mpath := MW(f.e, f.repo, f.item)
	if _, err := os.Stat(filepath.Join(mpath, ".git")); err != nil {
		t.Fatal("merge worktree missing")
	}
	if s := sh2(t, mpath, "git status --porcelain; ls $(git rev-parse --git-dir)/MERGE_HEAD 2>/dev/null || true"); s != "" {
		t.Fatalf("merge not aborted cleanly: %q", s)
	}
	txt, err := f.b.BuilderPacket(ctx, pk2["t2"])
	if err != nil || !strings.Contains(txt, "conflicted with the other tasks' merged work in a.txt") {
		t.Fatalf("conflict packet: %v\n%s", err, txt)
	}
	f.build(t, pk2["t2"], false, map[string]string{"b.txt": "beta\n"})
	// Attempt 2 starts from the merged code, so a second conflict needs the merged code
	// to move too.
	f.seedConflict(t)
	write(t, mpath, "a.txt", "yyy\n")
	sh(t, mpath, "git -c user.name=x -c user.email=x@x commit -qam moved")
	r := f.next(t, NextInput{})
	if r.Action != "ask" || !strings.Contains(r.Ask, "t2 conflicts again in a.txt") || !strings.Contains(r.Ask, "item="+f.item+`, kind=decision, source=user_chat, ref="retry t2"`) {
		t.Fatalf("second conflict: %+v", r)
	}
	if all, _ := f.state(t).Crew.AttemptsOf("t2"); all != 2 {
		t.Fatalf("t2 attempts %d, want 2", all)
	}
	if read(t, f.repo, "a.txt") != "old\n" {
		t.Fatal("a conflict touched the checkout")
	}
}

// Each task passes alone; merged, t2's check fails. Integration catches it and gives t2
// exactly one fix attempt from the merged code, whose packet carries the failure.
func TestCrewIntegrationFailureGetsOneFix(t *testing.T) {
	t.Parallel()
	repo := crewRepoWithRole(t)
	write(t, repo, "pair.sh", "#!/bin/sh\n# AC2: b.txt says beta, and if a.txt says alpha it must say beta-with-alpha\nok=0\nif grep -q beta b.txt; then ok=1; fi\nif grep -q alpha a.txt && ! grep -q beta-with-alpha b.txt; then ok=0; fi\nif [ $ok = 1 ]; then printf 'ok 1 - pair\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0; fi\nprintf 'not ok 1 - pair\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n'; exit 1\n")
	os.Chmod(filepath.Join(repo, "pair.sh"), 0o755)
	crit := crewCriteria()
	crit[1].Check = "./pair.sh"
	f := newCrew(t, repo, crit, crewTasks())
	pk := invoked(t, f.next(t, NextInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, pk["t2"], true, map[string]string{"b.txt": "beta\n"})
	pk2 := invoked(t, f.next(t, NextInput{}))
	if len(pk2) != 1 {
		t.Fatalf("one fix: %v", pk2)
	}
	txt, err := f.b.BuilderPacket(ctx, pk2["t2"])
	if err != nil || !strings.Contains(txt, "## Why this attempt") || !strings.Contains(txt, "not ok 1 - pair") {
		t.Fatalf("fix packet: %v\n%s", err, txt)
	}
	if read(t, TW(f.e, f.repo, f.item, "t2"), "a.txt") != "alpha\n" {
		t.Fatal("the fix attempt doesn't start from the merged code")
	}
	f.build(t, pk2["t2"], false, map[string]string{"b.txt": "beta-with-alpha\n"})
	st := f.done(t, f.next(t, NextInput{}))
	f.hasFiles(t, map[string]string{"b.txt": "beta-with-alpha\n"})
	if n := st.Crew.attemptsFor("t2", "fix"); n != 1 {
		t.Fatalf("fix attempts %d", n)
	}
}

// later moves the Lead's clock past every deadline that runs now.
func (f *crewFixture) later() { f.e.Now = func() time.Time { return time.Now().Add(25 * time.Minute) } }

// A Builder that misses its deadline is replaced once; the old packet is dead; a second
// miss needs the owner's grant; a reported task is left alone.
func TestCrewDeadlineRetry(t *testing.T) {
	t.Parallel()
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.next(t, NextInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	f.b.BuilderPacket(ctx, pk["t2"])
	f.later()
	pk2 := invoked(t, f.next(t, NextInput{}))
	if len(pk2) != 1 || pk2["t2"] == pk["t2"] {
		t.Fatalf("t2 alone is started again: %v", pk2)
	}
	if _, err := f.b.BuilderWrite(ctx, pk["t2"], "b.txt", "x"); err == nil || !strings.Contains(err.Error(), "superseded") {
		t.Fatalf("old packet still writes: %v", err)
	}
	if txt, _ := f.b.BuilderPacket(ctx, pk2["t2"]); !strings.Contains(txt, "This is a retry of attempt 1. The Lead says: its Builder missed the deadline.") {
		t.Fatalf("retry packet:\n%s", txt)
	}
	if r := f.next(t, NextInput{}); r.Action != "ask" || !strings.Contains(r.Ask, `ref="retry t2"`) {
		t.Fatalf("second miss: %+v", r)
	}
	if _, err := f.e.Record(ctx, RecordInput{Item: f.item, Kind: "decision", Source: "user_chat", Ref: "retry t2", Text: "once more"}); err != nil {
		t.Fatal(err)
	}
	if pk3 := invoked(t, f.next(t, NextInput{})); len(pk3) != 1 || pk3["t2"] == pk2["t2"] {
		t.Fatalf("granted retry: %v", pk3)
	}
	if all, _ := f.state(t).Crew.AttemptsOf("t1"); all != 1 {
		t.Fatalf("t1 was started %d times", all)
	}
}

// The owner's solo stops the crew: worktrees go, unreported attempts die, a Builder's RED counts.
func TestCrewSoloKeepsTheBuildersRed(t *testing.T) {
	t.Parallel()
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	pk := invoked(t, f.next(t, NextInput{}))
	f.b.BuilderPacket(ctx, pk["t1"])
	f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk["t1"], Criterion: "AC1", Purpose: "red"})
	r := f.next(t, NextInput{Solo: "do it yourself"})
	if r.Action != "do" || r.Step != "P1 build t1" {
		t.Fatalf("solo: %+v", r)
	}
	if _, err := os.Stat(TW(f.e, f.repo, f.item, "t1")); !os.IsNotExist(err) {
		t.Fatal("worktrees left after solo")
	}
	if _, err := f.b.BuilderWrite(ctx, pk["t1"], "a.txt", "x"); err == nil {
		t.Fatal("a Builder still writes after solo")
	}
	st := f.state(t)
	if c := statusOf(st, st.Criteria[0], "", nil); c.red == nil || c.needsRed(st, st.Criteria[0]) {
		t.Fatalf("AC1's RED is lost: %+v", c)
	}
}

// An edit to a crew file in the checkout during the wave holds the apply: nothing is
// touched and the branch is named.
func TestCrewApplyHeldOnOverlap(t *testing.T) {
	t.Parallel()
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	f.runBoth(t)
	write(t, f.repo, "a.txt", "mine\n")
	r := f.next(t, NextInput{})
	if r.Action != "ask" || !strings.Contains(r.Ask, "held on branch ship/"+f.item+"/integration") || !strings.Contains(r.Ask, "(a.txt)") || !strings.Contains(r.Ask, "apply-integration") {
		t.Fatalf("held: %+v", r)
	}
	f.hasFiles(t, map[string]string{"a.txt": "mine\n", "b.txt": "old\n"})
}

// A criterion no task owns is proven at integration, so its RED comes first, in the
// checkout, before wave 1, when the charter lets SHIP derive none.
func TestCrewIntegrationCriterionNeedsRedFirst(t *testing.T) {
	t.Parallel()
	repo := crewRepoWithRole(t)
	write(t, repo, ".ship/charter.json", `{"integrity":"strict"}`)
	f := newCrew(t, repo, crewCriteria(), crewTasks())
	if _, err := f.e.Record(ctx, RecordInput{Item: f.item, Kind: "criteria", Criteria: []Criterion{{ID: "AC3", Expect: "c.txt says gamma", Check: "./check.sh c.txt gamma", ExpectRed: true}}}); err != nil {
		t.Fatal(err)
	}
	if n := NextAction(f.state(t), policyOf(t, f.repo), ""); !strings.Contains(n, "Before the crew starts, write the failing test for AC3") {
		t.Fatalf("next: %s", n)
	}
	if _, err := f.e.Next(ctx, NextInput{Project: f.repo}); err == nil || !strings.Contains(err.Error(), "AC3 belongs to no task") {
		t.Fatalf("ship_next before AC3's RED: %v", err)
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
