package engine

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/spec"
)

// 0.3.5 fix: a client that can't send objects in an array may send each element, or the
// whole array, as a JSON string. Both decode; unknown fields are still refused.
func TestM35StrictJSONAcceptsEncodedElements(t *testing.T) {
	want := []spec.DoneCheck{{Name: "test", Command: "flutter test"}, {Name: "lint", Command: "flutter analyze"}}
	for _, raw := range []string{
		`[{"name":"test","command":"flutter test"},{"name":"lint","command":"flutter analyze"}]`,
		`["{\"name\":\"test\",\"command\":\"flutter test\"}","{\"name\":\"lint\",\"command\":\"flutter analyze\"}"]`,
		`"[{\"name\":\"test\",\"command\":\"flutter test\"},{\"name\":\"lint\",\"command\":\"flutter analyze\"}]"`,
	} {
		var got []spec.DoneCheck
		if err := strictJSON(json.RawMessage(raw), &got); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
			t.Fatalf("%s: got %+v", raw, got)
		}
	}
	for _, raw := range []string{`["{\"name\":\"t\",\"command\":\"x\",\"bogus\":1}"]`, `[true]`, `"not json"`} {
		var got []spec.DoneCheck
		if err := strictJSON(json.RawMessage(raw), &got); err == nil {
			t.Fatalf("%s: accepted %+v", raw, got)
		}
	}
}

// 0.3.5 fix: `ship record` run through ship_run was refused because the MCP session
// held the item's lease. ship_run now hands its session to the command
// (SHIP_SESSION), and a CLI with that session writes as the same holder.
func TestM35RunHandsItsSessionToTheCommand(t *testing.T) {
	repo, home := fixture(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "build", "routine")
	out := run(t, e, item, `echo "session=$SHIP_SESSION"`, "explore", "")
	if !strings.Contains(out.Tail, "session="+e.Session) {
		t.Fatalf("command didn't get the session:\n%s", out.Tail)
	}
	// The same session from another process (the CLI) records while e holds the lease.
	cli := New(home, "lead")
	cli.Session = e.Session
	if _, err := cli.Record(ctx, RecordInput{Item: item, Kind: "note", Text: "from ship record"}); err != nil {
		t.Fatalf("same session refused: %v", err)
	}
	// Any other session is still refused.
	other := New(home, "lead")
	var held *record.LeaseHeldError
	if _, err := other.Record(ctx, RecordInput{Item: item, Kind: "note", Text: "x"}); !errors.As(err, &held) {
		t.Fatalf("other session: %v", err)
	}
	// And e keeps writing after the CLI did.
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "note", Text: "back in MCP"}); err != nil {
		t.Fatalf("holder after CLI write: %v", err)
	}
}

// 0.3.5 fix: a Builder whose check writes tool output (.dart_tool/, build/) and a
// lockfile is accepted: the output is ignored, and the lockfile belongs to the task
// that writes its manifest. Another task's stray lockfile is still refused.
func TestM35BuilderReportIgnoresToolOutput(t *testing.T) {
	repo, home := crewRepo(t), t.TempDir()
	e := newEngine(t, home)
	item := start(t, e, repo, "build", "standard")
	tasks := []Task{
		{ID: "t1", Title: "Scaffold", Criteria: []string{"AC1"}, Writes: []string{"a.txt", "pubspec.yaml"}},
		{ID: "t2", Title: "Beta", Criteria: []string{"AC2"}, Writes: []string{"b.txt"}},
	}
	if _, err := e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: crewCriteria(), Tasks: tasks}); err != nil {
		t.Fatal(err)
	}
	pk := issuePackets(t, e, item)
	b := New(home, ActorBuilder)
	tool := func(wt string) { // what `flutter test` leaves behind
		for f, s := range map[string]string{".dart_tool/package_config.json": "{}", "build/unit_test_assets/x": "gen", "pubspec.lock": "packages: {}\n"} {
			write(t, wt, f, s)
		}
	}
	p := pk["t1"]
	wt := taskWorktree(repo, item, "t1")
	b.BuilderPacket(ctx, p)
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC1", Purpose: "red"})
	b.BuilderWrite(ctx, p, "pubspec.yaml", "name: app\n")
	b.BuilderWrite(ctx, p, "a.txt", "alpha\n")
	tool(wt)
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC1"})
	write(t, wt, ".dart_tool/package_config.json", `{"changed":true}`) // the cache moves on after the run
	out, err := b.BuilderReport(ctx, BuilderReportInput{Packet: p, Summary: "scaffold"})
	if err != nil || !strings.Contains(out, "Report accepted for t1") {
		t.Fatalf("t1: %s %v", out, err)
	}
	h, _ := e.open(item, false, false)
	if got := strings.Join(h.st.Crew.Current("t1").Report.Files, ","); got != "a.txt,pubspec.lock,pubspec.yaml" {
		t.Fatalf("t1 files %s", got)
	}

	p = pk["t2"]
	wt = taskWorktree(repo, item, "t2")
	b.BuilderPacket(ctx, p)
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC2", Purpose: "red"})
	b.BuilderWrite(ctx, p, "b.txt", "beta\n")
	write(t, wt, ".dart_tool/package_config.json", "{}")
	write(t, wt, "pubspec.lock", "packages: {}\n")
	b.BuilderRun(ctx, BuilderRunInput{Packet: p, Criterion: "AC2"})
	if _, err := b.BuilderReport(ctx, BuilderReportInput{Packet: p, Summary: "beta"}); err == nil || !strings.Contains(err.Error(), "Files outside this task: pubspec.lock") || strings.Contains(err.Error(), ".dart_tool") {
		t.Fatalf("t2: %v", err)
	}
}

// 0.3.5 fix: on ship-bench, ship_start(spec) said "3/3 parts done, verified" after a
// commit had deleted the app, and the Lead told the user it was built. A complete spec
// whose files are gone from the checkout says so and names the commit that removed them.
func TestM35CompleteSpecNoticesDeletedCode(t *testing.T) {
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	for _, id := range []string{"p1", "p2", "p3"} {
		b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
		if err != nil {
			t.Fatal(err)
		}
		item := reItem.FindString(b)
		write(t, repo, "src/"+id+".txt", id+"\n")
		if r := verifyPart(t, e, item); r.Status != StVerified && r.Status != StChecked {
			t.Fatalf("%s: %+v", id, r)
		}
	}
	sh(t, repo, "git add -A && git commit -qm 'build the shop'")
	msg, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil || !strings.Contains(msg, "spec is complete") || strings.Contains(msg, "missing") {
		t.Fatalf("intact: %v\n%s", err, msg)
	}
	sh(t, repo, "git rm -q -r src && git commit -qm 'chore: start over'")
	msg, err = e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"3/3 parts done", "3 of the 3 files", "src/p1.txt", "chore: start over", "replan=true) and new part ids"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("missing %q in:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "Tell the user what was built") {
		t.Fatalf("still reports it as built:\n%s", msg)
	}
}
