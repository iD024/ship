package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/journey"
	"github.com/iD024/ship/internal/spec"
)

func testJourney(id, after string, covers ...string) obj {
	return obj{"id": id, "title": "Look at " + id, "after": after, "covers": covers, "steps": []string{"open /", `see "Shop"`}}
}

// webIntake records three parts, the app and a journey after P2 and one after P3.
func webIntake(t *testing.T, e *Engine, repo, start string) string {
	t.Helper()
	item, _ := specIntake(t, e, repo)
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Parts: rawJSON(t, withTasks(shopParts)), Context: []string{"S2"},
		Questions: rawJSON(t, []obj{{"id": "Q1", "text": "Max items?", "line": 8, "assume": "10"}}),
		App:       rawJSON(t, obj{"start": start, "url": "http://localhost:$PORT"}), Journeys: rawJSON(t, []obj{testJourney("J1", "P1", "P1:1"), testJourney("J2", "P3")})})
	if err != nil || strings.Contains(out, "NOT RECORDED") {
		t.Fatalf("%v\n%s", err, out)
	}
	return item
}

func TestJourneysAreRecordedOneByOne(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item := webIntake(t, e, repo, "npm start")
	bad := testJourney("J3", "P2")
	bad["steps"] = []string{"open /", "wait 5"}
	out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", Journeys: rawJSON(t, []obj{bad, testJourney("J4", "P2")})})
	if err != nil || !strings.Contains(out, "Recorded 1 element(s); the 1 below") || !strings.Contains(out, `journey J3: step 2: "wait 5" is not a step`) {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err = e.Record(ctx, RecordInput{Item: item, Kind: "plan", App: rawJSON(t, obj{"static": "../x"})}); err != nil || !strings.Contains(out, "NOT RECORDED") {
		t.Fatalf("%v\n%s", err, out)
	}
	p := intakeState(t, e, item).SpecPlan
	if len(p.Journeys) != 3 || p.App == nil || p.App.Start != "npm start" {
		t.Fatalf("%+v %+v", p.App, p.Journeys)
	}
}

func TestJourneysFromAFile(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	os.MkdirAll(filepath.Join(repo, "docs/ship"), 0o755)
	os.WriteFile(filepath.Join(repo, "docs/ship/plan.json"), rawJSON(t, obj{"app": obj{"static": "site"}, "journeys": []obj{testJourney("J1", "P1")}}), 0o644)
	if out, err := e.Record(ctx, RecordInput{Item: item, Kind: "plan", File: "docs/ship/plan.json"}); err != nil || strings.Contains(out, "NOT RECORDED") {
		t.Fatalf("%v\n%s", err, out)
	}
	if p := intakeState(t, e, item).SpecPlan; p.App == nil || len(p.Journeys) != 1 {
		t.Fatalf("%+v", p)
	}
}

// A start command runs for as long as the journeys need it, so a dev server is fine there and
// only there. What else SHIP refuses to run stays refused.
func TestAppStartCommandPolicy(t *testing.T) {
	t.Parallel()
	for start, bad := range map[string]bool{"npm start": false, "python3 -m http.server $PORT": false, "sudo npm start": true, "git push && npm start": true} {
		p := spec.Plan{App: &journey.App{Start: start, URL: "http://localhost:$PORT"}}
		if got := strings.Join(setupPlanProblems(t.TempDir(), p), "\n"); (got != "") != bad || bad && !strings.Contains(got, "app start command") {
			t.Errorf("%s: %q", start, got)
		}
	}
}

func TestPlanFileHoldsJourneys(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	home := t.TempDir()
	haveBrowser(t, home)
	e := newEngine(t, home)
	item := webIntake(t, e, repo, "npm start")
	if fr := finishIntake(t, e, item); fr.Status != StAnswered {
		t.Fatalf("%+v", fr)
	}
	planPath := filepath.Join(repo, "docs/ship/shop-plan.md")
	orig, _ := os.ReadFile(planPath)
	for _, want := range []string{"## Journeys", "`npm start`", "### J1 Look at J1", "Runs after P1", "proves P1:1", `2. see "Shop"`, "SHIP 0.4.0 or newer"} {
		if !strings.Contains(string(orig), want) {
			t.Errorf("the plan file lacks %q:\n%s", want, orig)
		}
	}
	if back := planBlock(t, string(orig)); back.App == nil || len(back.Journeys) != 2 {
		t.Fatalf("%+v", back)
	}

	// By hand, like a part: a journey whose part has started stays as it is, and so does the app.
	start := func() error {
		_, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md", Part: "P1"})
		return err
	}
	if err := start(); err != nil {
		t.Fatal(err)
	}
	for want, edit := range map[string]func(*spec.Plan){
		"journey J1":    func(p *spec.Plan) { p.Journeys[0].Steps[1] = `see "Shoe"` },
		"journey J1 ":   func(p *spec.Plan) { p.Journeys = p.Journeys[1:]; p.Parts[1].Goal += "." },
		"the app entry": func(p *spec.Plan) { p.App.Start = "node server.js" },
	} {
		os.WriteFile(planPath, orig, 0o644)
		tamper(t, repo, edit)
		if err := start(); err == nil || !strings.Contains(err.Error(), strings.TrimSpace(want)) {
			t.Errorf("%s: %v", want, err)
		}
	}
	os.WriteFile(planPath, orig, 0o644)
	tamper(t, repo, func(p *spec.Plan) { p.Journeys[1].Title = "By hand" })
	if err := start(); err != nil {
		t.Fatal(err)
	}
	if p := intakeState(t, e, item).SpecPlan; p.Journeys[1].Title != "By hand" || p.App == nil {
		t.Fatalf("%+v", p)
	}
	// A field this version doesn't know comes from a newer one, or is a typo.
	os.WriteFile(planPath, []byte(strings.Replace(string(orig), "```json\n{", "```json\n{\"later\": 1,", 1)), 0o644)
	if err := start(); err == nil || !strings.Contains(err.Error(), "a newer SHIP") || !strings.Contains(err.Error(), Version) {
		t.Fatalf("%v", err)
	}
}

func TestPlanWithoutJourneysReadsAsBefore(t *testing.T) {
	t.Parallel()
	repo := specRepo(t)
	e := newEngine(t, t.TempDir())
	planned(t, e, repo, true)
	text, _ := os.ReadFile(filepath.Join(repo, "docs/ship/shop-plan.md"))
	for _, no := range []string{"Journeys", "journeys", `"app"`, "or newer"} {
		if strings.Contains(string(text), no) {
			t.Errorf("a plan without journeys mentions %q", no)
		}
	}
}

// noBrowser makes a machine that has npm and node but nothing to open a page with. npm does
// what the script says.
func noBrowser(t *testing.T, npm string) {
	t.Helper()
	bin := t.TempDir()
	for name, script := range map[string]string{
		"npm":  npm,
		"node": `d="$PLAYWRIGHT_BROWSERS_PATH/chromium_headless_shell-1260"; mkdir -p "$d/chrome-headless-shell-linux64"; touch "$d/chrome-headless-shell-linux64/chrome-headless-shell" "$d/INSTALLATION_COMPLETE"`,
	} {
		write(t, bin, name, "#!/bin/sh\n"+script+"\n")
		if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"sh", "bash", "git", "mkdir", "touch", "cat"} {
		full, err := exec.LookPath(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(full, filepath.Join(bin, p)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("PLAYWRIGHT_BROWSERS_PATH", "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
}

const npmWorks = `mkdir -p node_modules/playwright-core node_modules/axe-core; touch node_modules/playwright-core/package.json node_modules/axe-core/axe.min.js`

func TestBrowserIsOfferedAndInstalledAfterTheYes(t *testing.T) {
	repo := specRepo(t)
	noBrowser(t, npmWorks)
	home := t.TempDir()
	e := newEngine(t, home)
	item := webIntake(t, e, repo, "npm start")
	offer := setupOffer(intakeState(t, e, item))
	for _, want := range []string{"download a small Chromium and the tool that drives it (about 300 MB) into SHIP's own folder", "clicks through it: J1 Look at J1; J2 Look at J2", "`npm start` (opens the app for the journeys)"} {
		if !strings.Contains(offer, want) {
			t.Errorf("the offer lacks %q:\n%s", want, offer)
		}
	}
	if journey.Missing(home) != journey.NoBoth {
		t.Fatal("downloaded before the yes")
	}
	finishIntake(t, e, item)
	st := intakeState(t, e, item)
	if journey.Missing(home) != "" || st.SpecReady == nil || !st.SpecReady.Browser || !strings.Contains(readyLine(st), "a browser for the journeys") {
		t.Fatalf("%q %+v", journey.Missing(home), st.SpecReady)
	}
	for _, f := range []string{"node_modules", "package.json", "package-lock.json"} {
		if _, err := os.Stat(filepath.Join(repo, f)); err == nil {
			t.Errorf("the project got %s", f)
		}
	}
	// The next project finds it and isn't asked.
	repo2 := specRepo(t)
	item = webIntake(t, e, repo2, "npm start")
	if offer := setupOffer(intakeState(t, e, item)); strings.Contains(offer, "download") {
		t.Errorf("offered again:\n%s", offer)
	}
}

func TestFailedBrowserDownloadDoesNotStopTheRun(t *testing.T) {
	repo := specRepo(t)
	noBrowser(t, "echo 'npm error network ENOTFOUND'; exit 1")
	e := newEngine(t, t.TempDir())
	item := webIntake(t, e, repo, "npm start")
	if fr := finishIntake(t, e, item); fr.Status != StAnswered {
		t.Fatalf("%+v", fr)
	}
	st := intakeState(t, e, item)
	if l := readyLine(st); st.SpecReady == nil || st.SpecReady.Browser || !strings.Contains(l, "ENOTFOUND") || !strings.Contains(l, "goes on without it") {
		t.Fatalf("%+v\n%s", st.SpecReady, l)
	}
	if b, err := e.Start(ctx, StartInput{Project: repo, Spec: "docs/shop.md"}); err != nil || reItem.FindString(b) == "" {
		t.Fatalf("%v\n%s", err, b)
	}
}

// A plan without journeys never hears of a browser.
func TestNoBrowserWithoutJourneys(t *testing.T) {
	repo := specRepo(t)
	noBrowser(t, "exit 1")
	e := newEngine(t, t.TempDir())
	item, _ := specIntake(t, e, repo)
	recordSpec(t, e, item, shopParts, []string{"S2"}, []obj{{"id": "Q1", "text": "Max items?", "line": 8, "assume": "10"}})
	if offer := setupOffer(intakeState(t, e, item)); strings.Contains(offer, "browser") || strings.Contains(offer, "Chromium") {
		t.Errorf("%s", offer)
	}
	finishIntake(t, e, item)
	st := intakeState(t, e, item)
	if st.SpecSetup != nil && st.SpecSetup.Browser != "" || st.SpecReady != nil && (st.SpecReady.Browser || st.SpecReady.NoBrowser != "") {
		t.Errorf("%+v %+v", st.SpecSetup, st.SpecReady)
	}
}

func TestCleanRemovesUnusedBrowserTools(t *testing.T) {
	t.Parallel()
	home := connectedHome(t, Version)
	e := New(home, "user")
	write(t, home, "browser/playwright-1.0.0-axe-1.0.0/used-by-0.0.1", "")
	for _, dry := range []bool{true, false} {
		out, err := e.cleanBrowsers(dry)
		_, serr := os.Stat(filepath.Join(home, "browser/playwright-1.0.0-axe-1.0.0"))
		if err != nil || !strings.Contains(out, "playwright-1.0.0-axe-1.0.0") || (serr == nil) != dry {
			t.Errorf("dry %t: %v %q %v", dry, err, out, serr)
		}
	}
}
