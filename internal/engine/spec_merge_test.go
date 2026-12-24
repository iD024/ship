package engine

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestM39IntakeRecordsValidAndRefusesOnlyBad(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	good := crewPart()
	noWrites := obj{"id": "P2", "title": "Checkout", "goal": "Pay", "sections": []string{"S4"}, "accept": []string{"Pay by card"},
		"tasks": []obj{ptask("T3", "Pay", nil, ac("AC3", "true", 1))}}
	gaps := []obj{
		{"id": "G1", "kind": "data_storage", "text": "where are carts kept", "recommended": "memory"},
		{"id": "G2", "kind": "state", "text": "empty cart", "recommended": "hint"},
		{"id": "G3", "kind": "state", "text": "", "recommended": "x"},
	}
	// One call: a good part, a part with empty writes, and three gaps (one near-miss, one bad).
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Parts: rawJSON(t, []obj{good, noWrites}), Gaps: rawJSON(t, gaps)})
	if err != nil {
		t.Fatalf("a refusal is a normal result: %v", err)
	}
	for _, want := range []string{"NOT RECORDED", "part P2", "writes is empty", `"writes":["src/cart.ts"]`, "gap G3", "Example:", `kind "data_storage" is not allowed; recorded as "data"`} {
		if !strings.Contains(out, want) {
			t.Errorf("reply lacks %q:\n%s", want, out)
		}
	}
	st := stateOf(t, e, item)
	if len(st.SpecPlan.Parts) != 1 || st.SpecPlan.Parts[0].ID != "P1" || len(st.SpecPlan.Gaps) != 2 {
		t.Fatalf("the valid elements are recorded, the bad ones not: %+v", st.SpecPlan)
	}
	if st.SpecPlan.Gaps[0].Kind != "data" {
		t.Fatalf("data_storage maps to data: %+v", st.SpecPlan.Gaps)
	}
	// Second call fixes the rejected elements.
	noWrites["tasks"] = []obj{ptask("T3", "Pay", []string{"pay.txt"}, ac("AC3", "true", 1))}
	out, err = e.Record(ctx, RecordInput{Item: item, Kind: "spec", Parts: rawJSON(t, []obj{noWrites}), Gaps: rawJSON(t, []obj{{"id": "G3", "kind": "other", "text": "fixed"}})})
	if err != nil || strings.Contains(out, "NOT RECORDED") {
		t.Fatalf("fix: %v\n%s", err, out)
	}
	st = stateOf(t, e, item)
	if len(st.SpecPlan.Parts) != 2 || len(st.SpecPlan.Gaps) != 3 {
		t.Fatalf("after the fix: %+v", st.SpecPlan)
	}
}

func TestM39UnknownGapKindBecomesOtherAndKeepsWord(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "gap", Gaps: rawJSON(t, []obj{{"id": "G1", "kind": "wording", "text": "unclear line"}})})
	if err != nil || !strings.Contains(out, `recorded as "other"`) {
		t.Fatalf("%v %s", err, out)
	}
	g := stateOf(t, e, item).SpecPlan.Gaps
	if len(g) != 1 || g[0].Kind != "other" || !strings.Contains(g[0].Text, "wording") {
		t.Fatalf("%+v", g)
	}
}

func TestM39NothingValidRecordsNothingAndSaysSo(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	before := stateOf(t, e, item).SpecEditSeq
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "spec", Parts: json.RawMessage(`[{"id":"P1","bogus":1},{"id":"X","title":"t"}]`)})
	if err != nil || !strings.HasPrefix(out, "NOT RECORDED") || !strings.Contains(out, "part P1") || !strings.Contains(out, "part X") {
		t.Fatalf("%v\n%s", err, out)
	}
	if stateOf(t, e, item).SpecEditSeq != before {
		t.Fatal("nothing was recorded, so no event")
	}
}

func TestM39IntakeReplayStudySiteStyleInTwoCalls(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	bad := obj{"id": "P2", "title": "Checkout", "goal": "Pay", "sections": []string{"S4"}, "accept": []string{"Pay by card"},
		"tasks": []obj{ptask("T3", "Pay", []string{}, ac("AC3", "true", 1))}}
	calls := 0
	rec := func(in RecordInput) string {
		calls++
		in.Item = item
		out, err := e.Record(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	rec(RecordInput{Kind: "plan", Parts: rawJSON(t, []obj{crewPart(), bad}), Gaps: rawJSON(t, []obj{{"id": "G1", "kind": "data_storage", "text": "storage"}}), Context: []string{"S2"}})
	bad["tasks"] = []obj{ptask("T3", "Pay", []string{"pay.txt"}, ac("AC3", "true", 1))}
	rec(RecordInput{Kind: "plan", Parts: rawJSON(t, []obj{bad})})
	st := stateOf(t, e, item)
	if calls > 2 || len(st.SpecPlan.Parts) != 2 || len(st.SpecPlan.Gaps) != 1 {
		t.Fatalf("calls %d plan %+v", calls, st.SpecPlan)
	}
}

func TestM39PlanFileTakesWholePlan(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	file := rawJSON(t, obj{"parts": []obj{crewPart()}, "context": []string{"S2"}, "gaps": []obj{{"id": "G1", "kind": "state", "text": "empty"}}, "constraints": []string{"Go only"}})
	write(t, repo, "docs/ship/plan.json", string(file))
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", File: "docs/ship/plan.json"})
	if err != nil || strings.Contains(out, "NOT RECORDED") {
		t.Fatalf("%v\n%s", err, out)
	}
	p := stateOf(t, e, item).SpecPlan
	if len(p.Parts) != 1 || len(p.Gaps) != 1 || len(p.Constraints) != 1 {
		t.Fatalf("%+v", p)
	}
}

func TestM39IntakeMayWriteOnlyDocsShipJSON(t *testing.T) {
	t.Parallel()
	root := "/repo"
	for path, want := range map[string]bool{
		"docs/ship/plan.json": true, "/repo/docs/ship/plan.json": true, "docs/ship/plan.md": false, "docs/ship/x/plan.json": false,
		"src/a.json": false, "../docs/ship/plan.json": false, "docs/ship/.json": false,
	} {
		if got := intakeWritablePath(root, path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

func TestM39GuardLetsIntakeWriteItsPlanFileOnly(t *testing.T) {
	t.Parallel()
	repo := partsRepo(t, parallelCharter, true)
	e := newEngine(t, t.TempDir())
	specIntake(t, e, repo)
	writeHooks(t, repo)
	call := tool("c", "c", "call_mcp_tool", map[string]any{"ServerName": "ship", "ToolName": "ship_start", "Arguments": map[string]any{"mode": "answer"}}, repo)
	if d, _ := decision(t, e.Hook(ctx, "PreToolUse", hookIn(t, call))); d != "allow" {
		t.Fatal(d)
	}
	for path, want := range map[string]string{"docs/ship/plan.json": "allow", filepath.Join(repo, "docs/ship/plan.json"): "allow", "src/a.go": "deny", "docs/ship/plan.md": "deny", ".ship/charter.json": "deny"} {
		d, why := decision(t, e.Hook(ctx, "PreToolUse", hookIn(t, tool("c", "c", "write_file", map[string]any{"TargetFile": path}, repo))))
		if d != want {
			t.Errorf("%s: %s %s", path, d, why)
		}
	}
}
