package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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
	plannedWith(t, e, repo, parts, nil, nil)
	return &conductFx{e: e, b: New(home, ActorBuilder), repo: repo}
}

func (f *conductFx) next(t *testing.T, in NextInput) NextResult {
	t.Helper()
	in.Project = f.repo
	r, err := f.e.Next(ctx, in)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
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
	f := newConduct(t, partsCharter, true, twoParts())
	head := gitOut(t, f.repo, "rev-parse", "HEAD")
	r := f.next(t, NextInput{})
	if r.Action != "invoke" || len(r.Invoke) != 1 || r.Step != "P1 wave 1" || !strings.Contains(r.Next, "If a Builder replies NO TOOLS, invoke it once more with the same message.") {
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
	parts := twoParts()[:1]
	parts[0]["setup"] = []obj{{"command": "echo gen > gen.txt"}}
	f := newConduct(t, partsCharter, true, parts)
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
	g := newConduct(t, partsCharter, true, bad)
	a := g.next(t, NextInput{})
	if a.Action != "ask" || len(a.Invoke) != 0 || !strings.Contains(a.Ask, "exit 3") || !strings.Contains(a.Ask, "oops") || !strings.Contains(a.Next, "tell the owner; they can fix the environment and say continue") {
		t.Fatalf("setup failure: %+v", a)
	}
	if g.attempts(t) != 0 {
		t.Fatal("a failed setup is not a fix step")
	}
}

func TestM36NextMissingScriptAsks(t *testing.T) {
	parts := twoParts()[:1]
	parts[0]["tasks"] = []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./gen.sh a.txt alpha", 1))}
	f := newConduct(t, partsCharter, true, parts)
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
	charter := `{"schema":"ship.charter/1","preset":"none","done_checks":[{"name":"lint","command":"./lint.sh"}]}`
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
	charter := `{"schema":"ship.charter/1","preset":"none","done_checks":[],"spec":{"pause_between_parts":true}}`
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
	f := newConduct(t, partsCharter, true, twoParts())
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
	charter := `{"schema":"ship.charter/1","preset":"none","done_checks":[],"review":"on"}`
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
