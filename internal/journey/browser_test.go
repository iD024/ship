package journey

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// realBrowser is a browser for the tests that need one. SHIP_TEST_BROWSER is a folder with
// playwright-core and axe-core in node_modules; SHIP_TEST_CHROME is the browser's path.
func realBrowser(t *testing.T) Browser {
	t.Helper()
	dir, exe := os.Getenv("SHIP_TEST_BROWSER"), os.Getenv("SHIP_TEST_CHROME")
	if dir == "" || exe == "" {
		t.Skip("set SHIP_TEST_BROWSER and SHIP_TEST_CHROME to run the browser tests")
	}
	n, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	return Browser{Node: n, Dir: dir, Exes: []string{exe}, noSandbox: os.Getuid() == 0}
}

// shop copies the test shop and applies changes: file, old text, new text.
func shop(t *testing.T, changes ...[3]string) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{"index.html", "shop.css", "shop.js"} {
		b, err := os.ReadFile(filepath.Join("testdata/shop", f))
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		for _, c := range changes {
			if c[0] == f {
				if !strings.Contains(text, c[1]) {
					t.Fatalf("%s has no %q", f, c[1])
				}
				text = strings.Replace(text, c[1], c[2], 1)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func steps(s ...string) Journey {
	return Journey{ID: "J1", Title: "Shop", After: "P1", Steps: s}
}

var basketJourney = steps("open /", `type "aloe" into "Search"`, `don't see "Tulsi"`, `in "Aloe Vera" click "Add to basket"`,
	`in "Aloe Vera" click "Add to basket"`, `in "Your basket" see "2"`, "reload", `in "Your basket" see "2"`)

func TestBrowserCleanShop(t *testing.T) {
	t.Parallel()
	b := realBrowser(t)
	for name, j := range map[string]Journey{
		// The second click is the regression of the laptop try-out: by then the basket shows
		// the plant too.
		"basket": basketJourney,
		"sort": steps("open /", `see "Aloe Vera" before "Tulsi"`, `choose "Price: low to high" in "Sort by"`, `see "Tulsi" before "Aloe Vera"`,
			`in "Tulsi" see "₹99"`, `in "Tulsi" don't see "Out of stock"`, `in "Fern" see "Out of stock"`),
		"empty":    steps("open /", `type "zzz" into "Search"`, `don't see "Tulsi"`, `type "" into "Search"`, `see "Search" empty`, `see "Tulsi"`),
		"keyboard": steps("open /", "width 700", "press Tab", "press T", "press u", `don't see "Fern"`, `see "Tulsi"`),
	} {
		shots := t.TempDir()
		r, err := Run(context.Background(), shop(t), App{Static: "."}, j, b, shots)
		if err != nil || r.Outcome != Passed {
			t.Errorf("%s: %v\n%s", name, err, r)
			continue
		}
		// The grey "Out of stock" (3.5:1) is worth a look and no failure.
		if name == "sort" && (len(r.Notes) != 1 || !strings.Contains(r.String(), "note: text is paler than the guideline (3.5") || strings.Contains(r.String(), "0.0 s")) {
			t.Errorf("%s: %s", name, r)
		}
		for _, w := range j.Widths() {
			if fi, err := os.Stat(filepath.Join(shots, fmt.Sprintf("J1-%d.jpg", w))); err != nil || fi.Size() < 1000 {
				t.Errorf("%s: picture at %d: %v", name, w, err)
			}
		}
	}
}

func TestBrowserPlantedFaults(t *testing.T) {
	t.Parallel()
	b := realBrowser(t)
	wide := `<div class="filters" style="width: 420px; flex-wrap: nowrap">`
	for name, c := range map[string]struct {
		change [3]string
		steps  *Journey
		want   string
		note   bool
	}{
		"dead button":     {[3]string{"shop.js", "() => add(name)", "() => {}"}, &basketJourney, `step 6, in "Your basket" see "2": not there after 5 s; around "Your basket" it reads: Your basket Items: 0`, false},
		"lost on reload":  {[3]string{"shop.js", "localStorage.setItem", "void "}, &basketJourney, `step 8, in "Your basket" see "2"`, false},
		"covered button":  {[3]string{"index.html", "</body>", `<div class="veil" style="position:fixed;inset:0"></div></body>`}, &basketJourney, `something lies over it: <div class="veil"`, false},
		"wrong sort":      {[3]string{"shop.js", "a[1] - b[1]", "b[1] - a[1]"}, ptr(steps("open /", `choose "Price: low to high" in "Sort by"`, `see "Tulsi" before "Aloe Vera"`)), `"Aloe Vera" comes first`, false},
		"hidden overflow": {[3]string{"index.html", `<div class="filters">`, wide}, nil, `cut off at the right edge of the page: "Sort by"`, false},
		"sideways":        {[3]string{"shop.css", "overflow-x: hidden;", "min-width: 432px;"}, nil, "the page scrolls sideways by ", false},
		"no name":         {[3]string{"index.html", "</h1>", `</h1><button><svg width="9" height="9"></svg></button>`}, nil, "no name a screen reader can say: <button>", false},
		"not emptied":     {[3]string{"index.html", "</body>", `<script>setInterval(() => { document.querySelector("input").value ||= "aloe" }, 20)</script></body>`}, ptr(steps("open /", `type "" into "Search"`, `see "Search" empty`)), `see "Search" empty`, false},
		"pale":            {[3]string{"shop.css", "color: #444", "color: #ccc"}, nil, "text is too pale to read (1.6:1, guideline 4.5:1): Open 9 am to 7 pm", false},
		"frozen":          {[3]string{"shop.js", "() => add(name)", "() => { for (;;); }"}, &basketJourney, "the page stopped responding", false},
		"new tab":         {[3]string{"index.html", "</h1>", `</h1><a href="/" target="_blank">Help</a>`}, ptr(steps("open /", `click "Help"`, `see "Leaf shop"`)), "a step opened a new tab, and SHIP stays in the first", true},
		"crash":           {[3]string{"shop.js", "draw();\ndrawBasket();", "draw();\ndrawBasket();\nmissing.call();"}, nil, "script error: missing is not defined (/shop.js:", false},
		"rejection":       {[3]string{"shop.js", "draw();\ndrawBasket();", "draw();\ndrawBasket();\nPromise.reject(new Error('late'));"}, nil, "script error: late", false},
		"missing file":    {[3]string{"index.html", "</h1>", `</h1><img src="gone.png" alt="">`}, nil, "404 for /gone.png", false},
		"cut off text":    {[3]string{"shop.css", ".note {", ".note { width: 60px; overflow: hidden; white-space: nowrap;"}, nil, `text is cut off: "Open 9 am to 7 pm"`, true},
		"overlap":         {[3]string{"shop.css", ".note {", ".note { margin-top: -40px;"}, nil, `texts overlap: "Leaf shop" and "Open 9 am to 7 pm"`, true},
		"edge":            {[3]string{"shop.css", "margin: 12px", "margin: 0"}, nil, "text touches the screen edge", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			j := steps("open /", `see "Leaf shop"`)
			if c.steps != nil {
				j = *c.steps
			}
			r, err := Run(context.Background(), shop(t, c.change), App{Static: "."}, j, b, "")
			if err != nil {
				t.Fatal(err)
			}
			want, in := Failed, r.Fails
			if c.note {
				want, in = Passed, r.Notes
			}
			found := false
			for _, f := range in {
				found = found || strings.Contains(r.line(f), c.want)
			}
			if r.Outcome != want || !found {
				t.Errorf("want %s with %q:\n%s", want, c.want, r)
			}
			if len(r.Fails) > 2 {
				t.Errorf("one fault, said more than twice:\n%s", r)
			}
		})
	}
	// The same fault on a page that hides its overflow in another way.
	r, err := Run(context.Background(), shop(t, [3]string{"index.html", `<div class="filters">`, wide}, [3]string{"shop.css", "overflow-x: hidden;", "overflow-x: clip;"}), App{Static: "."}, steps("open /", `see "Leaf shop"`), b, "")
	if err != nil || r.Outcome != Failed || !strings.Contains(r.String(), "cut off at the right edge") || strings.Contains(r.String(), "sideways") {
		t.Errorf("%v\n%s", err, r)
	}
}

func ptr[T any](v T) *T { return &v }

// What must not be reported: an off-screen menu, a scrolling row of cards, a hidden label, a
// long word shortened on purpose, a picture larger than its frame.
func TestBrowserNoFalseAlarms(t *testing.T) {
	t.Parallel()
	b := realBrowser(t)
	extra := `</h1>
<nav aria-label="Menu" style="position:fixed;top:0;left:100%;width:300px"><a href="#a">Hidden menu entry</a></nav>
<div style="display:flex;overflow-x:auto;gap:8px"><p style="flex:none;width:200px">Card one here</p><p style="flex:none;width:200px">Card two here</p><p style="flex:none;width:200px">Card three here</p></div>
<span style="position:absolute;width:1px;height:1px;overflow:hidden;clip:rect(0 0 0 0)">For screen readers</span>
<p style="width:90px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">A long line that is shortened</p>
<div style="width:100px;height:40px;overflow:hidden"><img alt="" src="data:image/gif;base64,R0lGODlhAQABAAAAACw=" width="900" height="40"></div>
<p style="animation:in .4s"><style>@keyframes in { from { opacity: 0 } }</style>Fades in</p>`
	r, err := Run(context.Background(), shop(t, [3]string{"index.html", "</h1>", extra}), App{Static: "."}, steps("open /", `see "Fades in"`), b, "")
	if err != nil || r.Outcome != Passed {
		t.Fatalf("%v\n%s", err, r)
	}
	for _, n := range r.Notes {
		if !strings.Contains(n.Text, "guideline") {
			t.Errorf("false alarm: %s", r.line(n))
		}
	}
}

// A card without the wanted button never gets its neighbour's, and the text of one card
// isn't looked for in the next.
func TestBrowserStaysInTheCard(t *testing.T) {
	t.Parallel()
	b := realBrowser(t)
	r, err := Run(context.Background(), shop(t), App{Static: "."}, steps("open /", `type "f" into "Search"`, `in "Fern" click "Add to basket"`, `see "1"`), b, "")
	if err != nil || r.Outcome != Failed || !strings.Contains(r.String(), `no "Add to basket" in the card, row or section that shows "Fern"`) {
		t.Fatalf("%v\n%s", err, r)
	}
	r, err = Run(context.Background(), shop(t), App{Static: "."}, steps("open /", `in "Fern" see "₹249"`), b, "")
	if err != nil || r.Outcome != Failed {
		t.Fatalf("%v\n%s", err, r)
	}
}

// The app's own kinds of answer: a "not found" page and a refused form are how an app may
// work; a server that breaks is not.
func TestBrowserServerAnswers(t *testing.T) {
	t.Parallel()
	b := realBrowser(t)
	root := t.TempDir()
	const server = `require("http").createServer((q, s) => {
  if (q.url === "/api") { s.statusCode = +process.argv[2]; return s.end("no"); }
  if (q.url === "/x") s.statusCode = 404;
  s.setHeader("content-type", "text/html");
  s.end("<!doctype html><html lang=en><title>t</title><style>body{margin:9px}</style><h1>Page " + q.url + "</h1><button onclick=\"fetch('/api').then(() => document.querySelector('h1').textContent = 'Refused')\">Send</button> <a href=https://example.com/>Away</a>");
}).listen(process.env.PORT);`
	if err := os.WriteFile(filepath.Join(root, "server.js"), []byte(server), 0o644); err != nil {
		t.Fatal(err)
	}
	app := func(code string) App { return App{Start: "node server.js " + code, URL: port} }
	for code, want := range map[string]Outcome{"401": Passed, "500": Failed} {
		r, err := Run(context.Background(), root, app(code), steps("open /x", `see "Page /x"`, `click "Send"`, `see "Refused"`), b, "")
		if err != nil || r.Outcome != want || !strings.Contains(r.String(), "note: 404 for /x") {
			t.Errorf("%s: %v\n%s", code, err, r)
		}
	}
	r, err := Run(context.Background(), root, app("200"), steps("open /", `click "Away"`, `see "Page /"`), b, "")
	if err != nil || !strings.Contains(r.String(), "leads to example.com, which SHIP doesn't open") {
		t.Errorf("%v\n%s", err, r)
	}
}

func TestBrowserThatDoesNotStart(t *testing.T) {
	t.Parallel()
	b := realBrowser(t)
	good := b.Exes[0]
	bad := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\necho 'error while loading shared libraries: libnss3.so' >&2\nexit 127\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.Exes = []string{bad}
	r, err := Run(context.Background(), shop(t), App{Static: "."}, good1(), b, "")
	if err != nil || r.Outcome != Unavailable || !strings.Contains(r.Why, "libnss3.so") {
		t.Errorf("%v\n%s", err, r)
	}
	b.Exes = []string{bad, good} // the next one is tried
	if r, err = Run(context.Background(), shop(t), App{Static: "."}, good1(), b, ""); err != nil || r.Outcome != Passed {
		t.Errorf("%v\n%s", err, r)
	}
}

func good1() Journey { return steps("open /", `see "Leaf shop"`) }
