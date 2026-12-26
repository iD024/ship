// Package journey reads and runs journeys: short click-throughs of the app a spec asks for,
// in the words a person reads on the page. They are written with the plan, before the code,
// and SHIP runs them in a hidden browser.
package journey

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits of a plan's journeys. Each one costs seconds on every later part.
const (
	Max      = 5
	maxSteps = 10
	maxText  = 200
)

// App says how to open what was built: a command that serves it at URL, or a folder of
// finished files that SHIP serves itself.
type App struct {
	Start  string `json:"start,omitempty"`
	URL    string `json:"url,omitempty"`
	Static string `json:"static,omitempty"`
}

// Journey is one click-through. It first runs when the part After is finished, and Covers
// names the accept lines of that part it proves ("P4:1").
type Journey struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	After  string   `json:"after"`
	Covers []string `json:"covers,omitempty"`
	Floor  []string `json:"floor,omitempty"` // ids of the preset's floor it proves
	Steps  []string `json:"steps"`
}

// Step is a parsed step, as the browser script gets it.
type Step struct {
	Do string `json:"do"`
	A  string `json:"a,omitempty"`
	B  string `json:"b,omitempty"`
	In string `json:"in,omitempty"`
}

// Forms lists every step there is, for the plan format and for a refusal.
const Forms = `open /path; click "X"; type "text" into "X"; choose "option" in "X"; press Tab; reload; width 360; see "text"; don't see "text"; see "A" before "B"; see "X" empty; and inside the card, row or section that shows Y: in "Y" click "X", in "Y" see "text", in "Y" don't see "text"`

const quoted = `"((?:[^"\\]|\\.)*)"`

// stepForms are the forms of a step. The fields say which group is A, B and In.
var stepForms = []struct {
	do       string
	re       *regexp.Regexp
	a, b, in int
}{
	{"open", regexp.MustCompile(`^open (\S+)$`), 1, 0, 0},
	{"reload", regexp.MustCompile(`^reload$`), 0, 0, 0},
	{"press", regexp.MustCompile(`^press ([A-Za-z0-9]+(?:\+[A-Za-z0-9]+)*)$`), 1, 0, 0},
	{"width", regexp.MustCompile(`^width ([0-9]{1,5})$`), 1, 0, 0},
	{"type", regexp.MustCompile(`^type ` + quoted + ` into ` + quoted + `$`), 1, 2, 0},
	{"choose", regexp.MustCompile(`^choose ` + quoted + ` in ` + quoted + `$`), 1, 2, 0},
	{"before", regexp.MustCompile(`^see ` + quoted + ` before ` + quoted + `$`), 1, 2, 0},
	{"empty", regexp.MustCompile(`^see ` + quoted + ` empty$`), 1, 0, 0},
	{"click", regexp.MustCompile(`^(?:in ` + quoted + ` )?click ` + quoted + `$`), 2, 0, 1},
	{"don't see", regexp.MustCompile(`^(?:in ` + quoted + ` )?don['’]t see ` + quoted + `$`), 2, 0, 1},
	{"see", regexp.MustCompile(`^(?:in ` + quoted + ` )?see ` + quoted + `$`), 2, 0, 1},
}

var (
	reOutside = regexp.MustCompile(quoted + `|\s+`)
	reEscaped = regexp.MustCompile(`\\(.)`)
)

// ParseStep reads one step.
func ParseStep(text string) (Step, error) {
	// Extra spaces between the words don't matter; inside quotes they are the owner's.
	line := reOutside.ReplaceAllStringFunc(strings.TrimSpace(text), func(m string) string {
		if m[0] == '"' {
			return m
		}
		return " "
	})
	for _, f := range stepForms {
		m := f.re.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		s := Step{Do: f.do}
		for _, g := range []struct {
			to    *string
			group int
		}{{&s.A, f.a}, {&s.B, f.b}, {&s.In, f.in}} {
			if g.group == 0 {
				continue
			}
			*g.to = m[g.group]
			if f.do != "open" {
				*g.to = reEscaped.ReplaceAllString(*g.to, "$1")
			}
			if utf8.RuneCountInString(*g.to) > maxText {
				return Step{}, fmt.Errorf("a text is at most %d characters", maxText)
			}
		}
		// Only an emptied field may be empty.
		if f.do != "type" && f.a > 0 && strings.TrimSpace(s.A) == "" || f.b > 0 && strings.TrimSpace(s.B) == "" || strings.HasPrefix(line, "in ") && strings.TrimSpace(s.In) == "" {
			return Step{}, fmt.Errorf("%s: the text in quotes is empty", text)
		}
		return s, s.problem()
	}
	return Step{}, fmt.Errorf("%q is not a step. Steps are: %s", text, Forms)
}

func (s Step) problem() error {
	switch s.Do {
	case "open":
		if s.A[0] != '/' {
			return fmt.Errorf("open %s: the path starts with /, and the address comes from app", s.A)
		}
		if strings.HasPrefix(s.A, "//") || strings.Contains(s.A, `\`) {
			return fmt.Errorf("open %s: use a path in the app, such as /plants", s.A)
		}
	case "width":
		if n, _ := strconv.Atoi(s.A); n < 240 || n > 3840 {
			return fmt.Errorf("width %s: use 240 to 3840", s.A)
		}
	}
	return nil
}

// acts reports whether the step does something whose result has to be looked at.
func (s Step) acts() bool {
	return !slices.Contains([]string{"see", "don't see", "before", "empty"}, s.Do)
}

var (
	reID     = regexp.MustCompile(`^J[0-9]{1,2}$`)
	rePart   = regexp.MustCompile(`^P[0-9]{1,3}$`)
	reCovers = regexp.MustCompile(`^(P[0-9]{1,3}):([0-9]{1,2})$`)
)

// Line is an accept line a journey covers: the part and its line, from 1.
type Line struct {
	Part string
	N    int
}

// widths are a phone and a desktop.
var widths = []int{360, 1280}

// Widths are the page widths the journey runs at: both, unless it sets one of its own
// before it does anything on the page.
func (j Journey) Widths() []int {
	for _, text := range j.Steps {
		s, _ := ParseStep(text)
		if n, _ := strconv.Atoi(s.A); s.Do == "width" && n > 0 {
			return []int{n}
		}
		if s.Do != "open" {
			break
		}
	}
	return widths
}

// StartOpen puts the journey's first page first, where the plan left it out or named a width
// before it.
func (j *Journey) StartOpen() {
	if len(j.Steps) == 0 || strings.HasPrefix(j.Steps[0], "open ") {
		return
	}
	steps, first := slices.Clone(j.Steps), "open /"
	if strings.HasPrefix(steps[0], "width ") && len(steps) > 1 && strings.HasPrefix(steps[1], "open ") {
		first = steps[1]
		steps = slices.Delete(steps, 1, 2)
	}
	j.Steps = append([]string{first}, steps...)
}

// Lines are the accept lines the journey covers.
func (j Journey) Lines() []Line {
	var out []Line
	for _, c := range j.Covers {
		if m := reCovers.FindStringSubmatch(c); m != nil {
			n, _ := strconv.Atoi(m[2])
			out = append(out, Line{m[1], n})
		}
	}
	return out
}

// Problems lists what is wrong with the journey itself; the plan checks what it refers to.
func (j Journey) Problems() []string {
	var out []string
	add := func(f string, a ...any) {
		out = append(out, "journey "+j.ID+": "+fmt.Sprintf(f, a...))
	}
	if !reID.MatchString(j.ID) {
		out = append(out, fmt.Sprintf("journey id %q: use J1, J2, …", j.ID))
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(j.Title)); n < 1 || n > 80 {
		add("title must be 1-80 characters")
	}
	if !rePart.MatchString(j.After) {
		add("after %q: name the part whose finish first runs it, like P4", j.After)
	}
	for _, c := range j.Covers {
		m := reCovers.FindStringSubmatch(c)
		switch {
		case m == nil:
			add("covers %q: write part:line, like P4:1", c)
		case m[1] != j.After && rePart.MatchString(j.After):
			add("covers %s, but it runs after %s: a journey proves lines of the part it runs after", c, j.After)
		}
	}
	if len(j.Steps) == 0 {
		add("it has no steps")
		return out
	}
	if len(j.Steps) > maxSteps {
		add("%d steps (at most %d): split it, or drop what another journey shows", len(j.Steps), maxSteps)
	}
	last := 0 // the last step nothing was checked after
	for i, text := range j.Steps {
		s, err := ParseStep(text)
		if err != nil {
			add("step %d: %v", i+1, err)
			last = 0
			continue
		}
		if i == 0 && s.Do != "open" {
			add("step 1 must be open /path")
		}
		if last = 0; s.acts() {
			last = i + 1
		}
	}
	if last > 0 {
		add("nothing is checked after step %d: end with a see or don't see", last)
	}
	return out
}

// Problems lists what is wrong with the app entry.
func (a App) Problems() []string {
	var out []string
	add := func(f string, v ...any) { out = append(out, "app: "+fmt.Sprintf(f, v...)) }
	const example = `{"start":"npm start","url":"http://localhost:$PORT"}`
	switch {
	case a == (App{}):
		add("give start and url, or static (a folder of finished files): %s", example)
	case a.Static != "" && (a.Start != "" || a.URL != ""):
		add("give start and url, or static, not both")
	case a.Static != "":
		if c := path.Clean(a.Static); path.IsAbs(c) || c == ".." || strings.HasPrefix(c, "../") || strings.Contains(a.Static, `\`) {
			add("static %q: use a folder inside the project", a.Static)
		}
	case a.Start == "" || a.URL == "":
		add("start needs url, and url needs start: %s", example)
	default:
		if utf8.RuneCountInString(a.Start) > 300 {
			add("start is at most 300 characters")
		}
		if err := checkURL(a.URL); err != nil {
			add("url %q: %v, for example http://localhost:$PORT", a.URL, err)
		}
	}
	return out
}

// checkURL takes only an address on this machine, so that a journey never presses buttons
// on a real site.
func checkURL(s string) error {
	u, err := url.Parse(strings.Replace(s, "$PORT", "1", 1))
	switch {
	case err != nil || u.Scheme != "http" || u.Host == "":
		return fmt.Errorf("it is not an http address")
	case u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1":
		return fmt.Errorf("it must be on this machine")
	case u.Port() == "":
		return fmt.Errorf("it needs a port")
	case strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil:
		return fmt.Errorf("it has no path; the open steps do")
	}
	return nil
}

// Digest names exactly what a run of the journey does, so changed steps, or another way to
// start the app, can't use an old pass.
func (j Journey) Digest(a App) string {
	b, _ := json.Marshal(struct {
		App   App
		Steps []string
	}{a, j.Steps})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:6])
}

// Renamed compares the journey with a changed one. ok says that only the names of buttons,
// fields and lists differ, which are listed: the app may call them something else than the
// plan guessed. What is typed, chosen and seen is what the owner agreed to.
func (j Journey) Renamed(to Journey) (names []string, ok bool) {
	a, b := j, to
	a.Steps, b.Steps = nil, nil
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	if len(j.Steps) != len(to.Steps) || string(x) != string(y) {
		return nil, false
	}
	for i := range j.Steps {
		was, err := ParseStep(j.Steps[i])
		now, err2 := ParseStep(to.Steps[i])
		if err != nil || err2 != nil {
			return nil, false
		}
		from, name := was.control(), now.control()
		if from != nil && name != nil && *from != *name {
			names = append(names, fmt.Sprintf("%s step %d: %q is now %q", j.ID, i+1, *from, *name))
			*from = *name
		}
		if was != now {
			return nil, false
		}
	}
	return names, true
}

// control is the name of the button, field or list the step uses, or nil.
func (s *Step) control() *string {
	switch s.Do {
	case "click", "empty":
		return &s.A
	case "type", "choose":
		return &s.B
	}
	return nil
}
