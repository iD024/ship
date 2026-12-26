package engine

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// 0.3.6 phase 4b: Next runs the code steps of a spec build and returns only agent steps,
// questions and the final report.

type conductFx struct {
	e    *Engine
	repo string
	back string // the part whose Builder has answered (see build)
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
	return &conductFx{e: e, repo: repo}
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
	in.Project, in.Done, f.back = f.repo, cmp.Or(in.Done, f.back), ""
	r, err := f.e.Next(ctx, in)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	checkOffers(t, f.e, strings.Join([]string{r.Do, r.Ask, r.Say, r.Report, r.Next}, "\n"))
	return r
}

// build is a scripted Builder: it writes the files and its report. The next call of f.next
// says that it answered.
func (f *conductFx) build(t *testing.T, inv Invocation, files map[string]string) {
	t.Helper()
	m := reWorkFile.FindStringSubmatch(inv.Message)
	if m == nil {
		t.Fatalf("invocation %+v", inv)
	}
	for p, c := range files {
		write(t, f.repo, p, c)
	}
	f.back, _, _ = strings.Cut(filepath.Base(m[1]), "-")
	write(t, f.repo, filepath.Join(filepath.Dir(m[1]), f.back+"-report.md"), report(slices.Sorted(maps.Keys(files))...))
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
	if r.Action != "invoke" || len(r.Invoke) != 1 || r.Step != "P1 builder" || r.Run == "" {
		t.Fatalf("first call: %+v", r)
	}
	if w := f.next(t, NextInput{}); w.Action != "wait" || len(w.Invoke) != 0 {
		t.Fatalf("second call must wait and start nothing: %+v", w)
	}
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	r2 := f.next(t, NextInput{})
	if r2.Action != "invoke" || r2.Step != "P2 builder" || !strings.Contains(r2.Say, "P1 ") || !strings.Contains(r2.Say, "committed to ship/shop") {
		t.Fatalf("after P1 reported: %+v", r2)
	}
	if gitOut(t, f.repo, "rev-parse", "HEAD") != head || gitOut(t, f.repo, "rev-list", "--count", head+"..ship/shop") != "1" {
		t.Fatal("P1 must be one commit on ship/shop, HEAD unmoved")
	}
	if w := f.next(t, NextInput{}); w.Action != "wait" {
		t.Fatalf("P2 out: %+v", w)
	}
	f.build(t, r2.Invoke[0], map[string]string{"b.txt": "beta\n"})
	d := f.next(t, NextInput{})
	if d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") || !strings.Contains(d.Report, "ship/shop") || !strings.Contains(d.Report, "ship commit --spec docs/shop.md") {
		t.Fatalf("final: %+v", d)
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
		t.Fatalf("setup must run before the Builder: %+v", r)
	}
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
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
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n", "b.txt": "beta\n"})
	fix := f.next(t, NextInput{})
	if _, text := f.handed(t, fix); !strings.Contains(text, "pair.sh") {
		t.Fatalf("one fix invoke expected: %+v", fix)
	}
	if again := f.next(t, NextInput{}); again.Action != "wait" || len(again.Invoke) != 0 {
		t.Fatalf("fix out: %+v", again)
	}
	f.build(t, fix.Invoke[0], map[string]string{"b.txt": "beta-with-alpha\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" || read(t, f.repo, "b.txt") != "beta-with-alpha\n" {
		t.Fatalf("after the fix: %+v", d)
	}
}

func TestM36NextNoFixAttemptsAsksAtIntegration(t *testing.T) {
	t.Parallel()
	charter := `{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"on"},"conduct":{"fix_attempts":0}}`
	f := newConduct(t, charter, true, pairPart())
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n", "b.txt": "beta\n"})
	a := f.next(t, NextInput{})
	if a.Action != "ask" || len(a.Invoke) != 0 || !strings.Contains(a.Ask, "pair.sh") {
		t.Fatalf("no fix attempts allowed: %+v", a)
	}
}

func TestM36NextFinishFailureGetsOneFixStep(t *testing.T) {
	t.Parallel()
	charter := `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[{"name":"lint","command":"./lint.sh"}]}`
	f := newConduct(t, charter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	fix := f.next(t, NextInput{})
	if fix.Action != "invoke" || fix.Step != "P1 fix" || len(fix.Invoke) != 1 {
		t.Fatalf("finish must issue one fix invoke: %+v", fix)
	}
	if _, txt := f.handed(t, fix); !strings.Contains(txt, "done check lint") || !strings.Contains(txt, "a.txt must say fixed") {
		t.Fatalf("fix file:\n%s", txt)
	}
	f.build(t, fix.Invoke[0], map[string]string{"a.txt": "alpha fixed\n"})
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
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	a := f.next(t, NextInput{})
	if a.Action != "ask" || !strings.Contains(a.Ask, "P1") {
		t.Fatalf("pause: %+v", a)
	}
	if b := f.next(t, NextInput{}); b.Action != "invoke" || b.Step != "P2 builder" {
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
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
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
	has(t, last, "Next: tell the owner this, and end your turn", "/ship continue", fmt.Sprintf("ship_next(project=%s, spec=docs/shop.md)", repo))
	if strings.Contains(out, "ship_start(project, spec=") && strings.Contains(out, "Start it with") {
		t.Fatalf("still tells the Lead to start parts by hand:\n%s", out)
	}
}

const lintCharter = `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[{"name":"lint","command":"./lint.sh"}],"budgets":{"max_runs":80,"max_same_failure":10,"default_timeout_s":600,"max_timeout_s":3600,"idle_timeout_s":300,"max_output_mb":16}}`

// usedUpFix runs P1 until its fix steps failed and the Conductor asks the owner.
func usedUpFix(t *testing.T) *conductFx {
	t.Helper()
	f := newConduct(t, lintCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	fix := f.next(t, NextInput{})
	if fix.Step != "P1 fix" {
		t.Fatalf("want a fix step: %+v", fix)
	}
	f.build(t, fix.Invoke[0], map[string]string{"a.txt": "alpha still\n"})
	fix = f.next(t, NextInput{})
	if fix.Step != "P1 fix" {
		t.Fatalf("want a second fix step: %+v", fix)
	}
	f.build(t, fix.Invoke[0], map[string]string{"a.txt": "alpha as before\n"})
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
	if g.Action != "invoke" || g.Step != "P1 fix" || len(g.Invoke) != 1 {
		t.Fatalf("want one granted fix: %+v", g)
	}
	if _, txt := f.handed(t, g); !strings.Contains(txt, "fix it") || !strings.Contains(txt, "lint wants the word fixed") {
		t.Fatalf("granted fix file:\n%s", txt)
	}
	f.build(t, g.Invoke[0], map[string]string{"a.txt": "alpha again\n"})
	if a := f.next(t, NextInput{Fix: "fix it"}); a.Action != "ask" {
		t.Fatalf("the same words must not grant a second fix: %+v", a)
	}
	g2 := f.next(t, NextInput{Fix: "yes fix it again please"})
	if g2.Action != "invoke" {
		t.Fatalf("new owner words grant one more: %+v", g2)
	}
	f.build(t, g2.Invoke[0], map[string]string{"a.txt": "alpha fixed\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") {
		t.Fatalf("after the granted fix: %+v", d)
	}
	st := stateOf(t, f.e, partItem(t, f, "P1"))
	if len(st.FixGrants) != 2 || len(st.Takeovers) != 0 {
		t.Fatalf("grants %d takeovers %d", len(st.FixGrants), len(st.Takeovers))
	}
}

// The owner may also fix it by hand after the ask: the part goes on from their files.
func TestM37HandEditAfterTheAskIsTaken(t *testing.T) {
	t.Parallel()
	f := usedUpFix(t)
	write(t, f.repo, "a.txt", "alpha fixed\n")
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("after the hand edit: %+v", d)
	}
}
