package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/journey"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
)

// fakeBrowser "opens" page.html: a step finds its words there or fails.
type fakeBrowser struct {
	gone bool   // there is no browser
	note string // what it notices on a page that passes
	runs []string
}

func (f *fakeBrowser) run(_ context.Context, root string, _ journey.App, j journey.Journey, shots string) (journey.Result, error) {
	f.runs = append(f.runs, j.ID)
	r := journey.Result{Journey: j, Outcome: journey.Passed}
	if f.gone {
		r.Outcome, r.Why = journey.Unavailable, "no Chrome or Chromium was found"
		return r, nil
	}
	page, err := os.ReadFile(filepath.Join(root, "page.html"))
	if err != nil {
		r.Outcome, r.Fails = journey.Failed, []journey.Finding{{Text: "the app stopped before it answered. Its last output:\n" + strings.Repeat("a line of the app\n", 60) + "Error: no page"}}
		return r, nil
	}
	if shots != "" {
		if err := os.MkdirAll(shots, 0o755); err != nil {
			return r, err
		}
		for _, w := range []string{"360", "1280"} {
			if err := os.WriteFile(filepath.Join(shots, j.ID+"-"+w+".jpg"), []byte(w+string(page)), 0o600); err != nil {
				return r, err
			}
		}
	}
	for i, text := range j.Steps {
		s, _ := journey.ParseStep(text)
		if s.Do != "open" && s.Do != "width" && !strings.Contains(string(page), s.A) {
			r.Outcome, r.Fails = journey.Failed, append(r.Fails, journey.Finding{Step: i + 1, Text: `there is no "` + s.A + `" on the page`})
			r.Notes = append(r.Notes, journey.Finding{Text: strings.Repeat("a long note ", 100)})
			break
		}
	}
	if r.Outcome == journey.Passed && f.note != "" {
		r.Notes = append(r.Notes, journey.Finding{Text: f.note})
	}
	return r, nil
}

// haveBrowser puts what SHIP would download after the yes into a store, so a test doesn't.
func haveBrowser(t *testing.T, home string) {
	t.Helper()
	dir := "browser/playwright-1.66.1-axe-4.14.1/"
	for _, f := range []string{"node_modules/playwright-core/package.json", "node_modules/axe-core/axe.min.js",
		"browsers/chromium_headless_shell-1/INSTALLATION_COMPLETE", "browsers/chromium_headless_shell-1/chrome-headless-shell-linux64/chrome-headless-shell"} {
		write(t, home, dir+f, "")
	}
	if m := journey.Missing(home); m != "" && m != journey.NoNode {
		t.Fatalf("still missing: %s", m)
	}
}

// journeyRun plans two parts, J1 after P1 and J2 after P2, and returns the browser too.
func journeyRun(t *testing.T, charter string, role bool) (*conductFx, *fakeBrowser) {
	t.Helper()
	repo := partsRepo(t, charter, role)
	home := t.TempDir()
	haveBrowser(t, home)
	e := newEngine(t, home)
	quickNext(e)
	e.knobs.nextWait = time.Minute
	b := &fakeBrowser{}
	e.knobs.journey = b.run
	parts := []obj{
		{"id": "P1", "title": "Cart", "goal": "Add items", "sections": []string{"S3"}, "accept": []string{"Items can be added", "The cart counts"},
			"tasks": []obj{ptask("T1", "Page", []string{"page.html"}, ac("AC1", "./check.sh page.html alpha", 1))}},
		{"id": "P2", "title": "Checkout", "goal": "Pay", "sections": []string{"S4"}, "depends_on": []string{"P1"}, "accept": []string{"Pay by card"},
			"tasks": []obj{ptask("T1", "Beta", []string{"b.txt", "page.html"}, ac("AC1", "./check.sh b.txt beta", 1))}},
	}
	item, _ := specIntake(t, e, repo)
	j1 := obj{"id": "J1", "title": "Add a plant", "after": "P1", "covers": []string{"P1:2"}, "steps": []string{"open /", `click "Add to cart"`, `see "1 item"`}}
	j2 := obj{"id": "J2", "title": "Pay", "after": "P2", "steps": []string{"open /", `click "Pay"`, `see "Thanks"`}}
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Parts: rawJSON(t, parts), Context: []string{"S2"},
		App: rawJSON(t, obj{"start": "npm start", "url": "http://localhost:$PORT"}), Journeys: rawJSON(t, []obj{j1, j2})})
	if err != nil || strings.Contains(out, "NOT RECORDED") {
		t.Fatalf("%v\n%s", err, out)
	}
	designAndYes(t, e, item)
	if r, _, err := e.Finish(ctx, FinishInput{Item: item, Summary: "planned"}); err != nil || r.Status != StAnswered {
		t.Fatalf("finish intake: %v %+v", err, r)
	}
	inNewConversation(e)
	return &conductFx{e: e, repo: repo}, b
}

const (
	shopP1  = "alpha\n<button>Add to cart</button> 1 item\n"
	shopP2  = shopP1 + "<button>Pay</button> Thanks\n"
	noBuild = `{"schema":"ship.charter/1","preset":"none","done_checks":[]}`
)

// builtP1 is a run whose first part is done and whose second was just handed out.
func builtP1(t *testing.T, charter string) (*conductFx, *fakeBrowser) {
	t.Helper()
	f, b := journeyRun(t, charter, false)
	f.next(t, NextInput{})
	write(t, f.repo, "page.html", shopP1)
	if r := f.next(t, NextInput{Done: "T1"}); r.Action != "do" || !strings.Contains(r.Step, "P2") {
		t.Fatalf("%+v", r)
	}
	return f, b
}

func partState(t *testing.T, f *conductFx, part string) *State {
	t.Helper()
	st := f.e.specViewOf(mustPid(t, f.e, f.repo), "docs/shop.md").parts[part]
	if st == nil {
		t.Fatalf("no part %s", part)
	}
	return st
}

func TestPartWithAFailingJourneyCantFinish(t *testing.T) {
	t.Parallel()
	f, b := journeyRun(t, noBuild, false)
	f.next(t, NextInput{})
	write(t, f.repo, "page.html", "alpha\n<button>Add to cart</button>\n")
	r := f.next(t, NextInput{Done: "T1"})
	if r.Action != "do" || r.Step != "P1 finish" || !strings.Contains(r.Do, `step 3, see "1 item": there is no "1 item" on the page`) {
		t.Fatalf("%+v", r)
	}
	if strings.Contains(r.Do, "a long note") || len(r.Do) > 900 {
		t.Errorf("%d characters:\n%s", len(r.Do), r.Do)
	}
	if !strings.Contains(r.Next, "docs/ship/shop-plan.md") {
		t.Errorf("it doesn't say where a name is corrected: %s", r.Next)
	}
	write(t, f.repo, "page.html", shopP1)
	if r = f.next(t, NextInput{}); r.Action != "do" || !strings.Contains(r.Step, "P2") {
		t.Fatalf("%+v", r)
	}
	if got := strings.Join(b.runs, " "); got != "J1 J1" {
		t.Errorf("ran %s", got)
	}
	// It needed no failing run first, and no owner's waiver.
	st := partState(t, f, "P1")
	if !finished(st) || len(weakLines(st, nil)) > 0 || provenBy(st, "J1") == nil {
		t.Errorf("%s %v", st.Status, weakLines(st, nil))
	}
}

func TestAppThatDoesNotStartShowsItsOutput(t *testing.T) {
	t.Parallel()
	f, b := builtP1(t, noBuild)
	os.Remove(filepath.Join(f.repo, "page.html"))
	write(t, f.repo, "b.txt", "beta\n")
	r := f.next(t, NextInput{Done: "T1"})
	if len(b.runs) < 2 || !strings.Contains(r.Do, "Error: no page") {
		t.Fatalf("%v\n%+v", b.runs, r)
	}
}

// The done checks pass, and they used to be enough to skip what earlier parts proved.
func TestLaterPartThatBreaksAnEarlierJourney(t *testing.T) {
	t.Parallel()
	f, _ := builtP1(t, `{"schema":"ship.charter/1","preset":"none","done_checks":[{"name":"ok","command":"true"}]}`)
	write(t, f.repo, "b.txt", "beta\n")
	write(t, f.repo, "page.html", strings.Replace(shopP2, "1 item", "0 items", 1))
	r := f.next(t, NextInput{Done: "T1"})
	if r.Action != "do" || !strings.Contains(r.Do, "Earlier part P1") || !strings.Contains(r.Do, `see "1 item"`) || !strings.Contains(r.Do, "this part broke it") {
		t.Fatalf("%+v", r)
	}
	write(t, f.repo, "page.html", shopP2)
	if r = f.next(t, NextInput{}); r.Action != "done" || !strings.Contains(r.Report, "P1 #2 ← J1: ") || strings.Contains(r.Report, "NOT PROVEN") {
		t.Fatalf("%+v", r)
	}
}

func TestNoBrowserDoesNotBlock(t *testing.T) {
	t.Parallel()
	f, b := journeyRun(t, noBuild, false)
	b.gone = true
	f.next(t, NextInput{})
	write(t, f.repo, "page.html", "alpha\n")
	f.next(t, NextInput{Done: "T1"})
	write(t, f.repo, "b.txt", "beta\n")
	r := f.next(t, NextInput{Done: "T1"})
	if r.Action != "done" {
		t.Fatalf("%+v", r)
	}
	_, eyes, _ := strings.Cut(r.Report, "Needs your eyes")
	for _, want := range []string{"P1 #2: The cart counts (J1 not checked in a browser)", "J2 Pay: not checked in a browser"} {
		if !strings.Contains(eyes, want) {
			t.Errorf("the eyes list lacks %q:\n%s", want, r.Report)
		}
	}
	if strings.Contains(r.Report, "NOT PROVEN") || !strings.Contains(r.Report, "P1 #2 ← needs your eyes; J1 not checked in a browser") || strings.Contains(eyes, "P1 #1") {
		t.Errorf("%s", r.Report)
	}
	if st := partState(t, f, "P1"); st.LastFinish == nil || !strings.Contains(strings.Join(st.LastFinish.Proof, "\n"), "J1: not checked in a browser") {
		t.Errorf("%+v", st.LastFinish)
	}
}

// Trying again and again without a browser is no failure that repeats.
func TestNoBrowserIsNoRepeatedFailure(t *testing.T) {
	t.Parallel()
	f, b := journeyRun(t, noBuild, false)
	b.gone = true
	f.next(t, NextInput{})
	write(t, f.repo, "page.html", "alpha\n")
	f.next(t, NextInput{Done: "T1"})
	item := partState(t, f, "P2").Item
	for _, in := range []RecordInput{{Kind: "blocker", Text: "wait"}, {}, {}, {}, {Kind: "unblock", Text: "go on"}} {
		if in.Kind != "" {
			in.Item, in.Source = item, "lead"
			if _, err := f.e.Record(ctx, in); err != nil {
				t.Fatal(err)
			}
		}
		write(t, f.repo, "b.txt", "beta"+strings.Repeat(" more", len(b.runs))+"\n")
		res, _, err := f.e.Finish(ctx, FinishInput{Item: item, Summary: "done"})
		if err != nil || (len(res.Missing) == 0) != (in.Kind == "unblock") || strings.Contains(strings.Join(res.Missing, "\n"), "J2") {
			t.Fatalf("%v %+v", err, res)
		}
	}
	// Nothing calls that proven.
	st := partState(t, f, "P2")
	charter, _, _ := policy.Load(f.repo)
	hand := renderHandoffAt(st, charter, st.LastFinish.Snapshot, st.LastFinish.Tree)
	if !strings.Contains(hand, "not checked in a browser") {
		t.Errorf("%s", hand)
	}
	plan := f.e.specViewOf(st.Project, st.Spec).planned.SpecPlan
	if sum := partSummaryText(st, plan, []string{"b.txt"}); !strings.Contains(sum, "Proved: AC1") || strings.Contains(sum, "J2") {
		t.Errorf("%s", sum)
	}
	h, err := f.e.open(item, false, false)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := h.buildPacket(ctx, snap, "code", 1)
	if err != nil || len(pk.Criteria) != 2 || !strings.Contains(pk.Criteria[1].Proof, "not checked in a browser") {
		t.Errorf("%v %+v", err, pk)
	}
}

// Correcting a name in the plan is no work on the product by hand.
func TestCorrectedNameIsNoHandEdit(t *testing.T) {
	t.Parallel()
	f, _ := journeyRun(t, `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"conduct":{"fix_attempts":0},"done_checks":[]}`, true)
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"page.html": strings.Replace(shopP1, "cart", "basket", 1)})
	if r = f.next(t, NextInput{}); r.Action != "ask" || !strings.Contains(r.Next, "docs/ship/shop-plan.md") {
		t.Fatalf("%+v", r)
	}
	tamper(t, f.repo, func(p *spec.Plan) { p.Journeys[0].Steps[1] = `click "Add to basket"` })
	if r = f.next(t, NextInput{}); !strings.HasPrefix(r.Step, "P2") {
		t.Fatalf("%+v", r)
	}
	if st := partState(t, f, "P1"); len(st.Takeovers) > 0 {
		t.Errorf("%+v", st.Takeovers)
	}
}

// Only a journey can end without a verdict and not block.
func TestExitThreeOfAnotherCommandBlocks(t *testing.T) {
	t.Parallel()
	if evidence.Stands(evidence.Record{Source: "engine", Verdict: evidence.Classify("exited", 3, evidence.Tests{Selected: -1})}) {
		t.Fatal("exit 3 stands")
	}
}

func TestRenamedButtonIsAcceptedAndReported(t *testing.T) {
	t.Parallel()
	f, b := builtP1(t, noBuild)
	write(t, f.repo, "b.txt", "beta\n")
	write(t, f.repo, "page.html", strings.Replace(shopP2, "Add to cart", "Add to basket", 1))
	if r := f.next(t, NextInput{Done: "T1"}); !strings.Contains(r.Do, `there is no "Add to cart"`) {
		t.Fatalf("%+v", r)
	}
	tamper(t, f.repo, func(p *spec.Plan) { p.Journeys[0].Steps[1] = `click "Add to basket"` })
	r := f.next(t, NextInput{})
	if r.Action != "done" || !strings.Contains(r.Report, `J1 step 2: "Add to cart" is now "Add to basket"`) {
		t.Fatalf("%v\n%+v", b.runs, r)
	}
}

func TestWeakerJourneyNeedsTheOwnersWords(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		id, page string
		edit     func(*spec.Plan)
	}{
		"seen text":       {"J1", strings.Replace(shopP2, "1 item", "0 items", 1), func(p *spec.Plan) { p.Journeys[0].Steps[2] = `see "0 items"` }},
		"removed step":    {"J1", strings.Replace(shopP2, "1 item", "0 items", 1), func(p *spec.Plan) { p.Journeys[0].Steps = []string{"open /", `see "Add to cart"`} }},
		"removed journey": {"J2", strings.Replace(shopP2, "Thanks", "", 1), func(p *spec.Plan) { p.Journeys = p.Journeys[:1] }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := builtP1(t, noBuild)
			write(t, f.repo, "b.txt", "beta\n")
			write(t, f.repo, "page.html", tc.page)
			if r := f.next(t, NextInput{Done: "T1"}); r.Action != "do" || r.Step != "P2 finish" {
				t.Fatalf("%+v", r)
			}
			tamper(t, f.repo, tc.edit)
			item, ref := partState(t, f, "P2").Item, "change "+tc.id
			_, err := f.e.Next(ctx, NextInput{Project: f.repo})
			if err == nil || !strings.Contains(err.Error(), "journey "+tc.id) || !strings.Contains(err.Error(), `ref="`+ref+`"`) || !strings.Contains(err.Error(), item) {
				t.Fatalf("%v", err)
			}
			if _, err := f.e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "lead", Ref: ref, Text: "fine"}); err == nil {
				t.Fatal("the Lead allowed it itself")
			}
			if out, err := f.e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: ref, Text: "the plan is wrong there"}); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if r := f.next(t, NextInput{}); r.Action != "done" || !strings.Contains(r.Report, ref+` ("the plan is wrong there")`) {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestOwnerDecisionToChangeAJourneyNeedsOne(t *testing.T) {
	t.Parallel()
	f, _ := builtP1(t, noBuild)
	item := partState(t, f, "P2").Item
	for _, ref := range []string{"change", "change everything"} {
		if _, err := f.e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: ref, Text: "ok"}); err == nil || !strings.Contains(err.Error(), "change J1") {
			t.Errorf("%s: %v", ref, err)
		}
	}
	// An approval that is older than the last adopted edit is used up.
	yes := func() {
		if _, err := f.e.Record(ctx, RecordInput{Item: item, Kind: "decision", Source: "user_chat", Ref: "change J1", Text: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	yes()
	tamper(t, f.repo, func(p *spec.Plan) { p.Journeys[0].Steps[2] = `see "item"` })
	f.next(t, NextInput{})
	tamper(t, f.repo, func(p *spec.Plan) { p.Journeys[0].Steps[2] = `see "alpha"` })
	if _, err := f.e.Next(ctx, NextInput{Project: f.repo}); err == nil || !strings.Contains(err.Error(), "journey J1") {
		t.Fatalf("%v", err)
	}
}

func TestOnlyPageTasksSeeTheirPartsJourneys(t *testing.T) {
	t.Parallel()
	f, _ := journeyRun(t, noBuild, false)
	r := f.next(t, NextInput{})
	if !strings.Contains(r.Do, `J1 Add a plant: open /; click "Add to cart"; see "1 item"`) || strings.Contains(r.Do, "J2") {
		t.Errorf("%s", r.Do)
	}
	withHandle(t, f.e, partState(t, f, "P1").Item, func(h *handle) {
		if text := h.leadTask(Task{ID: "T9", Title: "No page", Writes: []string{"lib/total.js"}}, "", ""); strings.Contains(text, "J1") {
			t.Errorf("%s", text)
		}
	})
}

// A Builder's fix gets what failed once, and the journey never runs outside the checkout.
func TestBuilderFixesAFailingJourney(t *testing.T) {
	t.Parallel()
	f, b := journeyRun(t, `{"schema":"ship.charter/1","preset":"none","team":{"parallel":"on"},"done_checks":[]}`, true)
	r := f.next(t, NextInput{})
	f.build(t, r.Invoke[0], map[string]string{"page.html": "alpha\n<button>Add to cart</button>\n"})
	fix := f.next(t, NextInput{})
	if fix.Action != "invoke" || fix.Step != "P1 fix" {
		t.Fatalf("%+v", fix)
	}
	_, txt := f.handed(t, fix)
	if strings.Count(txt, `there is no "1 item" on the page`) != 1 || strings.Contains(txt, "a long note") {
		t.Fatalf("%s", txt)
	}
	f.build(t, fix.Invoke[0], map[string]string{"page.html": shopP1})
	if r = f.next(t, NextInput{}); !strings.HasPrefix(r.Step, "P2") {
		t.Fatalf("%+v", r)
	}
	if got := strings.Join(b.runs, " "); got != "J1 J1" {
		t.Errorf("ran %s", got)
	}
}

func TestWebPlanWithoutJourneysIsPointedOut(t *testing.T) {
	t.Parallel()
	const want = "writes pages but has no journeys"
	for file, web := range map[string]bool{"site/index.html": true, "lib/total.js": false} {
		repo := partsRepo(t, noBuild, false)
		e := newEngine(t, t.TempDir())
		item, _ := specIntake(t, e, repo)
		parts := twoParts()
		parts[0]["tasks"] = []obj{ptask("T1", "Alpha", []string{file}, ac("AC1", "./check.sh a.txt alpha", 1))}
		out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Parts: rawJSON(t, parts), Context: []string{"S2"}})
		if err != nil || strings.Contains(out, want) != web {
			t.Errorf("%s: %v\n%s", file, err, out)
		}
		if web {
			out, err = e.Record(ctx, RecordInput{Item: item, Kind: "plan", App: rawJSON(t, obj{"static": "site"}), Journeys: rawJSON(t, []obj{testJourney("J1", "P1")})})
			if err != nil || strings.Contains(out, want) {
				t.Errorf("%v\n%s", err, out)
			}
		}
	}
}

// The whole way with a real browser and a real app. Chromium's sandbox doesn't start as root.
func TestJourneysInARealBrowser(t *testing.T) {
	tool, chrome := os.Getenv("SHIP_TEST_BROWSER"), os.Getenv("SHIP_TEST_CHROME")
	if tool == "" || chrome == "" || os.Getuid() == 0 {
		t.Skip("set SHIP_TEST_BROWSER and SHIP_TEST_CHROME, and don't run as root")
	}
	bin := t.TempDir()
	if err := os.Symlink(chrome, filepath.Join(bin, "google-chrome-stable")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	f, _ := journeyRun(t, noBuild, false)
	f.e.knobs.journey = nil
	write(t, f.repo, "package.json", `{"scripts":{"start":"python3 -m http.server --bind 127.0.0.1 $PORT"}}`)
	sh(t, f.repo, "git add -A && git commit -qm app")
	packages := filepath.Join(f.e.Home, "browser/playwright-1.66.1-axe-4.14.1/node_modules")
	if err := os.RemoveAll(packages); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(tool, "node_modules"), packages); err != nil {
		t.Fatal(err)
	}
	page := func(handler string) string {
		return `<!doctype html><html lang="en"><meta name="viewport" content="width=device-width"><title>alpha</title>
<main style="padding:20px"><h1>Shop</h1><button onclick="` + handler + `">Add to cart</button> <button onclick="done.textContent='Thanks'">Pay</button>
<p id="n">0 items</p><p id="done"></p></main></html>`
	}
	f.next(t, NextInput{})
	write(t, f.repo, "page.html", page(""))
	write(t, f.repo, "index.html", page(""))
	r := f.next(t, NextInput{Done: "T1"})
	if r.Action != "do" || !strings.Contains(r.Do, `step 3, see "1 item"`) {
		t.Fatalf("%+v", r)
	}
	if in := debugIn(t, f); len(in.Failures) != 1 || len(in.Failures[0].Shots) != 2 {
		t.Errorf("no pictures of the failure: %+v", in.Failures)
	}
	t.Logf("%d characters:\n%s\n%s", len(r.Do), r.Do, r.Next)
	write(t, f.repo, "index.html", page("n.textContent='1 item'"))
	if r = f.next(t, NextInput{}); !strings.Contains(r.Step, "P2") {
		t.Fatalf("%+v", r)
	}
	st := partState(t, f, "P1")
	last := provenBy(st, "J1")
	if last == nil || len(st.Open) > 0 || last.DurationMs < 200 || st.ChangedTree[last.ID] {
		t.Fatalf("%+v %v", last, st.Open)
	}
	write(t, f.repo, "b.txt", "beta\n")
	r = f.next(t, NextInput{Done: "T1"})
	if r.Action != "done" || !strings.Contains(r.Report, "P1 #2 ← J1: ") {
		t.Fatalf("%+v", r)
	}
}
