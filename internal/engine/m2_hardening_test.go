package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/record"
)

func TestReadOnlyIdentityAndDrift(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"answer", "review"} {
		t.Run(mode, func(t *testing.T) {
			root := shopRepo(t)
			e := New(t.TempDir(), "lead")
			if _, err := e.Status(ctx, "", root); err != nil {
				t.Fatal(err)
			}
			write(t, root, "auth/login.go", "original")
			b, err := e.Start(ctx, StartInput{Project: root, Request: "inspect", Mode: mode, Risk: "routine", Reason: "test", Base: "HEAD"})
			if err != nil {
				t.Fatal(err)
			}
			id := reItem.FindString(b)
			write(t, root, "auth/login.go", "later")
			if _, err := e.Start(ctx, StartInput{Project: root, Continue: true}); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(root, ".ship")); !os.IsNotExist(err) {
				t.Error("read-only created .ship")
			}
			want := StAnswered
			if mode == "review" {
				want = StReviewed
				pk := requestReview(t, e, id, "")
				p, err := e.findPacket(pk)
				if err != nil || !strings.Contains(p.Diff, "+original") || p.Risk != "sensitive" {
					t.Fatalf("wrong frozen review: %v %+v", err, p)
				}
				write(t, root, "auth/login.go", "latest")
				_, err = reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "fail", Summary: "test", Findings: []Finding{{Severity: "P1", Title: "test", Impact: "bad", File: "auth/login.go", Line: 1, Quote: "original"}}})
				if err != nil {
					t.Fatal(err)
				}
			}
			r, h, err := e.Finish(ctx, FinishInput{Item: id})
			if err != nil || r.Status != want || !strings.Contains(strings.Join(r.Proof, " "), "auth/login.go") || !strings.Contains(h, "auth/login.go") {
				t.Fatalf("%+v %v", r, err)
			}
			item := start(t, e, root, "build", "routine")
			a, _, _ := e.findItem(id)
			bpid, _, _ := e.findItem(item)
			if a != bpid {
				t.Fatal("project identity changed")
			}
		})
	}
}

func TestRequirementsAndCaveats(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Steps: []Step{{Title: "new scope"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "old"}); err == nil {
		t.Fatal("accepted stale plan")
	}
	next := requestReview(t, e, item, "")
	if next == pk {
		t.Fatal("old request reused")
	}
	f := missedCaller
	f.Severity = "P2"
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: next, Verdict: "pass_with_caveats", Summary: "ok", Findings: []Finding{f}}); err != nil {
		t.Fatal(err)
	}
	status, _ := e.Status(ctx, item, "")
	r, h, err := e.Finish(ctx, FinishInput{Item: item})
	if err != nil || r.Status != StVerified {
		t.Fatal(err, r)
	}
	for _, txt := range []string{status, RenderFinish(r, h), strings.Join(r.Proof, " ")} {
		if !strings.Contains(txt, f.Title) || !strings.Contains(txt, "total.go:4") {
			t.Errorf("missing caveat: %s", txt)
		}
	}
}

func TestReviewClock(t *testing.T) {
	t.Parallel()
	e, item, repo := task(t, "standard", "true", "")
	write(t, repo, "change", "a")
	now := time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)
	e.Now = func() time.Time { return now }
	requestReview(t, e, item, "")
	now = now.Add(ReviewDeadline + time.Second)
	for _, read := range []func() (string, error){func() (string, error) { return e.Status(ctx, item, "") }, func() (string, error) { return e.Handoff(ctx, item) }} {
		txt, err := read()
		if err != nil || !strings.Contains(txt, "timed out") || strings.Contains(txt, "waiting for the Reviewer") {
			t.Fatal(txt, err)
		}
	}
}

func TestOwnerRiskReductionScope(t *testing.T) {
	t.Parallel()
	e, item, root := task(t, "routine", "true", "")
	write(t, root, "auth/x", "first")
	run(t, e, item, "true", "check", "")
	if _, err := New(e.Home, "user").Decide(ctx, item, "lower-risk", "routine", "fixture"); err != nil {
		t.Fatal(err)
	}
	run(t, e, item, "true", "check", "")
	h, _ := e.open(item, false, false)
	if h.st.Risk != "routine" {
		t.Fatal("lowered risk lost")
	}
	write(t, root, "auth/x", "second")
	run(t, e, item, "true", "check", "")
	h, _ = e.open(item, false, false)
	if h.st.Risk != "sensitive" {
		t.Fatal("new sensitive change missed")
	}
}

func TestGuardPathsAndReadOnly(t *testing.T) {
	t.Parallel()
	root, store := shopRepo(t), t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(store, alias); err != nil {
		t.Fatal(err)
	}
	e := New(alias, "lead")
	writeHooks(t, root)
	item := start(t, e, root, "answer", "routine")
	invoke := func(conv, name string, args map[string]any, want string) {
		t.Helper()
		got, why := decision(t, e.Hook(ctx, "PreToolUse", hookIn(t, tool(conv, conv, name, args, root))))
		if got != want {
			t.Errorf("%s got %s %s", name, got, why)
		}
	}
	invoke("other", "list_dir", map[string]any{"Path": store}, "allow")
	invoke("other", "edit_file", map[string]any{"Path": "price.go", "TargetContent": ".ship/charter.json", "Target": ".agents/hooks.json"}, "allow")
	invoke("other", "write_file", map[string]any{"FilePath": filepath.Join(store, "future", "data")}, "deny")
	invoke("other", "edit_file", map[string]any{"Edits": []any{map[string]any{"TargetFile": ".agents/hooks.json"}}}, "deny")
	invoke("lead", "call_mcp_tool", map[string]any{"ServerName": "ship", "ToolName": "ship_status", "Arguments": map[string]any{"item": item}}, "allow")
	invoke("lead", "write_file", map[string]any{"Path": "price.go"}, "deny")
	invoke("other", "write_file", map[string]any{"Path": "price.go"}, "allow")
	var hb Heartbeat
	b, err := os.ReadFile(filepath.Join(e.hooksDir(), rootKey(root)+".json"))
	if err != nil || json.Unmarshal(b, &hb) != nil || hb.Denied != 3 {
		t.Fatal("incorrect denial count", hb, err)
	}
}

func TestDismissalReplayAcrossTargets(t *testing.T) {
	t.Parallel()
	var events []record.Event
	add := func(kind string, data any) {
		payload, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, record.Event{Seq: len(events) + 1, Kind: kind, Payload: payload, Actor: "user", Snapshot: "snap"})
	}
	for _, target := range []string{"design", "code"} {
		pk := "pk_" + target
		add("review_requested", ReviewRequest{Packet: pk, Target: target, Round: 1, Snapshot: "snap"})
		add("review_submitted", ReviewReport{Packet: pk, Verdict: "fail", Findings: []Finding{{ID: "R1-F1", Severity: "P1", Citation: "ok"}}})
		if target == "design" {
			add("finding_dismissed", map[string]string{"ref": "R1-F1"})
		}
	}
	s := Project(events)
	if reviewAt(s, "design", "snap", time.Now()).Status != "pass" || len(reviewAt(s, "code", "snap", time.Now()).Blocking) != 1 || s.reviewFinding("R1-F1") != nil {
		t.Fatalf("incorrect historical dismissal or ambiguous alias: %+v", s.Dismissed)
	}
	add("finding_dismissed", map[string]string{"ref": s.Reports[1].Findings[0].ID})
	if reviewAt(Project(events), "code", "snap", time.Now()).Status != "pass" {
		t.Fatal("qualified dismissal failed")
	}
}

func TestChangedCriteriaInvalidateDesign(t *testing.T) {
	t.Parallel()
	root := shopRepo(t)
	e := New(t.TempDir(), "lead")
	id := start(t, e, root, "design", "standard")
	write(t, root, "spec.md", "spec")
	recordInput := func(in RecordInput) {
		in.Item = id
		if _, err := e.Record(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	recordInput(RecordInput{Kind: "design", Text: "spec.md"})
	recordInput(RecordInput{Kind: "criteria", Criteria: []Criterion{{ID: "AC1", Expect: "original", Check: "true"}}})
	recordInput(RecordInput{Kind: "plan", Steps: []Step{{Title: "build"}}})
	pk := requestReview(t, e, id, "design")
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"}); err != nil {
		t.Fatal(err)
	}
	recordInput(RecordInput{Kind: "design_approval", Source: "user_chat", Text: "approved"})
	recordInput(RecordInput{Kind: "criteria", Criteria: []Criterion{{ID: "AC1", Expect: "different", Check: "true"}}})
	res := finish(t, e, id)
	requireMissing(t, res, "design review")
	requireMissing(t, res, "owner must approve")
}

func TestWorkspaceRefreshAndGuardHistory(t *testing.T) {
	t.Parallel()
	root := shopRepo(t)
	e := New(t.TempDir(), "lead")
	writeHooks(t, root)
	id := start(t, e, root, "answer", "routine")
	if busy, err := e.WorkspaceBusy(root); err != nil || !busy {
		t.Fatal(busy, err)
	}
	pid, _, _ := e.findItem(id)
	in := &hookInput{ConversationID: "../../test"}
	if _, err := e.preInvocation(pid, in); err != nil {
		t.Fatal(err)
	}
	e.recordShipCall(pid, in, "ship_status", nil, false)
	if len(e.shipCalls(pid)) != 1 {
		t.Fatal("call missing")
	}
	now := time.Now().Add(8 * 24 * time.Hour)
	e.Now = func() time.Time { return now }
	if len(e.shipCalls(pid)) != 0 {
		t.Fatal("stale call")
	}
	in.ConversationID = "next"
	if _, err := e.preInvocation(pid, in); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(e.hooksDir(), "notified"))
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	if r := finish(t, e, id); r.Status != StAnswered {
		t.Fatal(r)
	}
	if busy, err := e.WorkspaceBusy(root); err != nil || busy {
		t.Fatal(busy, err)
	}
}

func TestReviewArrivesDuringFinish(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	h, err := e.open(item, true, false)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	res := h.verify(ctx, snap, true)
	if res.Status != StReadyForReview {
		t.Fatal(res)
	}
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "fail", Summary: "blocked", Findings: []Finding{missedCaller}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.conclude(res, ""); err == nil {
		t.Fatal("stale finish concealed new failure")
	}
	requireMissing(t, finish(t, e, item), "blocking problems")
}

func TestReviewSearchStaysInOriginalCheckout(t *testing.T) {
	t.Parallel()
	root, other := shopRepo(t), shopRepo(t)
	e := New(t.TempDir(), "lead")
	for _, path := range []string{root, other} {
		write(t, path, ".ship/project.json", `{"schema":"ship.project/1","id":"pr_SHARED"}`)
	}
	write(t, root, "feature.txt", "frozen value")
	b, err := e.Start(ctx, StartInput{Project: root, Request: "inspect", Mode: "review", Risk: "routine", Reason: "test", Base: "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	id := reItem.FindString(b)
	if _, err := e.Status(ctx, "", other); err != nil {
		t.Fatal(err)
	}
	pk := requestReview(t, e, id, "")
	got, err := reviewer(e).Search(ctx, SearchInput{Packet: pk, Pattern: "frozen value", Path: "feature.txt"})
	if err != nil || !strings.Contains(got, "feature.txt:1:") {
		t.Fatal(got, err)
	}
	write(t, root, ".ship/charter.json", "{")
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "checked"}); err != nil {
		t.Fatal(err)
	}
	if r := finish(t, e, id); r.Status != StReviewed || !strings.Contains(strings.Join(r.Proof, " "), ".ship/charter.json") {
		t.Fatal(r)
	}
}

func TestM2FinishLabels(t *testing.T) {
	t.Parallel()
	for status, label := range map[string]string{StReviewed: "REVIEWED.", statusDesignApproved: "DESIGN APPROVED."} {
		if out := RenderFinish(&FinishResult{Status: status}, ""); !strings.HasPrefix(out, label) {
			t.Errorf("%s: %s", status, out)
		}
	}
}
