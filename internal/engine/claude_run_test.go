package engine

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/journey"
	"github.com/iD024/ship/internal/spec"
)

// What the first run of 0.4.0 in Claude Code showed: a check the plan got wrong cost the
// owner two answers, the Builder a round for nothing, and the report didn't tell.

func TestAFolderIsNoArgumentOfNodeTest(t *testing.T) {
	t.Parallel()
	writes := []string{"test/list.test.js", "site/app.js"}
	for check, bad := range map[string]bool{
		"node --test test/": true, "node --test test": true, "node --test ./test": true, "node --test spec/": true,
		"node --test": false, "node --test test/list.test.js": false, `node --test "test/**/*.test.js"`: false,
		"node --test --test-reporter spec": false, "node scripts/x.mjs test/": false, "npm test": false,
	} {
		if why := folderTest(check, writes); (why != "") != bad {
			t.Errorf("%s: %q", check, why)
		}
	}
	p := spec.Plan{Parts: []spec.Part{{ID: "P1", Tasks: []spec.Task{{Writes: writes, Criteria: []spec.TaskCriterion{{ID: "AC1", Check: "node --test test/"}}}}}},
		DoneChecks: []spec.DoneCheck{{Name: "tests", Command: "node --test test/"}}}
	if l := checkCommandProblems(p); len(l) != 2 || !strings.HasPrefix(l[0], "part P1 AC1: ") || !strings.HasPrefix(l[1], "done check tests: ") {
		t.Errorf("%q", l)
	}
}

func setCheck(part int, check string) func(*spec.Plan) {
	return func(p *spec.Plan) { p.Parts[part].Tasks[0].Criteria[0].Check = check }
}

func TestOneYesCorrectsAWrongCheckEverywhere(t *testing.T) {
	t.Parallel()
	for _, role := range []bool{true, false} {
		parts := twoParts()
		parts[0]["tasks"].([]obj)[0]["criteria"] = []obj{ac("AC1", "./check.sh a.txt alhpa", 1)}
		f := newConduct(t, parallelCharter, role, parts)
		r := f.next(t, NextInput{})
		if role {
			f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
			if r = f.next(t, NextInput{}); !strings.Contains(workOf(t, f.repo, r), "BLOCKED: check") {
				t.Fatalf("%+v", r)
			}
			r = f.does(t, r, nil, "BLOCKED: check AC1 looks for a word nobody writes\n")
		} else {
			write(t, f.repo, "a.txt", "alpha\n")
			r = f.next(t, NextInput{Done: "P1"}) // the part, where the Lead builds
		}
		item := partItem(t, f, "P1")
		call := chatCall(item, "change checks")
		if !strings.Contains(r.Do+r.Next, call) {
			t.Fatalf("the Lead isn't told how a wrong check is corrected: %+v", r)
		}
		fixed := "./check.sh a.txt alpha"
		_, err := f.e.Record(ctx, RecordInput{Item: item, Kind: "criteria", Criteria: []Criterion{{ID: "AC1", Expect: "x", Check: fixed}}})
		if err == nil || !strings.Contains(err.Error(), call) {
			t.Fatalf("a check the owner approved was replaced: %v", err)
		}
		tamper(t, f.repo, func(p *spec.Plan) {
			setCheck(0, fixed)(p)
			p.DoneChecks = append(p.DoneChecks, spec.DoneCheck{Name: "both", Command: fixed})
		})
		if _, err := f.e.Next(ctx, NextInput{Project: f.repo}); err == nil || !strings.Contains(err.Error(), call) {
			t.Fatalf("changed without the owner's word: %v", err)
		}
		f.say(t, item, "change checks", "yes, correct them")
		in := NextInput{WaitS: 60}
		if !role {
			in.Done = "T1"
		}
		r = f.next(t, in)
		if st := partState(t, f, "P1"); st.Criteria[0].Check != fixed || len(st.RunChecks) != 1 || st.Status != StVerified {
			t.Fatalf("%s %+v %+v\n%+v", st.Status, st.Criteria, st.RunChecks, r)
		}
		// Only that edit was allowed.
		tamper(t, f.repo, setCheck(0, "true"))
		if _, err := f.e.Next(ctx, NextInput{Project: f.repo}); err == nil || !strings.Contains(err.Error(), "a check the owner approved") {
			t.Fatalf("%v", err)
		}
		tamper(t, f.repo, setCheck(0, fixed))
		if role {
			f.build(t, r.Invoke[0], map[string]string{"b.txt": "beta\n"})
			r = f.next(t, NextInput{WaitS: 60})
		} else {
			write(t, f.repo, "b.txt", "beta\n")
			r = f.next(t, NextInput{Done: "P2", WaitS: 60})
		}
		for _, want := range []string{"SPEC VERIFIED", "Checks changed since your yes: P1 AC1: `./check.sh a.txt alhpa` -> `" + fixed + "`", "done check both: `" + fixed + "` added"} {
			if !strings.Contains(r.Report, want) {
				t.Errorf("no %q in: %+v", want, r)
			}
		}
	}
}

// The Builder had nothing left to change after the answer: that is no idle round.
func TestAnAnsweredBuilderIsNotBlamedForChangingNothing(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, twoParts()[:1], nil)
	r := f.does(t, f.next(t, NextInput{}), map[string]string{"a.txt": "alhpa\n"}, "BLOCKED: is the check right?\n")
	if !strings.Contains(r.Do, `ref="change checks"`) {
		t.Fatalf("%+v", r)
	}
	write(t, f.repo, ".ship/runs/"+partItem(t, f, "P1")+"/P1-report.md", report("a.txt"))
	r = f.next(t, NextInput{Done: "P1"})
	if work := workOf(t, f.repo, r); r.Step != "P1 build" && !strings.Contains(work, "fix 1") || strings.Contains(r.Do+r.Ask+work, "changed nothing") {
		t.Fatalf("%+v\n%s", r, work)
	}
}

func TestHookLetsTheLeadAskTheOwner(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, false, twoParts())
	f.next(t, NextInput{})
	f.e.claudeSays(t, "PreToolUse", claudeCall("", claudeShip+"ship_next", nil, f.repo), false)
	stop := map[string]any{"session_id": "s1", "cwd": f.repo, "last_assistant_message": "I built half of it."}
	if d, _ := f.e.claudeSays(t, "Stop", stop, false); d != "block" {
		t.Fatal("the Lead stopped halfway:", d)
	}
	stop["last_assistant_message"] = "The check names a folder. May I correct it?\nSay yes and I go on."
	if d, why := f.e.claudeSays(t, "Stop", stop, false); d != "" {
		t.Fatal(d, why)
	}
}

func TestLandInTheChatAfterTheOwnersYes(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts())
	r := f.next(t, NextInput{})
	land := RecordInput{Item: partItem(t, f, "P1"), Kind: "decision", Source: "user_chat", Ref: "commit", Text: "yes, move it"}
	head := gitOut(t, f.repo, "rev-parse", "HEAD")
	if _, err := f.e.Record(ctx, land); err == nil {
		t.Fatal("landed a part that is being built")
	}
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha\n"})
	r = f.next(t, NextInput{WaitS: 60})
	f.build(t, r.Invoke[0], map[string]string{"b.txt": "beta\n"})
	r = f.next(t, NextInput{WaitS: 60})
	land.Item = partState(t, f, "P2").Item
	if r.Action != "done" || !strings.Contains(r.Next, chatCall(land.Item, "commit")) || !strings.Contains(r.Report, "Say yes here") {
		t.Fatalf("no offer: %+v", r)
	}
	// Words from before the report don't count.
	h := &heldFx{e: f.e, repo: f.repo, p2: land.Item, conv: "conv-1"}
	h.said("yes, move it", time.Now().Add(-time.Hour))
	h.hook(t, "commit", h.conv, "yes, move it", "yes, move it", true)
	if _, err := f.e.Record(ctx, land); err == nil || !strings.Contains(err.Error(), "Nothing was moved") || gitOut(t, f.repo, "rev-parse", "HEAD") != head {
		t.Fatalf("%v", err)
	}
	h.said("yes, move it", time.Now().Add(2*time.Second))
	h.hook(t, "commit", h.conv, "yes, move it", "yes, move it", true)
	write(t, f.repo, "b.txt", "beta and my edit\n")
	if _, err := f.e.Record(ctx, land); err == nil || !strings.Contains(err.Error(), "b.txt") {
		t.Fatalf("a file differs: %v", err)
	}
	write(t, f.repo, "b.txt", "beta\n")
	out, err := f.e.Record(ctx, land)
	if err != nil || !strings.Contains(out, "now points at ship/shop") || gitOut(t, f.repo, "rev-parse", "HEAD") != gitOut(t, f.repo, "rev-parse", "ship/shop") {
		t.Fatalf("%v\n%s", err, out)
	}
	if next := NextAction(partState(t, f, "P2"), f.charterOf(t), ""); strings.Contains(next, "ship commit") || !strings.Contains(next, "nothing left to commit") {
		t.Fatalf("told to commit again: %s", next)
	}
	if r = f.next(t, NextInput{}); strings.Contains(r.Next, `ref="commit"`) {
		t.Fatalf("offered again: %+v", r)
	}
}

func TestReportSaysHowToOpenTheApp(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	write(t, repo, "site/index.html", "<script src=app.js></script>")
	write(t, repo, "mod/index.html", `<script type="module" src="app.js"></script>`)
	for want, a := range map[string]*journey.App{
		"open site/index.html in a browser":                                         {Static: "site"},
		"run `python3 -m http.server -d mod 8080`, then open http://localhost:8080": {Static: "mod"},
		"run `PORT=8080 npm start`, then open http://localhost:8080":                {Start: "npm start", URL: "http://localhost:$PORT"},
		"run `npm start -- -p 8080`, then open http://localhost:8080":               {Start: "npm start -- -p $PORT", URL: "http://localhost:$PORT"},
	} {
		if got := openLine(repo, a); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if openLine(repo, nil) != "" || openLine(repo, &journey.App{Static: filepath.Join("no", "such")}) != "" {
		t.Error("nothing to open")
	}
}

// Checks that fail for one reason say it once.
func TestAFixSaysTheSameOutputOnce(t *testing.T) {
	t.Parallel()
	parts := twoParts()[:1]
	parts[0]["accept"] = []string{"Items can be added", "Items stay"}
	parts[0]["tasks"] = []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./lint.sh", 1), ac("AC2", "./lint.sh again", 2))}
	f := newConduct(t, autoCharter, true, parts)
	r := f.does(t, f.next(t, NextInput{}), map[string]string{"a.txt": "alpha\n"}, report("a.txt"))
	work := workOf(t, f.repo, r)
	if n := strings.Count(work, "lint: a.txt must say fixed"); n != 1 || !strings.Contains(work, "AC2") {
		t.Fatalf("%d times:\n%s", n, work)
	}
	// Both accounts of the work reach the owner.
	write(t, f.repo, "a.txt", "fixed\n")
	write(t, f.repo, ".ship/runs/"+partItem(t, f, "P1")+"/P1-report.md", strings.Replace(report("a.txt"), "## Risks\nnone", "## Risks\nslow lists", 1))
	r = f.next(t, NextInput{Done: "P1", Disclosures: "AC2 repeats AC1"})
	if r.Action != "done" || !strings.Contains(r.Report, "slow lists") || !strings.Contains(r.Report, "AC2 repeats AC1") {
		t.Fatalf("%+v", r)
	}
}
