package engine

import (
	"encoding/base64"
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/journey"
	"github.com/iD024/ship/internal/spec"
)

// allBuilt is a finished run with a line only a person can judge.
func allBuilt(t *testing.T, gone bool) (*conductFx, string) {
	t.Helper()
	f, b := journeyRun(t, noBuild, false)
	b.gone, b.note = gone, `text touches the screen edge: "<b>Pay</b>"`
	tamper(t, f.repo, func(p *spec.Plan) {
		p.Parts[0].Accept[0], p.Parts[1].Accept[0] = "The cart looks tidy", "Paying looks tidy"
	})
	f.next(t, NextInput{})
	write(t, f.repo, "page.html", shopP1)
	f.next(t, NextInput{Done: "T1"})
	write(t, f.repo, "b.txt", "beta\n")
	write(t, f.repo, "page.html", shopP2)
	r := f.next(t, NextInput{Done: "T1"})
	if r.Action != "done" {
		t.Fatalf("%+v", r)
	}
	return f, r.Report
}

const pagesFile = ".ship/runs/shop-pages.html"

func TestM40ReportHasAPageOfPictures(t *testing.T) {
	t.Parallel()
	f, report := allBuilt(t, false)
	has(t, report, "Clicked through in a browser:\n- J1 Add a plant: passed at phone and desktop width\n- J2 Pay: passed at phone and desktop width\n",
		"Pictures of the pages, with 2 things SHIP noticed: "+pagesFile)
	if strings.Contains(report, "touches the screen edge") {
		t.Error("what SHIP noticed is for the page, not for the agent")
	}
	page := read(t, f.repo, pagesFile)
	// J1 ran again after P2, so its picture shows the finished page.
	for _, w := range []string{"360", "1280"} {
		if n := strings.Count(html.UnescapeString(page), "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString([]byte(w+shopP2))); n != 2 {
			t.Errorf("%d pictures at %s px, not one for each journey", n, w)
		}
	}
	has(t, page, "J1 Add a plant", "click &#34;Add to cart&#34;", "The cart looks tidy", "Paying looks tidy", "&lt;b&gt;Pay&lt;/b&gt;")
	if first, second, _ := strings.Cut(page, "J2 Pay"); !strings.Contains(first, "The cart looks tidy") || !strings.Contains(second, "Paying looks tidy") {
		t.Error("a line isn't beside the picture of its part")
	}
	for _, bad := range []string{"<script", "http://", "https://"} {
		if strings.Contains(page, bad) {
			t.Errorf("the page has %s: it must work alone", bad)
		}
	}
	sh(t, f.repo, "git check-ignore -q "+pagesFile)
	// One passing picture per journey and width is kept, however often it ran.
	if kept, _ := filepath.Glob(filepath.Join(f.e.projectDir(mustPid(t, f.e, f.repo)), "shots", "*", "*")); len(kept) != 4 {
		t.Errorf("%d pictures kept: %v", len(kept), kept)
	}
}

func TestM40ReportWithoutABrowserHasNoPage(t *testing.T) {
	t.Parallel()
	f, report := allBuilt(t, true)
	has(t, report, "Clicked through in a browser:\n- J1 Add a plant: not checked in a browser\n- J2 Pay: not checked in a browser\n")
	if _, err := os.Stat(filepath.Join(f.repo, pagesFile)); err == nil || strings.Contains(report, "Pictures") {
		t.Errorf("a page without pictures\n%s", report)
	}
}

// Working a page by keyboard is something a journey shows.
func TestM40AJourneyCanProveAFloorLine(t *testing.T) {
	t.Parallel()
	p := spec.Plan{Preset: "web-app"}
	if !strings.Contains(strings.Join(uncoveredFloor(p), "\n"), "W-keys") {
		t.Fatal("covered by nothing")
	}
	p.Journeys = []journey.Journey{{ID: "J1", Floor: []string{"W-keys"}}}
	if strings.Contains(strings.Join(uncoveredFloor(p), "\n"), "W-keys") || !strings.Contains(floorSummary(p), "main flow works by keyboard): J1") {
		t.Errorf("%v\n%s", uncoveredFloor(p), floorSummary(p))
	}
}
