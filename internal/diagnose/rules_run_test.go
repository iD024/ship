package diagnose

import (
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/trace"
)

var t310 = time.Date(2026, 12, 20, 18, 34, 0, 0, time.UTC)

func at310(min int) time.Time { return t310.Add(time.Duration(min) * time.Minute) }

// spoiled is the run the new rules were written for, cut down: P1 deadlocked, P4's commit
// lost in a crash, P12 verified without a commit, and an owner kept at the terminal.
func spoiled() *Input {
	return &Input{
		Now: at310(3000), From: at310(0), To: at310(3000),
		Items: []Item{
			{ID: "it_1", Part: "P1", Role: "part", Status: "cancelled", Created: at310(0), Updated: at310(13), Builds: []Build{
				{TS: at310(0), Task: "T1", By: "lead"}, {TS: at310(1), Task: "T1", By: "lead", Done: true},
				{TS: at310(6), Task: "T1", By: "builders", Packet: "tk_1", Ref: "it_1/events.jsonl#60"}}},
			{ID: "it_3", Part: "P3", Role: "part", Status: "verified", Finished: true, Commits: true, Commit: "225035a7bb", Committed: at310(15), Created: at310(14), Updated: at310(15)},
			{ID: "it_4", Part: "P4", Role: "part", Status: "verified", Finished: true, Commits: true, Commit: "38548082aa", Committed: at310(30), Created: at310(20), Updated: at310(30)},
			{ID: "it_5", Part: "P5", Role: "part", Status: "verified", Finished: true, Commits: true, NoChange: true, Created: at310(31), Updated: at310(32)},
			{ID: "it_12", Part: "P12", Role: "part", Status: "verified", Finished: true, Commits: true, Created: at310(2990), Updated: at310(2999)},
		},
		Decisions: []Decision{
			{TS: at310(4), Item: "it_1", Part: "P1", What: "waive red:AC2", Why: "Built and passing", Ref: "it_1/events.jsonl#40"},
			{TS: at310(4), Item: "it_1", Part: "P1", What: "waive red:AC3", Why: "Built and passing", Ref: "it_1/events.jsonl#42"},
			{TS: at310(8), Item: "it_1", Part: "P1", NoEffect: true},
			{TS: at310(9), Item: "it_1", Part: "P1", NoEffect: true, What: "go-solo", Why: "this item has no crew"},
			{TS: at310(13), Item: "it_1", Part: "P1", What: "cancel", Why: "Stuck"},
			{TS: at310(35), Item: "it_4", Part: "P4", What: "go-solo", Why: "Go solo and build", Chat: true},
		},
		Unreadable: []Unreadable{{Item: "it_4", Part: "P4", What: "the branch ship/spec", Err: "ship/spec can't be read (git object 3854808200 is damaged or missing)"}},
		Damage: []Damage{
			{File: "trace.jsonl", Bytes: 1587, Before: at310(31), After: at310(2900)},
			{File: "meter.jsonl", Bytes: 300, Before: at310(30), After: at310(2901)},
			{File: "it_4/calls.jsonl", Bytes: 72, Before: at310(29)}, // nothing was written to it since
		},
	}
}

func oneFinding(t *testing.T, in *Input, rule int, want ...string) Finding {
	t.Helper()
	fs := findRule(Diagnose(in), rule)
	if len(fs) != 1 {
		t.Fatalf("rule %d: %d findings: %+v", rule, len(fs), fs)
	}
	complete(t, fs[0])
	all := fs[0].What + "\n" + strings.Join(fs[0].Evidence, "\n") + "\n" + fs[0].Next
	for _, w := range want {
		if !strings.Contains(all, w) {
			t.Fatalf("rule %d lacks %q:\n%s", rule, w, all)
		}
	}
	return fs[0]
}

func TestM310DecisionsRule(t *testing.T) {
	f := oneFinding(t, spoiled(), 14, "3 times in the terminal", "once in chat", "waive red:AC2", "Built and passing", "cancel", "Go solo and build")
	if strings.Contains(strings.Join(f.Evidence, "\n"), "no crew") {
		t.Fatal("a refused command is not a decision")
	}
	in := spoiled()
	in.Decisions = nil
	if fs := findRule(Diagnose(in), 14); len(fs) != 0 {
		t.Fatalf("no decisions, no finding: %+v", fs)
	}
}

func TestM310WhoBuildsRule(t *testing.T) {
	oneFinding(t, spoiled(), 15, "P1", "T1", "already built", "tk_1")
	in := spoiled()
	in.Items = []Item{{ID: "it_2", Part: "P2", Role: "part", Builds: []Build{ // two tasks, each built once by one kind
		{TS: at310(1), Task: "T1", By: "lead"}, {TS: at310(2), Task: "T1", By: "lead", Done: true}, {TS: at310(3), Task: "T2", By: "builders", Packet: "tk_2"}, {TS: at310(4), Task: "T2", By: "builders", Packet: "tk_3"}}}}
	if fs := findRule(Diagnose(in), 15); len(fs) != 0 {
		t.Fatalf("a part of the Lead's and the Builders' tasks is no change: %+v", fs)
	}
	// The owner asked for it: it is in their decisions, not a fault.
	in.Items[0].Builds = append(in.Items[0].Builds, Build{TS: at310(6), Task: "T2", By: "lead"})
	in.Decisions = []Decision{{TS: at310(5), Item: "it_2", Part: "P2", What: "go-solo"}}
	if fs := findRule(Diagnose(in), 15); len(fs) != 0 {
		t.Fatalf("%+v", fs)
	}
}

func TestM310SoloNotHonouredRule(t *testing.T) {
	oneFinding(t, spoiled(), 16, "2 commands", "P1", "go-solo", "this item has no crew")
	in := spoiled()
	in.Decisions = []Decision{{TS: at310(5), Item: "it_1", Part: "P1", What: "go-solo"}} // accepted, and a Builder starts at 6
	oneFinding(t, in, 16, "tk_1", "go-solo")
	in.Decisions[0].TS = at310(7)
	if fs := findRule(Diagnose(in), 16); len(fs) != 0 {
		t.Fatalf("honoured: %+v", fs)
	}
	in.Decisions = []Decision{{TS: at310(5), Item: "it_1", Part: "P1", NoEffect: true, What: "waive red:AC9", Why: "not a criterion"}}
	if fs := findRule(Diagnose(in), 16); len(fs) != 0 {
		t.Fatalf("one other refused command is no finding: %+v", fs)
	}
}

func TestM310UncommittedPartRule(t *testing.T) {
	f := oneFinding(t, spoiled(), 17, "P12", "it_12")
	if strings.Contains(f.What, "P4") || strings.Contains(f.What, "P5") {
		t.Fatalf("P4 has a commit and P5 changed nothing: %s", f.What)
	}
}

func TestM310UnreadableRule(t *testing.T) {
	oneFinding(t, spoiled(), 18, "ship/spec", "3854808200")
}

func TestM310CrashRule(t *testing.T) {
	f := oneFinding(t, spoiled(), 19, "trace.jsonl", "meter.jsonl", "calls.jsonl", "1587", "nothing since", "P4", "38548082")
	if text := f.What + strings.Join(f.Evidence, ""); strings.Contains(text, "P12") || strings.Contains(text, "P3") {
		t.Fatalf("P12 came after the crash, P3 long before: %+v", f)
	}
	in := spoiled()
	in.Damage = nil
	if fs := findRule(Diagnose(in), 19); len(fs) != 0 {
		t.Fatalf("%+v", fs)
	}
	in.Lines = []Line{{Line: trace.Line{TS: at310(40), Kind: "git", Event: "repaired", Item: "it_4", Text: "SHIP rebuilt the commit of P4"}}}
	oneFinding(t, in, 19, "rebuilt the commit of P4")
}

// Lines from several processes can be out of order around the damage; the rule must still end.
func TestM310CrashRuleEndsOnOddTimes(t *testing.T) {
	done := make(chan int, 1)
	go func() {
		done <- len(rule19Crash(&Input{Damage: []Damage{{File: "a", Bytes: 1, Before: at310(9), After: at310(3)}, {File: "b", Bytes: 1, Before: at310(5)}, {File: "c", Bytes: 1}}}))
	}()
	select {
	case n := <-done:
		if n == 0 {
			t.Fatal("no finding")
		}
	case <-time.After(5 * time.Second):
		panic("rule 19 doesn't end")
	}
}

// Lost work and the owner's decisions come before slow calls, whatever their numbers.
func TestM310NewRulesComeFirst(t *testing.T) {
	in := spoiled()
	in.Lines = append(in.Lines, Line{Line: trace.Line{TS: at310(2), Kind: "call", Method: "tools/call", Tool: "ship_next", MS: 60000}})
	fs := Diagnose(in)
	slow, last := -1, -1
	for i, f := range fs {
		if f.Rule == 10 && slow < 0 {
			slow = i
		}
		if f.Rule >= 14 {
			last = i
		}
	}
	if slow < 0 || last < 0 || last > slow {
		t.Fatalf("slow call at %d, last new finding at %d", slow, last)
	}
	if fs[0].Rule != 17 && fs[0].Rule != 18 {
		t.Fatalf("lost work first, got rule %d", fs[0].Rule)
	}
}

// Three criteria of one task have the same failing test, written first: that is the plan.
func TestM310PlannedFailingRunsAreNoFinding(t *testing.T) {
	in := &Input{Now: at310(10), To: at310(10)}
	runs := func(purpose string) {
		in.Failures, in.Lines = nil, nil
		for i, id := range []string{"run_1", "run_2", "run_3", "run_4"} {
			in.Lines = append(in.Lines, Line{Line: trace.Line{TS: at310(i), Kind: "run", Event: "end", Item: "it_1", RunID: id, Command: "node --test a.test.js", Purpose: purpose, Error: true}})
			in.Failures = append(in.Failures, Failure{Item: "it_1", RunID: id, Command: "node --test a.test.js", Criterion: "AC1", Purpose: purpose, Exit: 1, TS: at310(i), Tail: "Error: Cannot find module site/js/other.js"})
		}
		in.Packets = map[string]Packet{"tk_2": {ID: "tk_2", Item: "it_1", Task: "T2", Attempt: 2, Reason: "retry", Fix: "The first attempt missed its deadline, start it again with the files as they are.", Writes: []string{"site/js/money.js"}, Created: at310(9)}}
	}
	runs("red")
	for _, rule := range []int{4, 7} {
		if fs := findRule(Diagnose(in), rule); len(fs) != 0 {
			t.Errorf("rule %d on planned failing runs: %+v", rule, fs)
		}
	}
	runs("green")
	for _, rule := range []int{4, 7} {
		if fs := findRule(Diagnose(in), rule); len(fs) == 0 {
			t.Errorf("rule %d must still see checks that should pass", rule)
		}
	}
}

func TestM310FailedReportsRule(t *testing.T) {
	git := "committing your worktree failed: fatal: pathspec ':(exclude)source/photos' is beyond a symbolic link"
	in := &Input{Now: at310(60), To: at310(60), Reports: []Report{
		{TS: at310(1), Item: "it_3", Part: "P3", Task: "T3", Packet: "tk_3", Role: "builder", Err: git, Ref: "it_3/events.jsonl#9"},
		{TS: at310(2), Item: "it_3", Part: "P3", Task: "T4", Packet: "tk_4", Role: "builder", Err: git, Later: at310(5)},
	}}
	f := oneFinding(t, in, 20, "T3", "T4", "beyond a symbolic link", "it_3/events.jsonl#9", "went through at", "say continue")
	if !strings.Contains(f.What, "2 reports") || !strings.Contains(f.What, git) {
		t.Fatalf("%s", f.What)
	}
	// The work was refused: the Builder's to fix, and only worth a word if that never happened.
	in.Reports = []Report{
		{TS: at310(1), Item: "it_3", Part: "P3", Task: "T3", Packet: "tk_3", Role: "builder", Err: "AC1 has no GREEN", Refused: true, Later: at310(3)},
		{TS: at310(2), Item: "it_3", Part: "P3", Packet: "rv_1", Role: "reviewer", Err: "finding 1: no quote", Later: at310(4)},
	}
	if fs := findRule(Diagnose(in), 20); len(fs) != 0 {
		t.Fatalf("put right by the subagent itself: %+v", fs)
	}
	in.Reports[0].Later, in.Reports[1].Later = time.Time{}, time.Time{}
	fs := findRule(Diagnose(in), 20)
	if len(fs) != 2 || !strings.Contains(fs[0].What+fs[1].What, "finding 1: no quote") || !strings.Contains(fs[0].What+fs[1].What, "AC1 has no GREEN") {
		t.Fatalf("%+v", fs)
	}
}
