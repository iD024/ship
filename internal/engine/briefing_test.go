package engine

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/policy"
)

func order(t *testing.T, s string, parts ...string) {
	t.Helper()
	at := -1
	for _, p := range parts {
		i := strings.Index(s, p)
		if i < 0 {
			t.Fatalf("missing %q in:\n%s", p, s)
		}
		if i < at {
			t.Fatalf("%q is out of order in:\n%s", p, s)
		}
		at = i
	}
}

// M2.7 D2/D3: a fresh Build briefing is stable-first, names the likely files and the
// Build steps, carries the ledger line, and asks for one design proposal; once
// the user's agreement is recorded, it says not to ask again.
func TestBriefingStartAndBuildNextAction(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, home := shopRepo(t), t.TempDir()
	write(t, repo, ".agents/skills/brainstorming/SKILL.md", "---\nname: brainstorming\ndescription: x\n---\n")
	e := newEngine(t, home)
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "Change the discount price rule", Mode: "build", Risk: "standard", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	order(t, b, "Repo:", "Done checks", "Ledger:", "Request:", "Snapshot now:", "Likely files (builtin map", "- price.go", "Next: If a design choice is open", "end your turn; don't call ship_status")
	if strings.Contains(b, "Skills for this step") {
		t.Fatalf("the design step is in the Build steps, so an installed brainstorming skill isn't named:\n%s", b)
	}
	if strings.Contains(b, LedgerLine) || !strings.Contains(b, "Review: off") || strings.Contains(b, "no independent review requested") {
		t.Fatalf("with reviews off nothing may promise or ask for a Reviewer:\n%s", b)
	}
	if ledgerLine(&State{Mode: "build", Risk: "sensitive"}, policy.Charter{}) != LedgerLine {
		t.Fatal("sensitive work gets the Reviewer ledger line")
	}
	item := reItem.FindString(b)
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Text: "yes, go with option A"}); err != nil {
		t.Fatal(err)
	}
	s, _ := e.Status(ctx, item, "")
	order(t, s, "Latest user decision: yes, go with option A", `Next: The user's agreement is recorded ("yes, go with option A"). Don't ask again`)
	// A routine item gets no Reviewer, and its ledger line doesn't claim one.
	r, err := e.Start(ctx, StartInput{Project: repo, Request: "Add a tiny helper script", Mode: "build", Risk: "routine", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r, "independent Reviewer") {
		t.Fatalf("routine ledger line:\n%s", r)
	}
}

// Debug names systematic-debugging; a skill reached through a symlink is not offered,
// since Antigravity can't load it; a missing skill is left out of the line.
func TestBriefingSkillPaths(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, home := shopRepo(t), t.TempDir()
	real := t.TempDir()
	write(t, real, "systematic-debugging/SKILL.md", "---\nname: systematic-debugging\ndescription: x\n---\n")
	sh(t, repo, "mkdir -p .agents/skills && ln -s "+filepath.Join(real, "systematic-debugging")+" .agents/skills/systematic-debugging")
	e := newEngine(t, home)
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "Total is wrong", Mode: "debug", Risk: "routine", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b, real) {
		t.Fatalf("a symlinked skill must not be offered:\n%s", b)
	}
	cfg := filepath.Join(home, "cfg")
	t.Setenv("HOME", cfg)
	write(t, cfg, ".gemini/config/skills/systematic-debugging/SKILL.md", "---\nname: systematic-debugging\ndescription: x\n---\n")
	b, err = e.Start(ctx, StartInput{Project: repo, Request: "Total is wrong again", Mode: "debug", Risk: "routine", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b, "Skills for this step: systematic-debugging ("+filepath.Join(cfg, ".gemini/config/skills/systematic-debugging/SKILL.md")+")") {
		t.Fatalf("global skill path:\n%s", b)
	}
}

// A new item lists at most 3 other open items from the last 7 days and counts the rest.
func TestBriefingRecentOpenItems(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	base := time.Now()
	for i := 0; i < 5; i++ {
		e.Now = func() time.Time { return base.Add(-time.Duration(10-i) * 24 * time.Hour) }
		if i >= 2 {
			e.Now = func() time.Time { return base.Add(-time.Duration(i) * time.Hour) }
		}
		if _, err := e.Start(ctx, StartInput{Project: repo, Request: "task " + itoa(i), Mode: "answer", Risk: "routine", Reason: "r"}); err != nil {
			t.Fatal(err)
		}
	}
	e.Now = time.Now
	b, err := e.Start(ctx, StartInput{Project: repo, Request: "task new", Mode: "answer", Risk: "routine", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"task 2", "task 3", "task 4"} {
		if !strings.Contains(b, want) {
			t.Fatalf("recent item %q missing:\n%s", want, b)
		}
	}
	if strings.Contains(b, "task 0") || strings.Contains(b, "task 1") {
		t.Fatalf("items older than 7 days are only counted:\n%s", b)
	}
	if !strings.Contains(b, "2 older") {
		t.Fatalf("older count missing:\n%s", b)
	}
}

// PreInvocation injects again only when its note changes; an empty 0.2.6 marker counts
// as already notified.
func TestHookPreInvocationReinjectsOnChange(t *testing.T) {
	t.Parallel()
	repo, home := shopRepo(t), t.TempDir()
	e := newEngine(t, home)
	in := func(conv string) string {
		return string(e.Hook(ctx, "PreInvocation", hookIn(t, map[string]any{"conversationId": conv, "rootConversationId": conv, "cwd": repo})))
	}
	item := start(t, e, repo, "build", "routine")
	if out := in("a"); !strings.Contains(out, item) {
		t.Fatal(out)
	}
	if in("a") != "{}\n" {
		t.Fatal("unchanged note: nothing injected")
	}
	crit(t, e, item)
	write(t, repo, "price_test.go", "package shop\n")
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "blocker", Text: "waiting on the user"}); err != nil {
		t.Fatal(err)
	}
	if out := in("a"); !strings.Contains(out, "blocked") {
		t.Fatalf("a changed status injects again: %s", out)
	}
	if in("a") != "{}\n" {
		t.Fatal("and then stays quiet")
	}
	// A 0.2.6 marker (empty file) is honoured.
	marker := filepath.Join(e.hooksDir(), "notified", rootKey(pidOf(t, e, repo)+"-old"))
	write(t, filepath.Dir(marker), filepath.Base(marker), "")
	if in("old") != "{}\n" {
		t.Fatal("a 0.2.6 marker means already notified")
	}
}

func pidOf(t *testing.T, e *Engine, repo string) string {
	t.Helper()
	_, pid, _, err := e.ensureProject(ctx, repo, false)
	if err != nil {
		t.Fatal(err)
	}
	return pid
}
