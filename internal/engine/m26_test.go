package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Notes saved in the repo during a review don't void it (run 3 of the M2.5 tests).
func TestScratchNotesKeepReview(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	os.MkdirAll(filepath.Join(repo, "notes"), 0o755)
	write(t, repo, "notes/test-3.md", "written before the review")
	pk := requestReview(t, e, item, "")
	if p, err := e.findPacket(pk); err != nil || strings.Contains(RenderPacket(p), "test-3.md") {
		t.Fatalf("notes must stay out of the packet: %v", err)
	}
	write(t, repo, "notes/test-3.md", "what I saw while it ran")
	write(t, repo, "todo.notes.md", "more notes")
	if _, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"}); err != nil {
		t.Fatalf("untracked notes must not reject the report: %v", err)
	}
	write(t, repo, "notes/test-3.md", "edited again after the report")
	r := finish(t, e, item)
	if r.Status != StVerified || r.ReviewPacket != pk {
		t.Fatalf("notes must not void proof or the review: %+v", r)
	}
}

func TestRejectedReportNamesFiles(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	write(t, repo, "test-3.md", "notes at the repo root count")
	_, err := reviewer(e).Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"})
	if err == nil || !strings.Contains(err.Error(), "test-3.md changed since the packet") || !strings.Contains(err.Error(), "notes/") {
		t.Fatalf("the rejection must name the file and the way out: %v", err)
	}
}

func TestExploreRunThatChangesFilesWarns(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	write(t, repo, "old_test.js", "x")
	out, err := e.Run(ctx, RunInput{Item: item, Purpose: "explore", Command: "rm -f old_test.js"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	notes := strings.Join(out.Notes, "\n")
	if !strings.Contains(notes, "look-around run changed files (old_test.js)") || !strings.Contains(notes, "file tools") {
		t.Fatalf("notes = %s", notes)
	}
}

func TestSearchBudgetPerPacket(t *testing.T) {
	t.Parallel()
	e, item, _ := provenStandard(t, "standard")
	pk := requestReview(t, e, item, "")
	rv := reviewer(e)
	for i := 0; i < maxSearches; i++ {
		if _, err := rv.Search(ctx, SearchInput{Packet: pk, Pattern: "Discount"}); err != nil {
			t.Fatalf("search %d: %v", i+1, err)
		}
	}
	if _, err := rv.Search(ctx, SearchInput{Packet: pk, Pattern: "Discount"}); err == nil || !strings.Contains(err.Error(), "report now") {
		t.Fatalf("search %d must be refused: %v", maxSearches+1, err)
	}
	if r := loadState(t, e, item).requestByPacket(pk); r == nil || r.Searches != maxSearches {
		t.Fatalf("searches counted: %+v", r)
	}
	// The searches are side events: the Lead's owner decisions and finish still work.
	if _, err := rv.Report(ctx, ReportInput{Packet: pk, Verdict: "pass", Summary: "ok"}); err != nil {
		t.Fatal(err)
	}
	if r := finish(t, e, item); r.Status != StVerified {
		t.Fatalf("finish after searches: %+v", r)
	}
}

func TestStatsExplainsReviewerConnection(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "standard")
	e.RecordServer("initialize", 0) // the Lead's server, before the request
	os.MkdirAll(filepath.Join(repo, ".agents", "agents"), 0o755)
	write(t, repo, ".agents/agents/ship-reviewer.md", "mcpServers: ship_review: ship mcp --role reviewer\n")
	time.Sleep(5 * time.Millisecond)
	pk := requestReview(t, e, item, "")
	stats := func() string {
		t.Helper()
		out, err := e.Stats(item)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := stats(); !strings.Contains(out, "Reviewer on "+pk+": never fetched the packet; no Reviewer server started") {
		t.Fatalf("stats:\n%s", out)
	}
	time.Sleep(5 * time.Millisecond)
	rv := New(e.Home, ActorReviewer)
	rv.RecordServer("initialize", 0)
	rv.RecordServer("tools_list", 3)
	if out := stats(); !strings.Contains(out, "listed its tools, but the subagent never fetched the packet") {
		t.Fatalf("stats:\n%s", out)
	}
	if _, err := rv.ReviewPacketText(ctx, pk); err != nil {
		t.Fatal(err)
	}
	if out := stats(); !strings.Contains(out, "Reviewer on "+pk+": fetched the packet 1 time(s), 0 search(es)") {
		t.Fatalf("stats:\n%s", out)
	}
}

func TestUntrackedPlanHasNoStatus(t *testing.T) {
	t.Parallel()
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "Make Discount a percentage", Mode: "build", Risk: "routine", Reason: "new code",
		Plan: []Step{{ID: "P1", Title: "Write the test"}, {ID: "P2", Title: "Change Discount"}}})
	if err != nil {
		t.Fatal(err)
	}
	item := reItem.FindString(b)
	h, err := e.Handoff(ctx, item)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h, "[todo]") || !strings.Contains(h, "- P1 Write the test") || !strings.Contains(h, "isn't tracked") {
		t.Fatalf("an untracked plan must show no status:\n%s", h)
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "step", StepID: "P1", Status: "done"}); err != nil {
		t.Fatal(err)
	}
	if h, _ = e.Handoff(ctx, item); !strings.Contains(h, "- [done] P1 Write the test") || !strings.Contains(h, "- [todo] P2") {
		t.Fatalf("a tracked plan shows statuses:\n%s", h)
	}
}

func TestStatsWithoutItem(t *testing.T) {
	t.Parallel()
	e, item, repo := provenStandard(t, "routine")
	out, err := e.ProjectStats(ctx, repo, false)
	if err != nil || !strings.Contains(out, "Newest item") || !strings.Contains(out, "Item "+item) {
		t.Fatalf("newest: %v\n%s", err, out)
	}
	out, err = e.ProjectStats(ctx, repo, true)
	if err != nil || !strings.Contains(out, "- "+item+"  build/routine/") || !strings.Contains(out, "commands") {
		t.Fatalf("all: %v\n%s", err, out)
	}
}
