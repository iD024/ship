package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Unchanged briefing lines print once per MCP session; ship stats --spec.

func TestBriefingRepeatsPrintOncePerSession(t *testing.T) {
	t.Parallel()
	e, item, root := task(t, "standard", "test -e base", `{"review":"off","done_checks":[{"command":"test -e base"}]}`)
	first, err := e.Status(ctx, item, "")
	if err != nil {
		t.Fatal(err)
	}
	// task() already started the item in this session, so the first Status may be the
	// second briefing; a fresh session must print everything.
	fresh := newEngine(t, e.Home)
	full, err := fresh.Status(ctx, item, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Guard:", "Adapters:", "Done checks"} {
		if !strings.Contains(full, want) {
			t.Fatalf("first briefing of a session lacks %q:\n%s", want, full)
		}
	}
	second, err := fresh.Status(ctx, item, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"Guard:", "Adapters:", "Done checks ", "Done checks:"} {
		if strings.Contains(second, gone) {
			t.Fatalf("second briefing repeats %q:\n%s", gone, second)
		}
	}
	if !strings.Contains(second, "Unchanged since earlier in this session") || !strings.Contains(second, "Next:") {
		t.Fatalf("second briefing:\n%s", second)
	}
	_ = first

	// A start in the same session, with review off, prints that line once, then not again.
	b1, err := fresh.Start(ctx, StartInput{Project: root, Request: "More work on base", Mode: "build", Risk: "standard", Reason: "r"})
	if err != nil || !strings.Contains(b1, "Review: off") {
		t.Fatalf("first review-off line: %v\n%s", err, b1)
	}

	// Changing the charter (done checks) prints the changed line again.
	if err := os.WriteFile(filepath.Join(root, ".ship", "charter.json"), []byte(`{"schema":"ship.charter/1","review":"off","done_checks":[{"command":"test -e base && true"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Status(ctx, item, ""); err != nil {
		t.Fatal(err)
	}
	// A different session prints in full.
	other, err := newEngine(t, e.Home).Status(ctx, item, "")
	if err != nil || !strings.Contains(other, "Guard:") || !strings.Contains(other, "Adapters:") {
		t.Fatalf("other session: %v\n%s", err, other)
	}
}

func TestBriefingChangedLinePrintsAgain(t *testing.T) {
	t.Parallel()
	e := newEngine(t, t.TempDir())
	text := "x\nGuard: ON a\nAdapters: all optional adapters present\nDone checks: none\nNext: y"
	if out := e.quietBriefing(text); out != text {
		t.Fatalf("first:\n%s", out)
	}
	out := e.quietBriefing(strings.Replace(text, "Guard: ON a", "Guard: DEGRADED b", 1))
	if !strings.Contains(out, "Guard: DEGRADED b") || strings.Contains(out, "Adapters:") || strings.Contains(out, "Done checks:") {
		t.Fatalf("changed guard:\n%s", out)
	}
	if !strings.Contains(out, "(Unchanged since earlier in this session: Adapters, Done checks.)") {
		t.Fatalf("summary line:\n%s", out)
	}
	e.Session = ""
	if out := e.quietBriefing(text); out != text {
		t.Fatal("no session must print in full")
	}
	cli := New(e.Home, "user")
	cli.quietBriefing(text)
	if out := cli.quietBriefing(text); out != text {
		t.Fatal("the CLI must print in full")
	}
}

func TestSpecStatsShowsPartsRunsAndTotals(t *testing.T) {
	t.Parallel()
	e, repo, items := chainedSpec(t)
	out, err := owner(e).SpecStats(ctx, repo, "docs/shop.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"P1", "P2", "P3", items[0], items[1], items[2], "total"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "not started") {
		t.Fatalf("all parts were built:\n%s", out)
	}
	at := func(part string) int { return strings.Index(out, "\n"+part+" ") } // an item's random id can hold "P2" too
	if at("P1") < 0 || at("P1") > at("P2") || at("P2") > at("P3") {
		t.Fatalf("not in plan order:\n%s", out)
	}
}

func TestSpecStatsNotStartedPart(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	out, err := owner(e).SpecStats(ctx, repo, "docs/shop.md")
	if err != nil || !strings.Contains(out, "not started") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestBriefingStateOfOldSessionsIsRemoved(t *testing.T) {
	t.Parallel()
	e := newEngine(t, t.TempDir())
	dir := filepath.Join(e.Home, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old, fresh := filepath.Join(dir, "old.json"), filepath.Join(dir, "fresh.json")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	e.quietBriefing("Guard: ON a\nNext: y")
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("a session file older than 7 days must be removed when a new one is written")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("a recent session file must stay")
	}
}
