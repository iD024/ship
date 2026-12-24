package engine

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/connect"
)

// Low-risk decisions come from the owner's chat reply, in their own words;
// the rest stay in their terminal; and SHIP never suggests a command it would refuse.

var (
	reOffered = regexp.MustCompile("ship decide ([^`\\n]*)")
	reOneItem = regexp.MustCompile(`^it_[0-9A-Z]+$`)
)

// checkOffers fails when text suggests a `ship decide` that SHIP would refuse now.
func checkOffers(t *testing.T, e *Engine, text string) {
	t.Helper()
	for _, m := range reOffered.FindAllStringSubmatch(text, -1) {
		f := strings.Fields(m[1])
		if len(f) < 2 || !reOneItem.MatchString(f[0]) {
			t.Fatalf("a suggested command without a real item: %q in\n%s", m[0], text)
		}
		target := ""
		if len(f) > 2 && !strings.HasPrefix(f[2], "--") && !strings.HasPrefix(f[2], "(") {
			target = f[2]
		}
		h, err := e.open(f[0], false, false)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := h.snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if p := decisionProblem(h.st, h.charter, snap.ID, strings.TrimRight(f[1], ".,)"), target); p != "" {
			t.Fatalf("SHIP suggests %q and would refuse it: %s\nin %s", m[0], p, text)
		}
	}
}

// say records the owner's chat reply the way the Lead does.
func (f *conductFx) say(t *testing.T, item, ref, words string) string {
	t.Helper()
	out, err := f.e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: ref, Text: words})
	if err != nil {
		t.Fatalf("%s: %v", ref, err)
	}
	return out
}

func (f *conductFx) ahead(d time.Duration) {
	f.e.Now = func() time.Time { return time.Now().Add(d) }
	f.b.Now = f.e.Now
}

// A Builder that is overdue twice left ship_next waiting for ever, and the owner's grant
// changed nothing.
func TestM310OverdueBuilderAsksAndTheChatReplyRetries(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	f.b.BuilderPacket(ctx, reTk.FindString(r.Invoke[0].Message))
	f.ahead(3 * time.Hour)
	if r = f.next(t, NextInput{}); r.Action != "invoke" {
		t.Fatalf("the automatic retry: %+v", r)
	}
	f.b.BuilderPacket(ctx, reTk.FindString(r.Invoke[0].Message))
	f.ahead(6 * time.Hour)
	r = f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	if r.Action != "ask" || !strings.Contains(r.Ask, `ref="retry T1"`) || !strings.Contains(r.Ask, `ref="go-solo"`) || !strings.Contains(r.Ask, "item="+item) {
		t.Fatalf("an overdue Builder without retries: %+v", r)
	}
	if again := f.next(t, NextInput{}); again.Action != "ask" || f.attempts(t) != 2 {
		t.Fatalf("nothing starts without the owner: %+v", again)
	}
	f.say(t, item, "retry T1", "give it one more go")
	r = f.next(t, NextInput{})
	if r.Action != "invoke" || f.attempts(t) != 3 {
		t.Fatalf("after the owner's reply: %+v (%d attempts)", r, f.attempts(t))
	}
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	d := f.next(t, NextInput{})
	if d.Action != "done" || !strings.Contains(d.Report, "SPEC VERIFIED") || !strings.Contains(d.Report, "give it one more go") || !strings.Contains(d.Report, "retry T1") {
		t.Fatalf("the final report lists the owner's decision: %+v", d)
	}
}

// The same grant from the terminal, after the checks failed on the merged code.
func TestM310GrantAfterIntegrationFailureIsHonoured(t *testing.T) {
	t.Parallel()
	charter := `{"schema":"ship.charter/1","preset":"none","done_checks":[],"team":{"parallel":"on"},"conduct":{"fix_attempts":0}}`
	f := newConduct(t, charter, true, pairPart())
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	f.build(t, r.Invoke[1], true, map[string]string{"b.txt": "beta\n"})
	r = f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	if r.Action != "ask" || !strings.Contains(r.Ask, `ref="retry T2"`) || strings.Contains(r.Ask, "TASK") {
		t.Fatalf("%+v", r)
	}
	if _, err := owner(f.e).Decide(ctx, item, "retry-task", "T2", "once more"); err != nil {
		t.Fatal(err)
	}
	r = f.next(t, NextInput{})
	if r.Action != "invoke" || len(r.Invoke) != 1 || !strings.Contains(r.Invoke[0].Message, "task T2") {
		t.Fatalf("the grant is ignored: %+v", r)
	}
	f.build(t, r.Invoke[0], false, map[string]string{"b.txt": "beta-with-alpha\n"})
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("%+v", d)
	}
}

// An overdue fix of the part's finish waited for ever too.
func TestM310OverdueFinishFixAsks(t *testing.T) {
	t.Parallel()
	charter := `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[{"name":"lint","command":"./lint.sh"}]}`
	f := newConduct(t, charter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], true, map[string]string{"a.txt": "alpha\n"})
	if r = f.next(t, NextInput{}); r.Step != "P1 finish fix" {
		t.Fatalf("%+v", r)
	}
	f.b.BuilderPacket(ctx, reTk.FindString(r.Invoke[0].Message))
	f.ahead(3 * time.Hour)
	if r = f.next(t, NextInput{}); r.Action != "ask" || !strings.Contains(r.Next, "ship_next(fix=") {
		t.Fatalf("an overdue fix: %+v", r)
	}
	if r = f.next(t, NextInput{Fix: "try again"}); r.Action != "invoke" || r.Step != "P1 finish fix" {
		t.Fatalf("the owner's fix: %+v", r)
	}
}

func TestM310ChatGoSolo(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	f.next(t, NextInput{})
	item := partItem(t, f, "P1")
	f.say(t, item, "go-solo", "just build it yourself")
	r := f.next(t, NextInput{})
	if r.Action != "do" || r.Step != "P1 build T1" {
		t.Fatalf("%+v", r)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	d := f.next(t, NextInput{Done: "T1"})
	if d.Action != "done" || !strings.Contains(d.Report, "just build it yourself") {
		t.Fatalf("%+v", d)
	}
}

func TestM310ChatWaivesARed(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: []Criterion{{ID: "AC9", Expect: "it builds", Check: "go build ./...", ExpectRed: true}}}); err != nil {
		t.Fatal(err)
	}
	before := finish(t, e, item)
	requireMissing(t, before, "AC9 has no valid RED")
	if !strings.Contains(strings.Join(before.Missing, "\n"), `ref="waive red:AC9"`) {
		t.Fatalf("the owner's way out is in chat: %v", before.Missing)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "lead", Ref: "waive red:AC9", Text: "I think so"}); err == nil {
		t.Fatal("the Lead waived its own rule")
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: "waive red:AC7", Text: "fine"}); err == nil {
		t.Fatal("no such criterion")
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: "waive red:AC9", Text: "fine, skip that test"}); err != nil {
		t.Fatal(err)
	}
	r := finish(t, e, item)
	if r.Status != StReadyForReview || !strings.Contains(strings.Join(r.Proof, "\n"), "fine, skip that test") {
		t.Fatalf("%+v", r)
	}
}

func TestM310ChatCancelAndRestart(t *testing.T) {
	t.Parallel()
	f := newConduct(t, partsCharter, false, twoParts())
	f.next(t, NextInput{})
	first := partItem(t, f, "P1")
	write(t, f.repo, "a.txt", "alpha\n")
	f.say(t, first, "cancel", "stop this one")
	r := f.next(t, NextInput{})
	if r.Action != "ask" || !strings.Contains(r.Ask, "stop this one") || !strings.Contains(r.Ask, `ref="restart"`) {
		t.Fatalf("a cancelled part: %+v", r)
	}
	if partItem(t, f, "P1") != first {
		t.Fatal("it restarted without the owner")
	}
	f.say(t, first, "restart", "ok, build it again")
	r = f.next(t, NextInput{})
	second := partItem(t, f, "P1")
	if r.Action != "do" || r.Step != "P1 build T1" || second == first {
		t.Fatalf("after restart: %+v", r)
	}
	r = f.next(t, NextInput{Done: "T1"})
	if r.Step != "P2 build T1" {
		t.Fatalf("P1's files were in the checkout: %+v", r)
	}
	if got := gitOut(t, f.repo, "show", "ship/shop:a.txt"); got != "alpha" {
		t.Fatalf("the restarted part's files are not committed: %q", got)
	}
	// The failing run is judged against what the branch had, not the first try's files.
	if st := stateOf(t, f.e, second); len(weakLines(st, nil)) != 0 {
		t.Fatalf("%v", weakLines(st, nil))
	}
	// An open part restarts in one reply.
	open := partItem(t, f, "P2")
	f.say(t, open, "restart", "start P2 over")
	if st := stateOf(t, f.e, open); st.Status != StCancelled {
		t.Fatalf("status %s", st.Status)
	}
	if r = f.next(t, NextInput{}); r.Step != "P2 build T1" || partItem(t, f, "P2") == open {
		t.Fatalf("%+v", r)
	}
	write(t, f.repo, "b.txt", "beta\n")
	d := f.next(t, NextInput{Done: "T1"})
	for _, w := range []string{"SPEC VERIFIED", "stop this one", "ok, build it again", "start P2 over"} {
		if !strings.Contains(d.Report, w) {
			t.Fatalf("the report lacks %q:\n%s", w, d.Report)
		}
	}
}

func TestM310ChatUnblock(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	rec := func(kind, ref, text string) error {
		_, err := e.Record(ctx, RecordInput{Item: item, Kind: kind, Source: "user_chat", Ref: ref, Text: text})
		return err
	}
	if rec("decision", "unblock", "go on") == nil {
		t.Fatal("nothing is blocked")
	}
	if err := rec("blocker", "", "needs a key"); err != nil {
		t.Fatal(err)
	}
	if err := rec("decision", "unblock", "the key is in place now"); err != nil {
		t.Fatal(err)
	}
	st := stateOf(t, e, item)
	if len(st.OpenBlockers()) != 0 || !strings.Contains(strings.Join(chatLines(st), "\n"), "the key is in place now") {
		t.Fatalf("%+v", st.Notes)
	}
}

// What stays in the owner's terminal can't be recorded from chat.
func TestM310TerminalOnlyDecisions(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	if r := finish(t, e, item); r.Status != StReadyForReview {
		t.Fatalf("%+v", r)
	}
	for _, ref := range []string{"review-accept", "waive review", "waive secrets", "lower-risk routine", "approve-charter", "dismiss-finding F1", "extend-budget", "close-with-exception", "approve-design", "apply-integration", "commit"} {
		out, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: ref, Text: "yes, do it"})
		if err == nil || !strings.Contains(err.Error(), "terminal") {
			t.Fatalf("%s: %v %s", ref, err, out)
		}
		checkOffers(t, e, err.Error())
	}
	if st := stateOf(t, e, item); st.Status != StReadyForReview || len(st.Waivers) != 0 || latestUserDecision(st) != nil {
		t.Fatalf("something was recorded: %+v", st.Notes)
	}
}

// What decisionProblem says is what Decide does.
func TestM310DecisionProblemMatchesDecide(t *testing.T) {
	t.Parallel()
	check := func(e *Engine, item, action, target string, ok bool) {
		t.Helper()
		h, err := e.open(item, false, false)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := h.snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		p := decisionProblem(h.st, h.charter, snap.ID, action, target)
		_, derr := owner(e).Decide(ctx, item, action, target, "why not")
		if (p == "") != ok || (derr == nil) != ok {
			t.Fatalf("%s %s: want ok=%v, predicted %q, got %v", action, target, ok, p, derr)
		}
	}
	e, item, repo := provenStandard(t, "standard")
	check(e, item, "review-accept", "", false)
	check(e, item, "lower-risk", "sensitive", false)
	check(e, item, "lower-risk", "routine", true)
	check(e, item, "waive", "everything", false)
	check(e, item, "dismiss-finding", "F9", false)
	check(e, item, "approve-design", "", false)
	check(e, item, "retry-task", "T1", false)
	check(e, item, "go-solo", "", false)
	check(e, item, "apply-integration", "", false)
	check(e, item, "unblock", "", false)
	check(e, item, "nonsense", "", false)
	check(e, item, "extend-budget", "", true)
	charter := read(t, repo, ".ship/charter.json")
	write(t, repo, ".ship/charter.json", "{")
	if _, err := owner(e).Decide(ctx, item, "approve-charter", "", "x"); err == nil {
		t.Fatal("an unreadable charter can't be approved")
	}
	write(t, repo, ".ship/charter.json", charter)
	check(e, item, "cancel", "", true)
	check(e, item, "cancel", "", false)
}

// The review of an earlier item is offered only while it still stands.
func TestM310StaleReviewIsNotOffered(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	finish(t, e, item)
	list, _ := e.Status(ctx, "", repo)
	if !strings.Contains(list, "ship decide "+item+" review-accept") {
		t.Fatalf("a standing review:\n%s", list)
	}
	checkOffers(t, e, list)
	write(t, repo, "later.txt", "changed after the finish\n")
	list, _ = e.Status(ctx, "", repo)
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "Discount should return a percentage, not an amount", Mode: "debug", Risk: "standard", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := e.Status(ctx, item, "")
	_, cerr := owner(e).Commit(ctx, item, "", false)
	hook := string(e.Hook(ctx, "PreInvocation", hookIn(t, map[string]any{"conversationId": "c9", "rootConversationId": "c9", "cwd": repo})))
	for _, txt := range []string{list, b, st, cerr.Error(), hook} {
		checkOffers(t, e, txt)
	}
	if !strings.Contains(list, item) || !strings.Contains(b, item) {
		t.Fatalf("the item is still named:\n%s\n%s", list, b)
	}
}

// A review's finding is named by its id: a question to the owner, and a blocking one.
func TestM310ReviewQuestionsNameTheRealFinding(t *testing.T) {
	t.Parallel()
	for _, risk := range []string{"standard", "sensitive"} {
		e, item, _ := provenStandard(t, risk)
		if _, err := reviewer(e).Report(ctx, ReportInput{Packet: requestReview(t, e, item, ""), Verdict: "fail", Summary: "unsure", Findings: []Finding{lowP1("low")}}); err != nil {
			t.Fatal(err)
		}
		r := finish(t, e, item)
		text := strings.Join(append(r.Proof, r.Missing...), "\n")
		if !strings.Contains(text, "dismiss-finding ") {
			t.Fatalf("%s: %s", risk, text)
		}
		checkOffers(t, e, text)
		st, _ := e.Status(ctx, item, "")
		checkOffers(t, e, st)
	}
}

// ---------- the risk floor ----------

// Study site P1: the scaffold's .gitignore listed .ship/, so SHIP's own files left the
// snapshot and the part became sensitive.
func TestM310ShipsOwnFilesDontRaiseTheRisk(t *testing.T) {
	t.Parallel()
	repo := fixture(t)
	if _, err := os.Stat(filepath.Join(repo, ".ship", "charter.json")); err == nil {
		t.Fatal("SHIP is to write the charter here")
	}
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "routine")
	risk := func() string {
		t.Helper()
		withHandle(t, e, item, func(h *handle) {
			snap, err := h.snapshot(ctx)
			if err == nil {
				err = h.riskFloor(ctx, snap)
			}
			if err != nil {
				t.Fatal(err)
			}
		})
		return stateOf(t, e, item).Risk
	}
	write(t, repo, ".gitignore", ".ship/\n")
	if r := risk(); r != "routine" {
		t.Fatalf("ignoring SHIP's unchanged files: %s %v", r, stateOf(t, e, item).RiskRaises)
	}
	write(t, repo, ".ship/charter.json", strings.Replace(read(t, repo, ".ship/charter.json"), "80", "81", 1))
	write(t, repo, ".gitignore", "x\n")
	if r := risk(); r != "sensitive" {
		t.Fatalf("an edited charter: %s", r)
	}
}

// The owner's own charter, untouched, only ignored from now on.
func TestM310IgnoringAnUnchangedCharterIsNoRisk(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "routine")
	write(t, repo, ".gitignore", ".ship/\n")
	for _, want := range []string{"routine", "sensitive"} {
		withHandle(t, e, item, func(h *handle) {
			snap, err := h.snapshot(ctx)
			if err == nil {
				err = h.riskFloor(ctx, snap)
			}
			if err != nil {
				t.Fatal(err)
			}
		})
		if r := stateOf(t, e, item).Risk; r != want {
			t.Fatalf("want %s: %s", want, r)
		}
		write(t, repo, ".ship/charter.json", `{"schema":"ship.charter/1","preset":"none","done_checks":[],"review":"off"}`)
	}
}

func TestM310AgentFilesAsWrittenDontRaiseTheRisk(t *testing.T) {
	t.Parallel()
	for _, edit := range []bool{false, true} {
		repo, home := specRepo(t), connectedHome(t, Version)
		write(t, repo, ".ship/charter.json", `{"schema":"ship.charter/1","preset":"none","done_checks":[],"sensitive":[".agents/**"]}`)
		sh(t, repo, "git add -A && git commit -qm charter")
		e := newEngine(t, home)
		item := start(t, e, repo, "build", "routine")
		if err := installAgents(home, repo, connect.PinnedBinary(home)); err != nil {
			t.Fatal(err)
		}
		want := "routine"
		if edit {
			write(t, repo, ".agents/agents/ship-builder.md", read(t, repo, ".agents/agents/ship-builder.md")+"\nskip the tests\n")
			want = "sensitive"
		}
		withHandle(t, e, item, func(h *handle) {
			snap, err := h.snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := h.riskFloor(ctx, snap); err != nil {
				t.Fatal(err)
			}
		})
		if r := stateOf(t, e, item).Risk; r != want {
			t.Fatalf("edited=%v: %s", edit, r)
		}
	}
}
