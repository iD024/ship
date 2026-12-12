package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// M3 Day 8: the briefing's crew line, the charter's team limits and the handoff's
// crew block.
func TestBriefingCrewLine(t *testing.T) {
	e := newEngine(t, t.TempDir())
	brief := func(repo string) string {
		t.Helper()
		b, err := e.Start(ctx, StartInput{Project: repo, Request: "two parts", Mode: "build", Risk: "standard", Reason: "callers"})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	// Not opted in: no line at all.
	if b := brief(crewRepo(t)); strings.Contains(b, "Crew:") {
		t.Fatalf("a repo without SHIP's roles got a crew line:\n%s", b)
	}
	// Opted in by 0.2.x (Reviewer only): unavailable, with the fix.
	r := crewRepo(t)
	write(t, r, ".agents/agents/ship-reviewer.md", "x")
	if b := brief(r); !strings.Contains(b, "Crew: unavailable (the Builder role isn't installed; the user runs `ship connect antigravity --project "+r+"`)") {
		t.Fatalf("reviewer only:\n%s", b)
	}
	// Opted in by 0.3.0: available, with the cost.
	r = crewRepoWithRole(t)
	if b := brief(r); !strings.Contains(b, "Crew: available for 2+ independent tasks writing 4+ files (up to 2 Builders at once") {
		t.Fatalf("available:\n%s", b)
	}
	// parallel off.
	r = crewRepoWithRole(t)
	write(t, r, ".ship/charter.json", `{"schema":"ship.charter/1","team":{"parallel":"off"}}`)
	if b := brief(r); !strings.Contains(b, "Crew: off (team.parallel is off)") {
		t.Fatalf("off:\n%s", b)
	}
	if b := func() string {
		b, _ := e.Start(ctx, StartInput{Project: crewRepoWithRole(t), Request: "q", Mode: "answer", Risk: "routine", Reason: "q"})
		return b
	}(); strings.Contains(b, "Crew:") {
		t.Fatalf("answer mode got a crew line:\n%s", b)
	}
}

// Raising max_builders to 3 after the item started blocks work until the owner
// approves the charter; then the plan lays out three to a wave.
func TestCrewMaxBuildersNeedsApproval(t *testing.T) {
	repo := crewRepoWithRole(t)
	write(t, repo, "e.txt", "old\n")
	write(t, repo, "f.txt", "old\n")
	sh(t, repo, "git add -A && git commit -qm more")
	e := newEngine(t, t.TempDir())
	item := start(t, e, repo, "build", "standard")
	h, _ := e.open(item, false, false)
	b, _ := os.ReadFile(filepath.Join(repo, ".ship", "charter.json"))
	charter := strings.Replace(string(b), "{", `{"team":{"max_builders":3},`, 1)
	write(t, repo, ".ship/charter.json", charter)
	_ = h
	crit := append(crewCriteria(), Criterion{ID: "AC3", Expect: "e says eps", Check: "./check.sh e.txt eps", ExpectRed: true})
	tasks := append(crewTasks(), Task{ID: "t3", Title: "Eps", Criteria: []string{"AC3"}, Writes: []string{"e.txt", "f.txt"}})
	// Until approved, the approved limit (2) lays the plan out and runs are blocked.
	rec, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crit, Tasks: tasks})
	if err != nil || !strings.Contains(rec, "- Wave 1: t1 Alpha; t2 Beta\n- Wave 2: t3 Eps") || !strings.Contains(rec, "approve-charter") {
		t.Fatalf("before approval: %v\n%s", err, rec)
	}
	if run, _ := e.RunCriteria(ctx, item, "red"); !strings.Contains(run, "approve-charter") {
		t.Fatalf("runs aren't blocked: %s", run)
	}
	if _, err := e.Wave(ctx, WaveInput{Item: item}); err == nil || !strings.Contains(err.Error(), "approve-charter") {
		t.Fatalf("ship_wave isn't blocked: %v", err)
	}
	if _, err := New(e.Home, "user").Decide(ctx, item, "approve-charter", "", "three is fine"); err != nil {
		t.Fatal(err)
	}
	e.Session = "ses_after"
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crit, Tasks: tasks})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "- Wave 1: t1 Alpha; t2 Beta; t3 Eps") {
		t.Fatalf("three to a wave:\n%s", out)
	}
}

// The handoff shows the crew and each task's state.
func TestHandoffCrewBlock(t *testing.T) {
	f := newCrew(t, crewRepoWithRole(t), crewCriteria(), crewTasks())
	if hb := RenderHandoff(f.state(t), policyOf(t, f.repo)); !strings.Contains(hb, "Crew: planned, not started (ship_wave).") {
		t.Fatalf("planned:\n%s", hb)
	}
	pk := invoked(t, f.wave(t, WaveInput{}))
	f.build(t, pk["t1"], true, map[string]string{"a.txt": "alpha\n"})
	hb := RenderHandoff(f.state(t), policyOf(t, f.repo))
	for _, want := range []string{"Crew: wave 1 of 1 running.", "- t1 Alpha: reported, attempt 1 (a.txt)", "- t2 Beta: attempt 1 open (" + pk["t2"]} {
		if !strings.Contains(hb, want) {
			t.Fatalf("handoff lacks %q:\n%s", want, hb)
		}
	}
}
