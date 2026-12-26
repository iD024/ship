package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The owner may accept a reviewed item by replying in chat. The words must be theirs,
// come after READY FOR REVIEW was shown, and are checked against the conversation if the
// host lets SHIP see it.

type heldFx struct {
	e        *Engine
	repo, p2 string
	conv     string
	rows     []obj
}

// held is a sensitive part with a passing review that ship_finish showed as READY FOR REVIEW.
func held(t *testing.T) (*heldFx, string) {
	t.Helper()
	e, repo, p2 := heldRun(t)
	passReview(t, e, p2)
	r, out := finishText(t, e, p2)
	if r.Status != StReadyForReview {
		t.Fatalf("P2:\n%s", out)
	}
	return &heldFx{e: e, repo: repo, p2: p2, conv: "conv-1"}, out
}

// said adds a message of the user to the host's transcript.
func (f *heldFx) said(words string, at time.Time) {
	f.rows = append(f.rows, obj{"source": "MODEL", "type": "PLANNER_RESPONSE", "created_at": at.UTC().Format(time.RFC3339), "content": words},
		obj{"source": "USER_EXPLICIT", "type": "USER_INPUT", "created_at": at.UTC().Format(time.RFC3339),
			"content": "<USER_REQUEST>\n" + words + "\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: x.\n</ADDITIONAL_METADATA>"})
}

// hook fires the PreToolUse hook the host sends before the Lead's call.
func (f *heldFx) hook(t *testing.T, ref, root, last, words string, transcript bool) string {
	t.Helper()
	in := tool(f.conv, root, "call_mcp_tool", map[string]any{"ServerName": "ship", "ToolName": "ship_record",
		"Arguments": map[string]any{"item": f.p2, "kind": "decision", "source": "user_chat", "ref": ref, "text": words}}, f.repo)
	in["lastUserInput"] = last
	if transcript {
		var b strings.Builder
		for _, r := range f.rows {
			l, _ := json.Marshal(r)
			b.WriteString(string(l) + "\n")
		}
		p := filepath.Join(t.TempDir(), "transcript.jsonl")
		if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		in["transcriptPath"] = p
	}
	d, _ := decision(t, f.e.Hook(ctx, "PreToolUse", hookIn(t, in)))
	return d
}

func (f *heldFx) accept(e *Engine, words string) (string, error) {
	return e.Record(ctx, RecordInput{Item: f.p2, Kind: "decision", Source: "user_chat", Ref: "review-accept", Text: words})
}

func (f *heldFx) refused(t *testing.T, e *Engine, words string, wants ...string) {
	t.Helper()
	out, err := f.accept(e, words)
	if err == nil {
		t.Fatalf("accepted with %q: %s", words, out)
	}
	has(t, err.Error(), wants...)
	if st := stateOf(t, f.e, f.p2); st.Status == StVerified || st.Accepted != nil {
		t.Fatalf("something was recorded: %s %+v", st.Status, st.Accepted)
	}
}

func (f *heldFx) accepted(t *testing.T, words string, wants ...string) {
	t.Helper()
	out, err := f.accept(f.e, words)
	if err != nil {
		t.Fatal(err)
	}
	has(t, out, "accepted in chat")
	st := stateOf(t, f.e, f.p2)
	if st.Status != StVerified || st.BranchCommit == nil || st.BranchCommit.Commit == "" {
		t.Fatalf("%s, commit %+v\n%s", st.Status, st.BranchCommit, out)
	}
	stats, err := f.e.Stats(f.p2)
	if err != nil {
		t.Fatal(err)
	}
	v := f.e.specViewOf(st.Project, st.Spec)
	for _, text := range []string{renderedHandoff(t, f.e, f.p2), stats, strings.Join(v.chatDecisions(st.run()), "\n")} {
		has(t, text, append([]string{"accepted in chat", words}, wants...)...)
	}
}

func TestM310AcceptInChatChecksTheConversation(t *testing.T) {
	t.Parallel()
	f, shown := held(t)
	// What is accepted, the reviewer's result, one question, and both ways to answer it.
	has(t, shown, "READY FOR REVIEW", "b.txt", "independent review", "passed", "Caveats: none", "Do you accept P2", `ref="review-accept"`, "`ship decide "+f.p2+" review-accept`")
	if n := strings.Count(shown, "?"); n != 1 {
		t.Errorf("%d questions in\n%s", n, shown)
	}
	checkOffers(t, f.e, shown)
	if strings.Contains(shown, "puts them back") || strings.Contains(shown, "The user commits") {
		t.Errorf("the owner must not touch the files that wait for them:\n%s", shown)
	}
	f.said("yes", time.Now().Add(-time.Hour))
	f.said("yes", time.Now().Add(2*time.Second)) // the same word again, now as the answer
	f.hook(t, "review-accept", f.conv, "yes", "yes", true)
	f.accepted(t, "yes", "checked against the conversation")
	if _, err := owner(f.e).CommitSpec(ctx, f.repo, "docs/shop.md", false); err != nil {
		t.Fatal(err)
	}
}

func TestM310AcceptInChatRefusals(t *testing.T) {
	t.Parallel()
	f, _ := held(t)
	f.refused(t, f.e, "  ", "text is required")
	f.refused(t, f.e, "yes, build it", "before") // the plan's yes, no hook to ask

	f.said("fine by me", time.Now().Add(-time.Hour))
	f.hook(t, "review-accept", f.conv, "fine by me", "fine by me", true)
	f.refused(t, f.e, "fine by me", "before SHIP showed")

	f.said("no, rename it first", time.Now().Add(2*time.Second))
	f.hook(t, "review-accept", f.conv, "no, rename it first", "accept P2", true)
	f.refused(t, f.e, "accept P2", "no such message")

	f.hook(t, "review-accept", f.conv, "no, rename it first", "accept P2", false) // no transcript: the hook's own copy
	f.refused(t, f.e, "accept P2", "last message")

	f.said("accept P2", time.Now().Add(3*time.Second))
	if d := f.hook(t, "review-accept", "the-lead", "accept P2", "accept P2", true); d != "deny" {
		t.Fatalf("a subagent's call: %s", d)
	}
	f.refused(t, f.e, "accept P2", "subagent")

	// Another process is stopped by the item's lease already; the same session is not.
	for _, actor := range []string{ActorReviewer} {
		other := New(f.e.Home, actor)
		other.Session = f.e.Session
		f.refused(t, other, "accept P2", "Lead")
	}
	cli := New(f.e.Home, "lead")
	cli.Session, cli.CLI = f.e.Session, true
	f.refused(t, cli, "accept P2", "terminal")

	if _, err := f.e.Record(ctx, RecordInput{Item: f.p2, Kind: "decision", Source: "lead", Ref: "review-accept", Text: "looks good"}); err == nil {
		t.Fatal("the Lead accepted by itself")
	}

	write(t, f.repo, "b.txt", "beta\nmore\n")
	f.hook(t, "review-accept", f.conv, "accept P2", "accept P2", true)
	f.refused(t, f.e, "accept P2", "changed since")
}

// Without a hook the words are recorded as passed on by the agent, and say so.
func TestM310AcceptInChatWithoutAHook(t *testing.T) {
	t.Parallel()
	f, _ := held(t)
	f.accepted(t, "ok, take P2", "passed on by the agent, not checked")
	f, _ = held(t)
	f.hook(t, "review-accept", f.conv, "ok, take P2", "ok, take P2", false)
	f.accepted(t, "ok, take P2", "the user's last message")
}

// The terminal keeps working, and is the only way when no independent review passed.
func TestM310AcceptStaysInTheTerminalWithoutAPassingReview(t *testing.T) {
	t.Parallel()
	e, repo, p2 := heldRun(t)
	f := &heldFx{e: e, repo: repo, p2: p2, conv: "conv-1"}
	f.refused(t, e, "accept it", "not ready_for_review")
	pk := requestReview(t, e, p2, "")
	if _, err := New(e.Home, ActorReviewer).Report(ctx, ReportInput{Packet: pk, Verdict: "fail", Summary: "no"}); err != nil {
		t.Fatal(err)
	}
	finishText(t, e, p2)
	f.refused(t, e, "accept it", "not ready_for_review")
	if _, err := owner(e).Decide(ctx, p2, "waive", "review", "no reviewer here"); err != nil {
		t.Fatal(err)
	}
	if _, err := owner(e).Decide(ctx, p2, "dismiss-finding", pk, "wrong"); err != nil {
		t.Fatal(err)
	}
	r, out := finishText(t, e, p2)
	if r.Status != StReadyForReview {
		t.Fatalf("%s", out)
	}
	has(t, out, "`ship decide "+p2+" review-accept`", "terminal")
	if strings.Contains(out, "ref=") {
		t.Fatalf("offers chat:\n%s", out)
	}
	f.refused(t, e, "accept it", "terminal", "independent review")
	if _, err := owner(e).Decide(ctx, p2, "review-accept", "", "fine"); err != nil {
		t.Fatal(err)
	}
	stats, _ := e.Stats(p2)
	has(t, stats, "accepted in the terminal", "fine")
}

// A review that came through the Lead's own server is no independent one here.
func TestM310AcceptInChatNeedsTheReviewersOwnServer(t *testing.T) {
	t.Parallel()
	e, _, p2 := heldRun(t)
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: requestReview(t, e, p2, ""), Verdict: "pass", Summary: "ok"}); err != nil {
		t.Fatal(err)
	}
	if r, out := finishText(t, e, p2); r.Status != StReadyForReview || strings.Contains(out, "ref=") {
		t.Fatalf("%s", out)
	}
	(&heldFx{e: e, p2: p2}).refused(t, e, "accept P2", "terminal", "Lead's own")
}

// ship_next asks the same one question, and goes on after the reply.
func TestM310ConductorAsksForTheAcceptAndGoesOn(t *testing.T) {
	t.Parallel()
	parts := twoParts()
	parts[0]["risk"] = "sensitive"
	f := newConduct(t, `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[],"review":"on"}`, true, parts)
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	r = f.next(t, NextInput{})
	pk := rePacketRef.FindString(r.Invoke[0].Message)
	if _, err := New(f.e.Home, ActorReviewer).ReviewPacketText(ctx, pk); err != nil {
		t.Fatal(err)
	}
	if _, err := New(f.e.Home, ActorReviewer).Report(ctx, ReportInput{Packet: pk, Verdict: "pass_with_caveats", Summary: "ok",
		Findings: []Finding{{Severity: "P2", File: "a.txt", Line: 1, Quote: "alpha", Title: "Lower case", Impact: "small"}}}); err != nil {
		t.Fatal(err)
	}
	p1 := partItem(t, f, "P1")
	ask := f.next(t, NextInput{})
	if ask.Action != "ask" {
		t.Fatalf("%+v", ask)
	}
	has(t, ask.Ask, "a.txt", "pass_with_caveats", "Lower case", "Do you accept P1", "`ship decide "+p1+" review-accept`")
	has(t, ask.Next, `ref="review-accept"`, "item="+p1)
	asked := stateOf(t, f.e, p1).ReviewAsked
	if again := f.next(t, NextInput{}); again.Ask != ask.Ask || !stateOf(t, f.e, p1).ReviewAsked.TS.Equal(asked.TS) {
		t.Fatalf("asked anew: %+v", again)
	}
	f.say(t, p1, "review-accept", "take P1 with that caveat")
	if r = f.next(t, NextInput{}); r.Action != "invoke" || r.Step == ask.Step {
		t.Fatalf("P2 should start: %+v", r)
	}
	f.build(t, r.Invoke[0], map[string]string{"b.txt": "beta\n"})
	r = f.next(t, NextInput{})
	if r.Action == "invoke" { // P2 has its own review
		if _, err := New(f.e.Home, ActorReviewer).Report(ctx, ReportInput{Packet: rePacketRef.FindString(r.Invoke[0].Message), Verdict: "pass", Summary: "ok"}); err != nil {
			t.Fatal(err)
		}
		r = f.next(t, NextInput{})
	}
	if r.Action != "done" {
		t.Fatalf("%+v", r)
	}
	has(t, r.Report, "P1 accepted in chat", "take P1 with that caveat")
}

func renderedHandoff(t *testing.T, e *Engine, item string) string {
	t.Helper()
	h, err := e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	return RenderHandoff(h.st, h.charter)
}
