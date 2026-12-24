package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// 0.3.6 phase 4b: Next runs the code steps of a spec build and returns only agent steps,
// questions and the final report.

var reTk = regexp.MustCompile(`tk_[0-9A-Z]{20}`)

type conductFx struct {
	e, b *Engine
	repo string
}

func newConduct(t *testing.T, charter string, role bool, parts []obj) *conductFx {
	t.Helper()
	return newConductWith(t, charter, role, parts, nil)
}

// newConductWith is newConduct with extra executable scripts in the repository.
func newConductWith(t *testing.T, charter string, role bool, parts []obj, scripts map[string]string) *conductFx {
	t.Helper()
	repo := partsRepo(t, charter, role)
	for name, body := range scripts {
		write(t, repo, name, body)
		os.Chmod(filepath.Join(repo, name), 0o755)
	}
	write(t, repo, "pair.sh", "#!/bin/sh\nok=0\nif grep -q beta b.txt 2>/dev/null; then ok=1; fi\nif grep -q alpha a.txt 2>/dev/null && ! grep -q beta-with-alpha b.txt; then ok=0; fi\nif [ $ok = 1 ]; then printf 'ok 1 - pair\\n# tests 1\\n# pass 1\\n# fail 0\\n# duration_ms 1\\n'; exit 0; fi\nprintf 'not ok 1 - pair\\n# tests 1\\n# pass 0\\n# fail 1\\n# duration_ms 1\\n'; exit 1\n")
	write(t, repo, "lint.sh", "#!/bin/sh\nif grep -q fixed a.txt 2>/dev/null; then exit 0; fi\necho 'lint: a.txt must say fixed'\nexit 1\n")
	os.Chmod(filepath.Join(repo, "pair.sh"), 0o755)
	os.Chmod(filepath.Join(repo, "lint.sh"), 0o755)
	sh(t, repo, "git add -A && git commit -qm scripts")
	home := t.TempDir()
	e := newEngine(t, home)
	quickNext(e)
	plannedWith(t, e, repo, parts, nil, nil)
	return &conductFx{e: e, b: New(home, ActorBuilder), repo: repo}
}

// quickNext keeps ship_next's waits short in a test.
func quickNext(e *Engine) {
	hour := time.Hour
	e.knobs.reinvokeAfter = &hour      // see conductor_test.go
	e.knobs.nextWait = 6 * time.Second // a wait step returns sooner than 60 s but a code step still fits; tests that need longer pass WaitS
	e.knobs.nextPollEvery = 50 * time.Millisecond
}

func (f *conductFx) next(t *testing.T, in NextInput) NextResult {
	t.Helper()
	in.Project = f.repo
	r, err := f.e.Next(ctx, in)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	checkOffers(t, f.e, strings.Join([]string{r.Do, r.Ask, r.Say, r.Report, r.Next}, "\n"))
	return r
}

// build is a scripted Builder: claim, RED, write, GREEN, report.
func (f *conductFx) build(t *testing.T, inv Invocation, red bool, files map[string]string) {
	t.Helper()
	pk := reTk.FindString(inv.Message)
	if pk == "" || !strings.HasPrefix(inv.Agent, "ship-builder") {
		t.Fatalf("invocation %+v", inv)
	}
	if _, err := f.b.BuilderPacket(ctx, pk); err != nil {
		t.Fatal(err)
	}
	if red {
		if out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all", Purpose: "red"}); err != nil || !strings.Contains(out, "valid RED") {
			t.Fatalf("red: %v %s", err, out)
		}
	}
	for p, c := range files {
		if _, err := f.b.BuilderWrite(ctx, pk, p, c); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := f.b.BuilderRun(ctx, BuilderRunInput{Packet: pk, Criterion: "all"}); err != nil || !strings.Contains(out, "GREEN") {
		t.Fatalf("green: %v %s", err, out)
	}
	if _, err := f.b.BuilderReport(ctx, BuilderReportInput{Packet: pk, Summary: "done"}); err != nil {
		t.Fatal(err)
	}
}

func (f *conductFx) attempts(t *testing.T) int {
	t.Helper()
	n := 0
	for _, st := range f.e.projectStates(mustPid(t, f.e, f.repo)) {
		if st.SpecRole == "part" && st.Crew != nil {
			n += len(st.Crew.Attempts)
		}
	}
	return n
}

func mustPid(t *testing.T, e *Engine, repo string) string {
	t.Helper()
	_, pid, _, err := e.ensureProject(ctx, repo, false)
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func twoParts() []obj {
	p1 := obj{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"},
		"tasks": []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./check.sh a.txt alpha", 1))}}
	p2 := obj{"id": "P2", "title": "Checkout", "goal": "Pay", "sections": []string{"S4"}, "depends_on": []string{"P1"},
		"accept": []string{"Pay by card"},
		"tasks":  []obj{ptask("T1", "Beta", []string{"b.txt"}, ac("AC1", "./check.sh b.txt beta", 1))}}
	return []obj{p1, p2}
}

func TestM36NextRunsTwoPartsAndIsIdempotent(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	head := gitOut(t, f.repo, "rev-parse", "HEAD")
	r := f.next(t, NextInput{})
	if r.Action != "invoke" || len(r.Invoke) != 1 || r.Step != "P1 wave 1" || !strings.Contains(r.Next, "If a Builder replies NO TOOLS, just call ship_next") {
		t.Fatalf("first call: %+v", r)
	}
	if r.Run == "" || !strings.Contains(r.Invoke[0].Message, "task T1") {
		t.Fatalf("run/message: %+v", r)
	}
	n := f.attempts(t)
	if w := f.next(t, NextInput{}); w.Action != "wait" || len(w.Invoke) != 0 || f.attempts(t) != n {
		t.Fatalf("second call must wait and start nothing: %+v (attempts %d -> %d)", w, n, f.attempts(t))
	}
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	r2 := f.next(t, NextInput{})
	if r2.Action != "invoke" || r2.Step != "P2 wave 1" || !strings.Contains(r2.Say, "P1 ") || !strings.Contains(r2.Say, "committed to ship/shop") {
		t.Fatalf("after P1 reported: %+v", r2)
	}
	if read(t, f.repo, "a.txt") != "alpha\n" {
		t.Fatal("P1's work was not applied to the checkout")
	}
	if gitOut(t, f.repo, "rev-parse", "HEAD") != head || gitOut(t, f.repo, "rev-list", "--count", head+"..ship/shop") != "1" {
		t.Fatal("P1 must be one commit on ship/shop, HEAD unmoved")
	}
	if w := f.next(t, NextInput{}); w.Action != "wait" {
		t.Fatalf("P2 out: %+v", w)
	}
	f.build(t, r2.Invoke[0], true, map[string]string{"b.txt": "beta\n"})
	d := f.next(t, NextInput{})
	if d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") || !strings.Contains(d.Report, "ship/shop") || !strings.Contains(d.Report, "ship commit --spec docs/shop.md") {
		t.Fatalf("final: %+v", d)
	}
	if gitOut(t, f.repo, "rev-list", "--count", head+"..ship/shop") != "2" {
		t.Fatal("want two commits")
	}
	if again := f.next(t, NextInput{}); again.Action != "done" || gitOut(t, f.repo, "rev-list", "--count", head+"..ship/shop") != "2" {
		t.Fatalf("a call after done must not commit again: %+v", again)
	}
}

func TestM36NextPartSetupRunsFirstAndFailureAsks(t *testing.T) {
	t.Parallel()
	parts := twoParts()[:1]
	parts[0]["setup"] = []obj{{"command": "echo gen > gen.txt"}}
	f := newConduct(t, parallelCharter, true, parts)
	r := f.next(t, NextInput{})
	if r.Action != "invoke" || read(t, f.repo, "gen.txt") != "gen\n" {
		t.Fatalf("setup must run before wave 1: %+v", r)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") {
		t.Fatalf("setup's files are allowed: %+v", d)
	}

	bad := twoParts()[:1]
	bad[0]["setup"] = []obj{{"command": "echo oops; exit 3"}}
	g := newConduct(t, parallelCharter, true, bad)
	a := g.next(t, NextInput{})
	if a.Action != "ask" || len(a.Invoke) != 0 || !strings.Contains(a.Ask, "exit 3") || !strings.Contains(a.Ask, "oops") || !strings.Contains(a.Next, "tell the owner; they can fix the environment and say continue") {
		t.Fatalf("setup failure: %+v", a)
	}
	if g.attempts(t) != 0 {
		t.Fatal("a failed setup is not a fix step")
	}
}

func TestM36NextMissingScriptAsks(t *testing.T) {
	t.Parallel()
	parts := twoParts()[:1]
	parts[0]["tasks"] = []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./gen.sh a.txt alpha", 1))}
	f := newConduct(t, parallelCharter, true, parts)
	a := f.next(t, NextInput{})
	if a.Action != "ask" || !strings.Contains(a.Ask, "./gen.sh") || !strings.Contains(a.Ask, "setup command") {
		t.Fatalf("script refusal must ask: %+v", a)
	}
}

func pairPart() []obj {
	t1 := ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./check.sh a.txt alpha", 1))
	t2 := ptask("T2", "Beta", []string{"b.txt"}, ac("AC2", "./pair.sh", 2))
	return []obj{{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added", "Items can be listed"}, "tasks": []obj{t1, t2}}}
}

const parallelCharter = `{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"on"}}`

func TestM36NextFailingIntegrationGetsOneFixInvoke(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, pairPart())
	r := f.next(t, NextInput{})
	if r.Action != "invoke" || len(r.Invoke) != 2 {
		t.Fatalf("parallel wave: %+v", r)
	}
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, r.Invoke[1], true, map[string]string{"b.txt": "beta\n"})
	fix := f.next(t, NextInput{})
	if fix.Action != "invoke" || len(fix.Invoke) != 1 || !strings.Contains(fix.Invoke[0].Message, "task T2") {
		t.Fatalf("one fix invoke expected: %+v", fix)
	}
	if again := f.next(t, NextInput{}); again.Action != "wait" || len(again.Invoke) != 0 {
		t.Fatalf("fix out: %+v", again)
	}
	f.build(t, fix.Invoke[0], false, map[string]string{"b.txt": "beta-with-alpha\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" || read(t, f.repo, "b.txt") != "beta-with-alpha\n" {
		t.Fatalf("after the fix: %+v", d)
	}
}

func TestM36NextNoFixAttemptsAsksAtIntegration(t *testing.T) {
	t.Parallel()
	charter := `{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"on"},"conduct":{"fix_attempts":0}}`
	f := newConduct(t, charter, true, pairPart())
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, r.Invoke[1], true, map[string]string{"b.txt": "beta\n"})
	a := f.next(t, NextInput{})
	if a.Action != "ask" || len(a.Invoke) != 0 || !strings.Contains(a.Ask, "T2") {
		t.Fatalf("no fix attempts allowed: %+v", a)
	}
}

func TestM36NextFinishFailureGetsOneFixStep(t *testing.T) {
	t.Parallel()
	charter := `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[{"name":"lint","command":"./lint.sh"}]}`
	f := newConduct(t, charter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	fix := f.next(t, NextInput{})
	if fix.Action != "invoke" || fix.Step != "P1 finish fix" || len(fix.Invoke) != 1 {
		t.Fatalf("finish must issue one fix invoke: %+v", fix)
	}
	txt, err := f.b.BuilderPacket(ctx, reTk.FindString(fix.Invoke[0].Message))
	if err != nil || !strings.Contains(txt, "done check lint") || !strings.Contains(txt, "a.txt must say fixed") {
		t.Fatalf("fix packet: %v\n%s", err, txt)
	}
	f.build(t, fix.Invoke[0], false, map[string]string{"a.txt": "alpha fixed\n"})
	d := f.next(t, NextInput{})
	if d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") || read(t, f.repo, "a.txt") != "alpha fixed\n" {
		t.Fatalf("after the fix: %+v", d)
	}
}

func TestM36NextDoFallbackWithoutBuilderRole(t *testing.T) {
	t.Parallel()
	f := newConduct(t, partsCharter, false, twoParts()[:1])
	r := f.next(t, NextInput{})
	if r.Action != "do" || !strings.Contains(r.Do, "Task T1") || !strings.Contains(r.Do, "a.txt") || !strings.Contains(r.Next, `ship_next(done="T1")`) {
		t.Fatalf("do: %+v", r)
	}
	if again := f.next(t, NextInput{}); again.Action != "do" {
		t.Fatalf("no done yet: %+v", again)
	}
	write(t, f.repo, "a.txt", "nope\n")
	bad := f.next(t, NextInput{Done: "T1"})
	if bad.Action != "do" || !strings.Contains(bad.Do, "checks fail") {
		t.Fatalf("a failing check gives do again: %+v", bad)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	d := f.next(t, NextInput{Done: "T1"})
	if d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") {
		t.Fatalf("passing checks finish the part: %+v", d)
	}
	if gitOut(t, f.repo, "rev-parse", "--verify", "refs/heads/ship/shop") == "" {
		t.Fatal("no branch commit")
	}
}

func TestM36NextCommitOffMakesNoBranch(t *testing.T) {
	t.Parallel()
	charter := `{"schema":"ship.charter/1","preset":"none","done_checks":[],"spec":{"commit":"off"}}`
	f := newConduct(t, charter, false, twoParts()[:1])
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	d := f.next(t, NextInput{Done: "T1"})
	if d.Action != "done" || !strings.Contains(d.Report, "ship commit --spec docs/shop.md") || strings.Contains(d.Report, "git merge") {
		t.Fatalf("report: %+v", d)
	}
	if out := gitOut(t, f.repo, "branch", "--list", "ship/*"); strings.TrimSpace(out) != "" {
		t.Fatalf("spec.commit off made a ref: %q", out)
	}
}

func TestM36NextPausesBetweenParts(t *testing.T) {
	t.Parallel()
	charter := `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[],"spec":{"pause_between_parts":true}}`
	f := newConduct(t, charter, true, twoParts())
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	a := f.next(t, NextInput{})
	if a.Action != "ask" || !strings.Contains(a.Ask, "P1") {
		t.Fatalf("pause: %+v", a)
	}
	if b := f.next(t, NextInput{}); b.Action != "invoke" || b.Step != "P2 wave 1" {
		t.Fatalf("after the pause: %+v", b)
	}
}

func TestM36SpecPartNextActionPointsAtShipNext(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	f.next(t, NextInput{})
	for _, st := range f.e.projectStates(mustPid(t, f.e, f.repo)) {
		if st.SpecRole == "part" {
			n := NextAction(st, policyOf(t, f.repo), "")
			if strings.Contains(n, "flutter create") || !strings.Contains(n, "ship_next") {
				t.Fatalf("spec part next action: %s", n)
			}
			return
		}
	}
	t.Fatal(fmt.Sprint("no part item"))
}

func TestM36NextReviewOnInvokesTheReviewer(t *testing.T) {
	t.Parallel()
	charter := `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[],"review":"on"}`
	parts := twoParts()[:1]
	parts[0]["risk"] = "standard"
	f := newConduct(t, charter, true, parts)
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	rv := f.next(t, NextInput{})
	pk := rePacketRef.FindString(rv.Invoke[0].Message)
	if rv.Action != "invoke" || rv.Invoke[0].Agent != "ship-reviewer" || pk == "" {
		t.Fatalf("review: %+v", rv)
	}
	if w := f.next(t, NextInput{}); w.Action != "wait" || len(w.Invoke) != 0 {
		t.Fatalf("while the reviewer is out: %+v", w)
	}
	if _, err := reviewer(f.e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "fine"}); err != nil {
		t.Fatal(err)
	}
	if d := f.next(t, NextInput{}); d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") {
		t.Fatalf("after the review: %+v", d)
	}
}

// Phase 6: the SPEC PLANNED text ends by pointing at ship_next with the real values,
// and a finished part's keep-going block does too.
func TestM36PlannedTextEndsWithShipNext(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	in := RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, withTasks(shopParts)), Context: []string{"S2"}, Questions: rawJSON(t, []obj{{"id": "Q1", "text": "How many items?", "line": 8, "assume": "100", "blocks": []string{"P1"}}})}
	if _, err := e.Record(ctx, in); err != nil {
		t.Fatal(err)
	}
	designAndYes(t, e, item)
	r, handoff, err := e.Finish(ctx, FinishInput{Item: item, Summary: "planned"})
	if err != nil || r.Status != StAnswered {
		t.Fatalf("%v %+v", err, r)
	}
	out := strings.TrimRight(RenderFinish(r, handoff), "\n")
	last := out[strings.LastIndex(out, "\n")+1:]
	want := fmt.Sprintf("Next: call ship_next(project=%s, spec=docs/shop.md)", repo)
	if !strings.HasPrefix(last, want) {
		t.Fatalf("last line %q, want prefix %q", last, want)
	}
	if strings.Contains(out, "ship_start(project, spec=") && strings.Contains(out, "Start it with") {
		t.Fatalf("still tells the Lead to start parts by hand:\n%s", out)
	}
}

const lintCharter = `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[{"name":"lint","command":"./lint.sh"}],"budgets":{"max_runs":80,"max_same_failure":10,"default_timeout_s":600,"max_timeout_s":3600,"idle_timeout_s":300,"max_output_mb":16}}`

// usedUpFix runs P1 until its one fix step failed and the Conductor asks the owner.
func usedUpFix(t *testing.T) *conductFx {
	t.Helper()
	f := newConduct(t, lintCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	fix := f.next(t, NextInput{})
	if fix.Step != "P1 finish fix" {
		t.Fatalf("want a fix step: %+v", fix)
	}
	f.build(t, fix.Invoke[0], false, map[string]string{"a.txt": "alpha still\n"})
	a := f.next(t, NextInput{})
	if a.Action != "ask" || !strings.Contains(a.Ask, "fix steps are used up") || !strings.Contains(a.Next, "ship_next(fix=") || !strings.Contains(a.Next, "Don't edit product files yourself") {
		t.Fatalf("want the owner ask with the fix route: %+v", a)
	}
	return f
}

// 0.3.7 F4: the owner's "fix it" after the fix steps ran out grants exactly one more
// Builder fix, with the Lead's diagnosis in its packet; the same words don't grant twice.
func TestM37OwnerFixGrant(t *testing.T) {
	t.Parallel()
	f := usedUpFix(t)
	g := f.next(t, NextInput{Fix: "fix it", Hint: "lint wants the word fixed in a.txt"})
	if g.Action != "invoke" || g.Step != "P1 finish fix" || len(g.Invoke) != 1 {
		t.Fatalf("want one granted fix: %+v", g)
	}
	txt, err := f.b.BuilderPacket(ctx, reTk.FindString(g.Invoke[0].Message))
	if err != nil || !strings.Contains(txt, "The owner asked for this fix: fix it") || !strings.Contains(txt, "lint wants the word fixed") {
		t.Fatalf("granted packet: %v\n%s", err, txt)
	}
	f.build(t, g.Invoke[0], false, map[string]string{"a.txt": "alpha again\n"})
	if a := f.next(t, NextInput{Fix: "fix it"}); a.Action != "ask" {
		t.Fatalf("the same words must not grant a second fix: %+v", a)
	}
	g2 := f.next(t, NextInput{Fix: "yes fix it again please"})
	if g2.Action != "invoke" {
		t.Fatalf("new owner words grant one more: %+v", g2)
	}
	f.build(t, g2.Invoke[0], false, map[string]string{"a.txt": "alpha fixed\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") {
		t.Fatalf("after the granted fix: %+v", d)
	}
	st := stateOf(t, f.e, stateItemOf(t, f, "P1"))
	if len(st.FixGrants) != 2 || len(st.Takeovers) != 0 {
		t.Fatalf("grants %d takeovers %d", len(st.FixGrants), len(st.Takeovers))
	}
}

// 0.3.7 F4: a hand edit after the ask is recorded and counted as Lead-built.
func TestM37LeadEditAfterAskCounted(t *testing.T) {
	t.Parallel()
	f := usedUpFix(t)
	write(t, f.repo, "a.txt", "alpha fixed\n")
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("after the hand edit: %+v", d)
	}
	st := stateOf(t, f.e, stateItemOf(t, f, "P1"))
	if len(st.Takeovers) != 1 || st.Takeovers[0].Reason != "after_ask" || strings.Join(st.Takeovers[0].Files, ",") != "a.txt" {
		t.Fatalf("takeovers: %+v", st.Takeovers)
	}
	out, err := f.e.SpecStats(ctx, f.repo, "docs/shop.md")
	if err != nil || !strings.Contains(out, "lead-built 1") {
		t.Fatalf("stats: %v\n%s", err, out)
	}
}

// Most tests call ship_next before their scripted Builder claims; newConductWith keeps
// the NO TOOLS re-invoke out of their way. The re-invoke tests below set it themselves.
func (f *conductFx) reinvokeAfter(d time.Duration) { f.e.knobs.reinvokeAfter = &d }

// 0.3.7 F8: a Builder that came back without claiming its packet (NO TOOLS) is invoked
// again by ship_next with the same message, up to twice; then the owner is asked.
func TestM37ReinvokeUnclaimedPacketThenAsk(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	f.reinvokeAfter(0)
	r := f.next(t, NextInput{})
	if r.Action != "invoke" || !strings.Contains(r.Next, "just call ship_next") {
		t.Fatalf("first: %+v", r)
	}
	for i := 1; i <= maxReinvokes; i++ {
		again := f.next(t, NextInput{})
		if again.Action != "invoke" || len(again.Invoke) != 1 || again.Invoke[0].Message != r.Invoke[0].Message {
			t.Fatalf("re-invoke %d: %+v", i, again)
		}
	}
	a := f.next(t, NextInput{})
	if a.Action != "ask" || !strings.Contains(a.Ask, "NO TOOLS") || !strings.Contains(a.Ask, "Restart") {
		t.Fatalf("after %d re-invokes: %+v", maxReinvokes, a)
	}
	st := stateOf(t, f.e, stateItemOf(t, f, "P1"))
	if n := len(st.Reinvoked[reTk.FindString(r.Invoke[0].Message)]); n != maxReinvokes {
		t.Fatalf("reinvokes recorded: %d", n)
	}
}

// A Builder that claimed its packet is working: ship_next waits and starts nothing.
func TestM37NoReinvokeWhenClaimed(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	f.reinvokeAfter(0)
	r := f.next(t, NextInput{})
	if _, err := f.b.BuilderPacket(ctx, reTk.FindString(r.Invoke[0].Message)); err != nil {
		t.Fatal(err)
	}
	if w := f.next(t, NextInput{}); w.Action != "wait" {
		t.Fatalf("claimed packet: %+v", w)
	}
}

// A packet invoked moments ago gets a short wait for its claim within the call.
func TestM37ReinvokeWaitsForAFreshClaim(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	f.reinvokeAfter(2 * time.Second)
	r := f.next(t, NextInput{})
	go func() {
		time.Sleep(300 * time.Millisecond)
		f.b.BuilderPacket(ctx, reTk.FindString(r.Invoke[0].Message))
	}()
	if w := f.next(t, NextInput{}); w.Action != "wait" {
		t.Fatalf("a Builder that claims within the window must not be invoked again: %+v", w)
	}
}
