package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// One Builder per part, which reads its work from a file and edits the checkout itself.

var reWorkFile = regexp.MustCompile("^Read `(\\.ship/runs/it_[0-9A-Z]+/P[0-9]+-(?:task|fix)[0-9]*\\.md)` and do it\\.$")

// handed is the file a result hands to the Builder.
func (f *conductFx) handed(t *testing.T, r NextResult) (path, text string) {
	t.Helper()
	if r.Action != "invoke" || len(r.Invoke) != 1 || r.Invoke[0].Agent != "ship-builder" {
		t.Fatalf("no Builder is started: %+v", r)
	}
	m := reWorkFile.FindStringSubmatch(r.Invoke[0].Message)
	if m == nil {
		t.Fatalf("message %q", r.Invoke[0].Message)
	}
	b, err := os.ReadFile(filepath.Join(f.repo, m[1]))
	if err != nil {
		t.Fatal(err)
	}
	brief(t, r)
	return m[1], string(b)
}

// brief: whatever happened, the Lead reads a few lines.
func brief(t *testing.T, r NextResult) {
	t.Helper()
	if b, _ := json.Marshal(r); len(b) >= 500 {
		t.Fatalf("the Lead gets %d characters: %s", len(b), b)
	}
}

// does is a scripted Builder: it writes files in the checkout, then its report.
func (f *conductFx) does(t *testing.T, r NextResult, files map[string]string, report string) NextResult {
	t.Helper()
	path, _ := f.handed(t, r)
	for p, c := range files {
		write(t, f.repo, p, c)
	}
	part, _, _ := strings.Cut(filepath.Base(path), "-")
	if report != "" {
		write(t, f.repo, filepath.Join(filepath.Dir(path), part+"-report.md"), report)
	}
	return f.next(t, NextInput{Done: part})
}

func report(files ...string) string {
	return "DONE\n\n## Files\n- " + strings.Join(files, "\n- ") + "\n\n## Skipped\nnone\n\n## Risks\nnone\n"
}

func TestM40TaskFileHoldsThisPartOnly(t *testing.T) {
	t.Parallel()
	parts := twoParts()
	parts[0]["tasks"].([]obj)[0]["produces"] = []string{"a.txt:alpha"}
	parts[1]["tasks"].([]obj)[0]["consumes"] = []string{"a.txt:alpha"}
	f := newConductWith(t, autoCharter, true, parts, nil)
	r := f.next(t, NextInput{})
	path, one := f.handed(t, r)
	if !strings.HasSuffix(path, "/P1-task.md") || strings.Contains(one, "Pay by card") || strings.Contains(one, "b.txt") {
		t.Fatalf("%s holds more than P1:\n%s", path, one)
	}
	for _, w := range []string{"Items can be added", "./check.sh a.txt alpha", "a.txt:alpha", "P1-report.md", "DONE", "BLOCKED", "How to build"} {
		if !strings.Contains(one, w) {
			t.Fatalf("%q is missing:\n%s", w, one)
		}
	}
	for _, w := range []string{"ship_run", "ship_packet", "ship_write", "Worktree", "tk_"} {
		if strings.Contains(one, w) {
			t.Fatalf("a Builder has no SHIP tools, but reads %q:\n%s", w, one)
		}
	}
	if out := gitOut(t, f.repo, "status", "--porcelain"); strings.Contains(out, ".ship/runs") {
		t.Fatalf("git sees the task file: %s", out)
	}
	r = f.does(t, r, map[string]string{"a.txt": "alpha\n"}, report("a.txt"))
	path, two := f.handed(t, r)
	if !strings.HasSuffix(path, "/P2-task.md") || !strings.Contains(two, "a.txt:alpha") || !strings.Contains(two, "Pay by card") || strings.Contains(two, "Items can be added") {
		t.Fatalf("%s:\n%s", path, two)
	}
}

func TestM40ThreePartsOneBuilderEach(t *testing.T) {
	t.Parallel()
	parts := append(twoParts(), obj{"id": "P3", "title": "Three tasks", "goal": "More", "sections": []string{"S4"}, "depends_on": []string{"P2"},
		"accept": []string{"More works"}, "tasks": []obj{
			ptask("T1", "One", []string{"c.txt"}, ac("AC1", "./check.sh c.txt one", 1)),
			ptask("T2", "Two", []string{"d.txt"}, ac("AC2", "./check.sh d.txt two", 1)),
			ptask("T3", "Three", []string{"e.txt"}, ac("AC3", "./check.sh e.txt three", 1))}})
	f := newConductWith(t, parallelCharter, true, parts, nil)
	r := f.next(t, NextInput{})
	r = f.does(t, r, map[string]string{"a.txt": "alpha\n"}, report("a.txt"))
	r = f.does(t, r, map[string]string{"b.txt": "beta\n"}, report("b.txt"))
	if _, text := f.handed(t, r); !strings.Contains(text, "T1") || !strings.Contains(text, "T3") || strings.Count(text, "How to build (SHIP builder brief)") != 1 {
		t.Fatalf("one Builder gets the whole part, and the rules once:\n%s", text)
	}
	r = f.does(t, r, map[string]string{"c.txt": "one\n", "d.txt": "two\n", "e.txt": "three\n"}, report("c.txt", "d.txt", "e.txt"))
	if r.Action != "done" || !strings.Contains(r.Report, "SPEC VERIFIED") {
		t.Fatalf("%+v", r)
	}
	out, err := f.e.SpecStats(ctx, f.repo, "docs/shop.md")
	if err != nil || strings.Count(out, "by one Builder") != 3 || !strings.Contains(out, "builders ship-builder 1") || strings.Contains(out, "lead-built 1") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestM40FailureGoesToTheSameBuilderAsAFile(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, twoParts()[:1], nil)
	r := f.does(t, f.next(t, NextInput{}), map[string]string{"a.txt": "nothing\n"}, report("a.txt"))
	path, text := f.handed(t, r)
	if !strings.HasSuffix(path, "/P1-fix1.md") || !strings.Contains(text, "not ok 1 - a.txt") || !strings.Contains(text, "P1-task.md") {
		t.Fatalf("%s:\n%s", path, text)
	}
	if !strings.Contains(r.Next, "same Builder") || strings.Contains(r.Do+r.Say+r.Next, "not ok") {
		t.Fatalf("the Lead passes a path on, not the output: %+v", r)
	}
	r = f.does(t, r, map[string]string{"a.txt": "alpha\n"}, report("a.txt"))
	if r.Action != "done" || !strings.Contains(r.Report, "SPEC VERIFIED") {
		t.Fatalf("%+v", r)
	}
	if st := stateOf(t, f.e, partItem(t, f, "P1")); len(st.Takeovers) != 0 {
		t.Fatalf("the Builder's fix is no hand edit: %+v", st.Takeovers)
	}
}

func TestM40TwoFixRoundsThenTheOwner(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, twoParts()[:1], nil)
	r := f.next(t, NextInput{})
	for i, want := range []string{"P1-task.md", "P1-fix1.md", "P1-fix2.md"} {
		if path, _ := f.handed(t, r); !strings.HasSuffix(path, want) {
			t.Fatalf("round %d: %s", i, path)
		}
		r = f.does(t, r, map[string]string{"a.txt": "wrong, and the check says the same each time " + want + "\n"}, report("a.txt"))
	}
	if r.Action != "ask" || !strings.Contains(r.Ask, "P1 is NOT DONE") {
		t.Fatalf("%+v", r)
	}
	r = f.next(t, NextInput{Fix: "yes, fix it", Hint: "it wants the word alpha"})
	path, text := f.handed(t, r)
	if !strings.HasSuffix(path, "P1-fix3.md") || !strings.Contains(text, "yes, fix it") || !strings.Contains(text, "the word alpha") {
		t.Fatalf("%s:\n%s", path, text)
	}
	if r = f.does(t, r, map[string]string{"a.txt": "alpha\n"}, report("a.txt")); r.Action != "done" {
		t.Fatalf("%+v", r)
	}
}

func TestM40NamedFileOutsideThePartIsPutBack(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, twoParts()[:1], map[string]string{"other.txt": "mine\n"})
	r := f.does(t, f.next(t, NextInput{}), map[string]string{"a.txt": "alpha\n", "other.txt": "theirs\n", "lib/new.txt": "new\n"},
		report("a.txt", "`other.txt` (one line)", "lib/new.txt"))
	if r.Action != "done" || !strings.Contains(r.Say, "other.txt") || !strings.Contains(r.Say, "put them back") {
		t.Fatalf("%+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(f.repo, "other.txt")); string(b) != "mine\n" {
		t.Fatalf("other.txt: %q", b)
	}
	if _, err := os.Stat(filepath.Join(f.repo, "lib")); err == nil {
		t.Fatal("lib/new.txt is still there")
	}
	ref := regexp.MustCompile(`refs/ship/\S+[^\s.]`).FindString(r.Say)
	if ref == "" || strings.TrimSpace(gitOut(t, f.repo, "show", ref+":other.txt")) != "theirs" || strings.TrimSpace(gitOut(t, f.repo, "show", ref+":lib/new.txt")) != "new" {
		t.Fatalf("no copy under %q", ref)
	}
}

func TestM40UnnamedEditIsLeftAloneAndAskedOnce(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, twoParts()[:1], map[string]string{"other.txt": "mine\n"})
	r := f.does(t, f.next(t, NextInput{}), map[string]string{"a.txt": "alpha\n", "other.txt": "mine, longer\n"}, report("a.txt"))
	if r.Action != "ask" || !strings.Contains(r.Ask, "other.txt") {
		t.Fatalf("%+v", r)
	}
	brief(t, r)
	if b, _ := os.ReadFile(filepath.Join(f.repo, "other.txt")); string(b) != "mine, longer\n" {
		t.Fatalf("other.txt: %q", b)
	}
	if r = f.next(t, NextInput{}); r.Action != "done" {
		t.Fatalf("asked again: %+v", r)
	}
}

// SHIP's settings and git's hooks are watched apart: git may ignore them.
func TestM40ChangedHookIsAskedAbout(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, twoParts()[:1], nil)
	r := f.does(t, f.next(t, NextInput{}), map[string]string{"a.txt": "alpha\n", ".git/hooks/pre-commit": "#!/bin/sh\n"}, report("a.txt", ".git/hooks/pre-commit"))
	if r.Action != "ask" || !strings.Contains(r.Ask, ".git/hooks/pre-commit") {
		t.Fatalf("%+v", r)
	}
}

func TestM40IdleBuilderIsStartedOnceMoreThenTheLeadBuilds(t *testing.T) {
	t.Parallel()
	for name, rep := range map[string]string{"no report": "", "an empty DONE": report("a.txt")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newConductWith(t, autoCharter, true, twoParts(), nil)
			r := f.does(t, f.next(t, NextInput{}), nil, rep)
			if path, _ := f.handed(t, r); !strings.HasSuffix(path, "/P1-task.md") {
				t.Fatalf("the same file once more: %s", path)
			}
			r = f.does(t, r, nil, rep)
			if r.Action != "do" || !strings.Contains(r.Do, "# Task T1") {
				t.Fatalf("the Lead builds it, and nobody is asked: %+v", r)
			}
			write(t, f.repo, "a.txt", "alpha\n")
			if r = f.next(t, NextInput{Done: "T1"}); r.Action != "do" || !strings.HasPrefix(r.Step, "P2") {
				t.Fatalf("this conversation can't start Builders, so P2 is the Lead's too: %+v", r)
			}
			write(t, f.repo, "b.txt", "beta\n")
			if r = f.next(t, NextInput{Done: "T1"}); r.Action != "done" {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestM40BlockedBuilderGetsAnAnswer(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, twoParts()[:1], nil)
	r := f.does(t, f.next(t, NextInput{}), nil, "BLOCKED: which currency, rupees or dollars?\n")
	if r.Action != "do" || !strings.Contains(r.Do, "which currency") || !strings.Contains(r.Next, `done="P1"`) {
		t.Fatalf("%+v", r)
	}
	brief(t, r)
	item := partItem(t, f, "P1")
	write(t, f.repo, "a.txt", "alpha\n")
	write(t, f.repo, ".ship/runs/"+item+"/P1-report.md", report("a.txt"))
	if r = f.next(t, NextInput{Done: "P1"}); r.Action != "done" {
		t.Fatalf("%+v", r)
	}
}

func TestM40WorkingBuilderIsNotStartedTwice(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, twoParts()[:1], nil)
	r := f.next(t, NextInput{})
	path, _ := f.handed(t, r)
	f.e.knobs.nextWait = 2 * time.Second
	w := f.next(t, NextInput{})
	if w.Action != "wait" || !strings.Contains(w.Next, `done="P1"`) {
		t.Fatalf("%+v", w)
	}
	f.e.knobs.nextWait = 20 * time.Second
	write(t, f.repo, "a.txt", "alpha\n")
	write(t, f.repo, filepath.Dir(path)+"/P1-report.md", report("a.txt"))
	if d := f.next(t, NextInput{}); d.Action != "done" {
		t.Fatalf("a report is enough: %+v", d)
	}
}

func TestM40WhoBuildsAPart(t *testing.T) {
	t.Parallel()
	manifest := obj{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"},
		"tasks": []obj{ptask("T1", "Alpha", []string{"a.txt", "package.json"}, ac("AC1", "./check.sh a.txt alpha", 1))}}
	withSetup := obj{}
	for k, v := range manifest {
		withSetup[k] = v
	}
	withSetup["setup"] = []obj{{"command": "true"}}
	for name, c := range map[string]struct {
		charter string
		role    string
		part    obj
		who     string
		why     string
	}{
		"auto":           {autoCharter, "", twoParts()[0], byBuilder, ""},
		"on":             {parallelCharter, "", twoParts()[0], byBuilder, ""},
		"off":            {strings.Replace(parallelCharter, `"on"`, `"off"`, 1), "", twoParts()[0], byLead, whyOff},
		"strict":         {strings.Replace(autoCharter, "{", `{"integrity":"strict",`, 1), "", twoParts()[0], byLead, whyStrict},
		"old agent file": {autoCharter, "mcpServers:\n  - name: ship_build\n", twoParts()[0], byLead, whyOldAgent},
		"new packages":   {autoCharter, "", manifest, byLead, "T1 changes the list of packages"},
		"with a setup":   {autoCharter, "", withSetup, byBuilder, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newConductWith(t, c.charter, true, []obj{c.part}, nil)
			if c.role != "" {
				write(t, f.repo, ".agents/agents/ship-builder.md", c.role)
			}
			f.next(t, NextInput{})
			pb := stateOf(t, f.e, partItem(t, f, "P1")).PartBuilder
			if pb == nil || pb.Who != c.who || !strings.HasPrefix(pb.Why, c.why) || c.why == "" && pb.Why != "" {
				t.Fatalf("%+v", pb)
			}
		})
	}
}

// A task that needs what an earlier one's command makes comes in a second file, to the
// same Builder.
func TestM40PartIsSplitWhereACommandRunsMidway(t *testing.T) {
	t.Parallel()
	t1 := ptask("T1", "Maker", []string{"make.sh", "made.txt"}, ac("AC1", "./check.sh made.txt made", 1))
	t1["run"] = []obj{{"command": "sh make.sh"}}
	t2 := ptask("T2", "User", []string{"b.txt"}, ac("AC2", "./check.sh b.txt beta", 1))
	t2["depends_on"] = []string{"T1"}
	p := obj{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"}, "tasks": []obj{t1, t2}}
	f := newConductWith(t, autoCharter, true, []obj{p}, nil)
	r := f.next(t, NextInput{})
	if _, text := f.handed(t, r); strings.Contains(text, "b.txt beta") || !strings.Contains(text, "sh make.sh") {
		t.Fatalf("T2 waits for T1's command:\n%s", text)
	}
	r = f.does(t, r, map[string]string{"make.sh": "echo made > made.txt\n"}, report("make.sh"))
	path, text := f.handed(t, r)
	if !strings.HasSuffix(path, "/P1-task2.md") || !strings.Contains(text, "b.txt beta") || !strings.Contains(r.Next, "same Builder") {
		t.Fatalf("%s %+v:\n%s", path, r, text)
	}
	if r = f.does(t, r, map[string]string{"b.txt": "beta\n"}, report("b.txt")); r.Action != "done" {
		t.Fatalf("%+v", r)
	}
}

func TestM40BuilderTestThatPassesWithoutTheCodeIsWeak(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, cartPart(), goModule)
	r := f.does(t, f.next(t, NextInput{}), map[string]string{"cart/cart.go": cartCode, "cart/cart_test.go": cartWeakTest}, report("cart/cart.go", "cart/cart_test.go"))
	if r.Action != "done" || !strings.Contains(r.Say, "AC1 also passes without this part's code") {
		t.Fatalf("%+v", r)
	}
	noWaivers(t, f)
}

func TestM40BuildersRisksReachTheReport(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, twoParts(), nil)
	rep := "DONE\n## Files\n- a.txt\n## Skipped\nthe empty cart text\n## Risks\nprices are rounded\n"
	r := f.does(t, f.next(t, NextInput{}), map[string]string{"a.txt": "alpha\n"}, rep)
	if _, text := f.handed(t, r); !strings.Contains(text, "prices are rounded") {
		t.Fatalf("P2's Builder should know P1's risks:\n%s", text)
	}
	st := stateOf(t, f.e, partItem(t, f, "P1"))
	if !strings.Contains(st.Disclosures, "prices are rounded") || !strings.Contains(st.Disclosures, "the empty cart text") {
		t.Fatalf("disclosures %q", st.Disclosures)
	}
}

func TestM40LeadCannotFinishWhileTheBuilderIsOut(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, twoParts()[:1], nil)
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "alpha\n")
	_, txt, err := f.e.Finish(ctx, FinishInput{Item: partItem(t, f, "P1"), Summary: "built"})
	if got := txt + errText(err); !strings.Contains(got, "ship_next") || finished(stateOf(t, f.e, partItem(t, f, "P1"))) {
		t.Fatalf("%q", got)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestM40OwnerTakesAPartFromItsBuilder(t *testing.T) {
	t.Parallel()
	f := newConductWith(t, autoCharter, true, twoParts()[:1], nil)
	f.next(t, NextInput{})
	write(t, f.repo, "a.txt", "half\n")
	r := f.next(t, NextInput{Solo: "you do it"})
	if r.Action != "do" || !strings.Contains(r.Say, "stop") || !strings.Contains(r.Do, "a.txt") {
		t.Fatalf("%+v", r)
	}
	write(t, f.repo, "a.txt", "alpha\n")
	if r = f.next(t, NextInput{Done: "T1"}); r.Action != "done" {
		t.Fatalf("%+v", r)
	}
}

// A build that 0.3.x left with Builders at work: their files come into the checkout and one
// Builder goes on from there.
func TestM40HalfBuiltCrewGoesOnWithOneBuilder(t *testing.T) {
	t.Parallel()
	p := obj{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added"},
		"tasks": []obj{ptask("T1", "Alpha", []string{"a.txt"}, ac("AC1", "./check.sh a.txt alpha", 1)), ptask("T2", "Beta", []string{"b.txt", "c.txt"}, ac("AC2", "./check.sh b.txt beta", 1))}}
	f := newConduct(t, parallelCharter, true, []obj{p})
	item, _ := startPartItem(t, f.e, f.repo)
	oldCrewIn(t, f.e, item, "T1", "T2")
	r := f.next(t, NextInput{})
	_, text := f.handed(t, r)
	if !strings.Contains(text, "already in the checkout") || strings.Contains(text, "Task T1") {
		t.Fatalf("the Builder should get T2 only, and know what is there:\n%s", text)
	}
	if read(t, f.repo, "a.txt") != "alpha\n" || read(t, f.repo, "c.txt") != "half\n" {
		t.Fatal("the crew's files aren't in the checkout")
	}
	if r = f.does(t, r, map[string]string{"b.txt": "beta\n"}, report("b.txt")); r.Action != "done" {
		t.Fatalf("%+v", r)
	}
	if left, _ := filepath.Glob(filepath.Join(f.e.Home, "wt", "*", "*", "*")); len(left) != 0 {
		t.Fatalf("worktrees left: %v", left)
	}
}

// oldCrewIn leaves item as SHIP 0.3.12 did when it stopped in a wave: done is merged, and
// open's Builder has written c.txt in its worktree and reported nothing.
func oldCrewIn(t *testing.T, e *Engine, item, done, open string) {
	t.Helper()
	withHandle(t, e, item, func(h *handle) {
		r := h.repo()
		snap, err := h.snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		base, err := r.Base(ctx, snap.Tree, "", "base")
		if err != nil {
			t.Fatal(err)
		}
		wt := func(task, from string) string {
			p := filepath.Join(e.wtDir(h.pid, item), task)
			if err := r.Add(ctx, p, "ship/"+item+"/"+task, from, nil); err != nil {
				t.Fatal(err)
			}
			return p
		}
		w1 := wt(done, base)
		write(t, w1, "a.txt", "alpha\n")
		sh(t, w1, "git add -A && git -c user.name=t -c user.email=t@t commit -qm work")
		head := gitOut(t, w1, "rev-parse", "HEAD")
		w2 := wt(open, head)
		write(t, w2, "c.txt", "half\n")
		for _, ev := range []struct {
			kind string
			p    obj
		}{
			{"part_builder", obj{"who": "builders"}},
			{"wave_started", obj{"wave": 1, "base": base, "tasks": []string{done}}},
			{"task_packet", obj{"packet": "tk_1", "task": done, "attempt": 1, "wave": 1, "from": base, "worktree": w1}},
			{"task_reported", obj{"packet": "tk_1", "commit": head}},
			{"wave_integrated", obj{"wave": 1, "commit": head, "merged": []string{done}}},
			{"wave_started", obj{"wave": 2, "base": head, "tasks": []string{open}}},
			{"task_packet", obj{"packet": "tk_2", "task": open, "attempt": 1, "wave": 2, "from": head, "worktree": w2}},
		} {
			if err := h.append(ev.kind, "", ev.p); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestM40ReadReport(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		text string
		want builderReport
	}{
		"as asked":       {report("a.txt", "src/b.js"), builderReport{Done: true, Files: []string{"a.txt", "src/b.js"}}},
		"with notes":     {"**DONE**\n### Files changed\n* `a.txt` - new\n2. ./src/b.js: the sum\n### Risks\n- slow\n- old\n", builderReport{Done: true, Files: []string{"a.txt", "src/b.js"}, Risks: "slow; old"}},
		"blocked":        {"BLOCKED: no key\nmore\n", builderReport{Blocked: "no key more"}},
		"blocked, bare":  {"Status: BLOCKED\n", builderReport{Blocked: "it gave no reason"}},
		"no first word":  {"I built it.\n## Files\n- a.txt\n", builderReport{Done: true, Files: []string{"a.txt"}}},
		"nothing in it":  {" \n", builderReport{}},
		"absolute paths": {"DONE\n## Files\n- /r/a.txt\n- /etc/passwd\n", builderReport{Done: true, Files: []string{"a.txt", "/etc/passwd"}}},
	} {
		got := readReport("/r", c.text)
		if got.Done != c.want.Done || got.Blocked != c.want.Blocked || !slices.Equal(got.Files, c.want.Files) || got.Risks != c.want.Risks || got.Skipped != c.want.Skipped {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}
