package journey

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseEveryStepForm(t *testing.T) {
	for in, want := range map[string]Step{
		`open /`:                               {Do: "open", A: "/"},
		`open /plants?sort=price#top`:          {Do: "open", A: "/plants?sort=price#top"},
		`reload`:                               {Do: "reload"},
		`press Tab`:                            {Do: "press", A: "Tab"},
		`press Shift+Tab`:                      {Do: "press", A: "Shift+Tab"},
		`width 360`:                            {Do: "width", A: "360"},
		`click "Add to basket"`:                {Do: "click", A: "Add to basket"},
		`in "Aloe Vera" click "Add to basket"`: {Do: "click", A: "Add to basket", In: "Aloe Vera"},
		`type "aloe" into "Search"`:            {Do: "type", A: "aloe", B: "Search"},
		`type "" into "Search"`:                {Do: "type", A: "", B: "Search"},
		`choose "Price: low" in "Sort by"`:     {Do: "choose", A: "Price: low", B: "Sort by"},
		`see "1 item"`:                         {Do: "see", A: "1 item"},
		`don't see "Tulsi"`:                    {Do: "don't see", A: "Tulsi"},
		`don’t see "Tulsi"`:                    {Do: "don't see", A: "Tulsi"},
		`in "Your basket" see "1"`:             {Do: "see", A: "1", In: "Your basket"},
		`in "Your basket" don't see "Tulsi"`:   {Do: "don't see", A: "Tulsi", In: "Your basket"},
		`see "Title" empty`:                    {Do: "empty", A: "Title"},
		`see "Aloe" before "Tulsi"`:            {Do: "before", A: "Aloe", B: "Tulsi"},
		`  see   "a \"quoted\" word"  `:        {Do: "see", A: `a "quoted" word`},
		`type "Shop {id}" into "Name"`:         {Do: "type", A: "Shop {id}", B: "Name"},
	} {
		got, err := ParseStep(in)
		if err != nil || got != want {
			t.Errorf("%s: %+v, %v; want %+v", in, got, err, want)
		}
	}
}

func TestWidthsAJourneyRunsAt(t *testing.T) {
	for want, steps := range map[int][]string{
		2: {"open /", `see "Menu"`, "width 360", `see "Close"`},
		1: {"open /", "width 360", `see "Menu"`},
	} {
		if got := (Journey{Steps: steps}).Widths(); len(got) != want {
			t.Errorf("%v: %v", steps, got)
		}
	}
}

func TestParseStepRefuses(t *testing.T) {
	for in, want := range map[string]string{
		`wait 5`:                                 "is not a step",
		`click Add`:                              "is not a step",
		`see ""`:                                 "empty",
		`click " "`:                              "empty",
		`open plants`:                            "starts with /",
		`open //evil.example/x`:                  "path in the app",
		`open http://evil.example/`:              "starts with /",
		`open /a\b`:                              "path in the app",
		`width 99`:                               "240 to 3840",
		`press ;`:                                "is not a step",
		`see "` + strings.Repeat("x", 201) + `"`: "200 characters",
	} {
		if _, err := ParseStep(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v; want %q", in, err, want)
		}
	}
	// The refusal shows the forms, so one try is enough to fix it.
	_, err := ParseStep("wait 5")
	for _, f := range []string{`open /path`, `in "Y" click "X"`, `type "text" into "X"`, `see "A" before "B"`, `don't see "text"`} {
		if !strings.Contains(err.Error(), f) {
			t.Errorf("the refusal lacks %s: %v", f, err)
		}
	}
}

func good() Journey {
	return Journey{ID: "J1", Title: "Fill a basket", After: "P4", Covers: []string{"P4:1"}, Steps: []string{"open /", `click "Add"`, `see "1 item"`}}
}

func TestJourneyProblems(t *testing.T) {
	if p := good().Problems(); len(p) != 0 {
		t.Fatal(p)
	}
	for want, mut := range map[string]func(*Journey){
		`journey id "X1"`:                 func(j *Journey) { j.ID = "X1" },
		"title must be":                   func(j *Journey) { j.Title = "" },
		`after "4"`:                       func(j *Journey) { j.After = "4" },
		`covers "4"`:                      func(j *Journey) { j.Covers = []string{"4"} },
		"covers P3:1, but it runs":        func(j *Journey) { j.Covers = []string{"P3:1"} },
		"no steps":                        func(j *Journey) { j.Steps = nil },
		"11 steps":                        func(j *Journey) { j.Steps = append([]string{"open /"}, slicesRepeat(`see "x"`, 10)...) },
		"step 1 must be open":             func(j *Journey) { j.Steps = j.Steps[1:] },
		"step 2":                          func(j *Journey) { j.Steps[1] = "klick" },
		"nothing is checked after step 2": func(j *Journey) { j.Steps = j.Steps[:2] },
	} {
		j := good()
		mut(&j)
		p := strings.Join(j.Problems(), "\n")
		if !strings.Contains(p, want) || !strings.Contains(p, j.ID) {
			t.Errorf("want %q in:\n%s", want, p)
		}
	}
}

func slicesRepeat(s string, n int) []string {
	var out []string
	for range n {
		out = append(out, s)
	}
	return out
}

func TestAppProblems(t *testing.T) {
	for _, a := range []App{
		{Start: "npm start", URL: "http://localhost:$PORT"},
		{Start: "npm start", URL: "http://127.0.0.1:3000/"},
		{Static: "site"}, {Static: "."},
	} {
		if p := a.Problems(); len(p) != 0 {
			t.Errorf("%+v: %v", a, p)
		}
	}
	for want, a := range map[string]App{
		"start and url, or static":  {},
		"not both":                  {Start: "x", URL: "http://localhost:$PORT", Static: "site"},
		"needs url":                 {Start: "npm start"},
		"this machine":              {Start: "x", URL: "http://example.com:80"},
		"needs a port":              {Start: "x", URL: "http://localhost"},
		"no path":                   {Start: "x", URL: "http://localhost:$PORT/shop"},
		"not an http address":       {Start: "x", URL: "localhost:3000"},
		"folder inside the project": {Static: "../x"},
	} {
		if p := strings.Join(a.Problems(), "\n"); !strings.Contains(p, want) {
			t.Errorf("%+v: want %q in %q", a, want, p)
		}
	}
}

// The digest names what is run: another step, or another way to start the app, is another
// check, so an old pass can't stand for it. A title isn't run.
func TestDigest(t *testing.T) {
	app := App{Start: "npm start", URL: "http://localhost:$PORT"}
	d := good().Digest(app)
	if !reflect.DeepEqual(d, good().Digest(app)) || len(d) != 12 {
		t.Fatal(d)
	}
	same := good()
	same.Title, same.Covers, same.After = "Other", nil, "P5"
	if same.Digest(app) != d {
		t.Error("a title, covers or after changed the digest")
	}
	other := good()
	other.Steps[2] = `see "2 items"`
	if other.Digest(app) == d || good().Digest(App{Static: "site"}) == d {
		t.Error("a changed step or app kept the digest")
	}
}

// A plan needn't say that a journey starts on the first page.
func TestStartOpen(t *testing.T) {
	for in, want := range map[string]string{
		`see "x"`:                 `open /|see "x"`,
		`width 360|see "x"`:       `open /|width 360|see "x"`,
		`width 360|open /a|see x`: `open /a|width 360|see x`,
		`open /b|see "x"`:         `open /b|see "x"`,
	} {
		j := Journey{Steps: strings.Split(in, "|")}
		if j.StartOpen(); strings.Join(j.Steps, "|") != want {
			t.Errorf("%s: %q", in, j.Steps)
		}
	}
}
