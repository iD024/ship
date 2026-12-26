package spec

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/iD024/ship/internal/journey"
)

// Part is one deliverable: what one build item can finish and prove.
type Part struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Goal      string   `json:"goal"`
	Sections  []string `json:"sections"`
	Accept    []string `json:"accept,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
	Risk      string   `json:"risk,omitempty"`
	// Commands the engine runs in the checkout before the part is built.
	Setup []SetupCmd `json:"setup,omitempty"`
	// The part's task plan, written at intake and loaded into the part item.
	Tasks []Task `json:"tasks,omitempty"`
}

// TaskCriterion is a criterion a task proves. Covers lists the 1-based accept lines of
// the part that this criterion proves.
type TaskCriterion struct {
	ID     string `json:"id"`
	Expect string `json:"expect"`
	Check  string `json:"check"`
	Cwd    string `json:"cwd,omitempty"`
	Covers []int  `json:"covers,omitempty"`
	// Floor lists the preset floor ids (e.g. "F-tap") this criterion proves.
	Floor []string `json:"floor,omitempty"`
	// ExpectRed overrides the RED rule: true asks for a failing run even for
	// a command that isn't a test runner; false asks for none at all.
	ExpectRed *bool `json:"expect_red,omitempty"`
}

// SetupCmd is a command the engine runs: a part's setup, a task's pre and run.
type SetupCmd struct {
	Command  string `json:"command"`
	Cwd      string `json:"cwd,omitempty"`
	TimeoutS int    `json:"timeout_s,omitempty"`
}

// Gap is something the spec leaves out that the Lead found. A gap that ChangesBuild
// becomes a question (asked in the one batch); the others are assumptions.
type Gap struct {
	ID           string `json:"id"`
	Line         int    `json:"line,omitempty"`
	Kind         string `json:"kind"`
	Text         string `json:"text"`
	Recommended  string `json:"recommended,omitempty"`
	ChangesBuild bool   `json:"changes_build,omitempty"`
}

// Task is one unit of work a Builder can do: files it writes, what it consumes and
// produces, the criteria it proves, and the design sections it names.
type Task struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Writes    []string        `json:"writes,omitempty"`
	Consumes  []string        `json:"consumes,omitempty"`
	Produces  []string        `json:"produces,omitempty"`
	Criteria  []TaskCriterion `json:"criteria,omitempty"`
	DependsOn []string        `json:"depends_on,omitempty"`
	Design    []string        `json:"design,omitempty"`
	// Pre runs before the task is built.
	Pre []SetupCmd `json:"pre,omitempty"`
	// Run makes the task's generated files: the engine runs it once the task's
	// files are written, before its checks.
	Run []SetupCmd `json:"run,omitempty"`
}

// Extra is an improvement the spec doesn't ask for, offered with the plan. It is built only
// when the owner picks it: Lines then names the accept lines that make it, like "P1:11".
type Extra struct {
	ID    string   `json:"id"`
	Text  string   `json:"text"`
	Lines []string `json:"lines,omitempty"`
}

// DoneCheck is a check proposed for the charter's done_checks.
type DoneCheck struct {
	Name    string `json:"name"`
	Command string `json:"command"`
	Cwd     string `json:"cwd,omitempty"`
}

// Question is something the spec leaves open. With Assume the Lead's stated default
// decides it; without, the user must answer before a part it blocks is built.
type Question struct {
	ID     string   `json:"id"`
	Text   string   `json:"text"`
	Line   int      `json:"line,omitempty"`
	Assume string   `json:"assume,omitempty"`
	Blocks []string `json:"blocks,omitempty"`
}

// Plan is the Lead's reading of a spec.
type Plan struct {
	Parts     []Part     `json:"parts,omitempty"`
	Context   []string   `json:"context,omitempty"`
	Questions []Question `json:"questions,omitempty"`
	// Global constraints for every Builder, and proposed done checks.
	Constraints []string    `json:"constraints,omitempty"`
	DoneChecks  []DoneCheck `json:"done_checks,omitempty"`
	// Gaps found at intake (at most MaxGaps), the acceptance lines only a person
	// can judge (numbered 1.. across the parts in plan order), and the stack preset.
	Gaps   []Gap  `json:"gaps,omitempty"`
	Manual []int  `json:"manual,omitempty"`
	Preset string `json:"preset,omitempty"`
	// What the owner may add to the spec (at most MaxExtras).
	Extras []Extra `json:"extras,omitempty"`
	// Untracked or ignored folders the spec or plan names. A change to one
	// voids proof.
	Assets []string `json:"assets,omitempty"`
	// How to open the finished app, and the click-throughs SHIP runs on it in a browser.
	App      *journey.App      `json:"app,omitempty"`
	Journeys []journey.Journey `json:"journeys,omitempty"`
}

// Limits and formats, named so refusals can quote them.
const (
	MaxParts       = 40
	MaxConstraints = 20
	MaxDoneChecks  = 8
	MaxGaps        = 30
	MaxExtras      = 3
	MaxContextPct  = 25
	contextMinSize = 80 // lines; a short spec may be mostly context
)

// Format is the exact shape the engine accepts: what docs/ship/plan.json holds. It is shown
// once before the plan is written, and with a refusal; the tool schema doesn't describe it.
const Format = `One JSON object, for example {"parts":[{"id":"P1","title":"Cart","goal":"Add items to a cart","sections":["S3"],"accept":["Items can be added"],"depends_on":[],"risk":"routine","setup":[{"command":"npm install"}],"tasks":[{"id":"T1","title":"Cart model","writes":["src/cart.ts"],"consumes":[],"produces":["addItem"],"depends_on":[],"design":["Data model"],"pre":[{"command":"npm i zod"}],"run":[{"command":"node scripts/gen.mjs"}],"criteria":[{"id":"AC1","expect":"items can be added","check":"npm test -- cart","covers":[1],"floor":["F-tap"]}]}]}],"context":["S2"],"questions":[{"id":"Q1","text":"Max items?","line":8,"assume":"10","blocks":["P1"]}],"constraints":["Stack: …"],"done_checks":[{"name":"test","command":"npm test"}],"gaps":[{"id":"G1","line":3,"kind":"state","text":"…","recommended":"…","changes_build":false}],"manual":[2],"app":{"start":"npm start","url":"http://localhost:$PORT"},"journeys":[{"id":"J1","title":"Fill a basket","after":"P1","covers":["P1:1"],"steps":["open /","in \"Aloe Vera\" click \"Add\"","see \"1 item\""]}],"extras":[{"id":"E1","text":"…"}]}. Leave out what isn't needed; a criterion may also set expect_red, a command timeout_s, and both cwd. A task's run = commands between writing and checking: list what generates images or other files. A gap's line is the spec's line, its kind error_path, state, data, platform, contradiction, floor or other; one with changes_build is asked by itself: no question for it. manual = the accept lines only a person can judge, numbered from 1 across the parts. For a web app, journeys are click-throughs SHIP runs in a hidden browser after the part named in after, and after each later part; a line one covers needs no criterion, nor does a task of that part that makes only such lines, and floor names the preset's floor it proves (a flow by keyboard: press Tab, press Enter). Typing replaces a field's text: prove one was emptied with see "X" empty. app opens it: start and url, or static = a folder of built files. Steps: ` + journey.Forms + `. {id} in a text is new on each run. Limits: title<=80, goal<=400, accept<=12 lines quoted from the spec, or as your pick for a question changes them, text and assume<=300 (leave assume out to ask the user), constraints<=20 lines of <=200 chars, 5 journeys of <=10 steps.`

var (
	rePart    = regexp.MustCompile(`^P[0-9]{1,3}$`)
	reQuest   = regexp.MustCompile(`^Q[0-9]{1,3}$`)
	reSection = regexp.MustCompile(`^S[0-9]{1,5}$`)
	reTaskID  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,15}$`)
)

// ValidQuestionID reports whether s has the form of a question id.
func ValidQuestionID(s string) bool { return reQuest.MatchString(s) }

// Normalize fills defaults: an empty risk is routine.
func (p *Plan) Normalize() {
	for i := range p.Parts {
		p.Parts[i].Risk = strings.ToLower(strings.TrimSpace(p.Parts[i].Risk))
		if p.Parts[i].Risk == "" {
			p.Parts[i].Risk = "routine"
		}
	}
	for i := range p.Journeys {
		p.Journeys[i].StartOpen()
	}
}

// Part returns the part with this id, or nil.
func (p Plan) Part(id string) *Part {
	for i := range p.Parts {
		if p.Parts[i].ID == id {
			return &p.Parts[i]
		}
	}
	return nil
}

// Question returns the question with this id, or nil.
func (p Plan) Question(id string) *Question {
	for i := range p.Questions {
		if p.Questions[i].ID == id {
			return &p.Questions[i]
		}
	}
	return nil
}

// Merge upserts parts and questions by id (the first sighting fixes the order) and takes
// the new context when it has any.
func Merge(old, add Plan) Plan {
	out := Plan{Context: old.Context, Constraints: old.Constraints, DoneChecks: old.DoneChecks, Gaps: slices.Clone(old.Gaps), Manual: old.Manual, Preset: old.Preset, Assets: old.Assets, App: old.App, Journeys: slices.Clone(old.Journeys), Extras: slices.Clone(old.Extras)}
	for _, p := range old.Parts {
		out.Parts = append(out.Parts, p)
	}
	for _, p := range add.Parts {
		if i := indexPart(out.Parts, p.ID); i >= 0 {
			out.Parts[i] = p
		} else {
			out.Parts = append(out.Parts, p)
		}
	}
	for _, q := range old.Questions {
		out.Questions = append(out.Questions, q)
	}
	for _, q := range add.Questions {
		if i := indexQuestion(out.Questions, q.ID); i >= 0 {
			out.Questions[i] = q
		} else {
			out.Questions = append(out.Questions, q)
		}
	}
	if len(add.Context) > 0 {
		out.Context = add.Context
	}
	if len(add.Constraints) > 0 {
		out.Constraints = add.Constraints
	}
	if len(add.DoneChecks) > 0 {
		out.DoneChecks = add.DoneChecks
	}
	for _, g := range add.Gaps {
		if i := slices.IndexFunc(out.Gaps, func(o Gap) bool { return o.ID == g.ID }); i >= 0 {
			out.Gaps[i] = g
		} else {
			out.Gaps = append(out.Gaps, g)
		}
	}
	for _, x := range add.Extras {
		if i := slices.IndexFunc(out.Extras, func(o Extra) bool { return o.ID == x.ID }); i >= 0 {
			out.Extras[i] = x
		} else {
			out.Extras = append(out.Extras, x)
		}
	}
	// The numbers count accept lines across the parts, so a changed part moves them. An empty
	// list, unlike none, takes every mark back.
	if add.Manual != nil {
		out.Manual = add.Manual
	} else {
		out.Manual = MoveManual(old, out.Parts)
	}
	if add.App != nil {
		out.App = add.App
	}
	for _, j := range add.Journeys {
		if i := slices.IndexFunc(out.Journeys, func(o journey.Journey) bool { return o.ID == j.ID }); i >= 0 {
			out.Journeys[i] = j
		} else {
			out.Journeys = append(out.Journeys, j)
		}
	}
	if add.Preset != "" {
		out.Preset = add.Preset
	}
	out.Normalize()
	return out
}

// MoveManual gives the numbers of old's manual lines in parts, a later version of its parts.
// A line is found by its part and text; one reworded in place, in a part that still has as
// many lines, keeps its mark, and one that is gone loses it.
func MoveManual(old Plan, parts []Part) []int {
	var out []int
	off := 0
	for i, was := range old.Parts {
		marked := old.manualIn(i, off)
		off += len(was.Accept)
		at := 0
		for _, now := range parts {
			if now.ID == was.ID {
				for n := range was.Accept {
					if to := movedLine(was.Accept, now.Accept, n); marked[n+1] && to >= 0 {
						out = append(out, at+to+1)
					}
				}
				break
			}
			at += len(now.Accept)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// movedLine is the index in now of line n of was, or -1. Of equal lines the k-th stays the
// k-th.
func movedLine(was, now []string, n int) int {
	k := 0
	for _, l := range was[:n] {
		if l == was[n] {
			k++
		}
	}
	for i, l := range now {
		if l == was[n] {
			if k == 0 {
				return i
			}
			k--
		}
	}
	if len(was) == len(now) && !slices.Contains(was, now[n]) {
		return n
	}
	return -1
}

func indexPart(ps []Part, id string) int {
	for i := range ps {
		if ps[i].ID == id {
			return i
		}
	}
	return -1
}

func indexQuestion(qs []Question, id string) int {
	for i := range qs {
		if qs[i].ID == id {
			return i
		}
	}
	return -1
}

func between(s string, lo, hi int) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(s))
	return n >= lo && n <= hi
}

// Validate lists what is wrong with a plan. Format problems are always reported; the
// cross-checks against the outline (and the whole-plan rules) only when final.
func Validate(p Plan, o Outline, final bool) []string {
	var out []string
	add := func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) }
	seenP, seenQ := map[string]bool{}, map[string]bool{}
	off := 0
	for _, a := range p.Assets {
		if a == "" || strings.HasPrefix(a, "/") || strings.HasPrefix(a, ".") || strings.Contains(a, "..") || strings.ContainsAny(a, "*?\\") || strings.HasSuffix(a, "/") {
			add("asset %q: use a folder path inside the project like notes or assets/raw (no leading dot or slash, no wildcards)", a)
		}
	}
	for i, x := range p.Parts {
		id := x.ID
		switch {
		case !rePart.MatchString(id):
			add("part id %q: use P1, P2, … (up to 3 digits)", id)
			id = "?"
		case seenP[id]:
			add("part %s appears twice", id)
		}
		seenP[id] = true
		if !between(x.Title, 1, 80) {
			add("part %s: title must be 1-80 characters", id)
		}
		if !between(x.Goal, 1, 400) {
			add("part %s: goal must be 1-400 characters", id)
		}
		if len(x.Sections) == 0 {
			add("part %s: sections needs at least one section id (e.g. \"S2\")", id)
		}
		for _, s := range x.Sections {
			if !reSection.MatchString(s) {
				add("part %s: section %q is not an id like S2", id, s)
			}
		}
		if len(x.Accept) > 12 {
			add("part %s: accept has %d lines (at most 12); split the part", id, len(x.Accept))
		}
		for _, a := range x.Accept {
			if !between(a, 1, 300) {
				add("part %s: each accept line must be 1-300 characters", id)
				break
			}
		}
		for _, d := range x.DependsOn {
			if !rePart.MatchString(d) {
				add("part %s: depends_on %q is not a part id", id, d)
			}
		}
		switch x.Risk {
		case "", "routine", "standard", "sensitive":
		default:
			add("part %s: risk must be routine, standard or sensitive; got %q", id, x.Risk)
		}
		out = append(out, setupProblems(fmt.Sprintf("part %s: setup", id), x.Setup)...)
		out = append(out, validateTasks(id, x, final, p.provenElsewhere(i, off))...)
		off += len(x.Accept)
	}
	for _, q := range p.Questions {
		id := q.ID
		switch {
		case !reQuest.MatchString(id):
			add("question id %q: use Q1, Q2, … (up to 3 digits)", id)
			id = "?"
		case seenQ[id]:
			add("question %s appears twice", id)
		}
		seenQ[id] = true
		if !between(q.Text, 1, 300) {
			add("question %s: text must be 1-300 characters", id)
		}
		if utf8.RuneCountInString(q.Assume) > 300 {
			add("question %s: assume is at most 300 characters", id)
		}
		if q.Line < 0 {
			add("question %s: line must be a spec line number", id)
		}
		for _, b := range q.Blocks {
			if !rePart.MatchString(b) {
				add("question %s: blocks %q is not a part id", id, b)
			}
		}
	}
	for _, c := range p.Context {
		if !reSection.MatchString(c) {
			add("context %q is not a section id like S1", c)
		}
	}
	if len(p.Constraints) > MaxConstraints {
		add("constraints has %d lines (at most %d)", len(p.Constraints), MaxConstraints)
	}
	for _, c := range p.Constraints {
		if !between(c, 1, 200) {
			add("each constraint must be 1-200 characters")
			break
		}
	}
	if len(p.DoneChecks) > MaxDoneChecks {
		add("done_checks has %d entries (at most %d)", len(p.DoneChecks), MaxDoneChecks)
	}
	for _, d := range p.DoneChecks {
		if !between(d.Name, 1, 60) || !between(d.Command, 1, 300) {
			add("done check %q: name must be 1-60 and command 1-300 characters", clipRunes(d.Name, 30))
		}
	}
	out = append(out, gapProblems(p.Gaps)...)
	out = append(out, extraProblems(p, final)...)
	out = append(out, journeyProblems(p, final)...)
	if !final {
		return out
	}
	out = append(out, interfaceProblems(p)...)
	total := 0
	for _, x := range p.Parts {
		total += len(x.Accept)
	}
	for _, n := range p.Manual {
		if n < 1 || n > total {
			add("manual: line %d, but the plan has %d accept lines (numbered from 1 across the parts)", n, total)
		}
	}

	if len(p.Parts) == 0 {
		add("no parts yet: record at least one part")
	}
	if len(p.Parts) > MaxParts {
		add("%d parts is too many (at most %d): merge small ones", len(p.Parts), MaxParts)
	}
	for _, x := range p.Parts {
		for _, s := range x.Sections {
			if reSection.MatchString(s) && o.Find(s) == nil {
				add("part %s: section %s is not in the spec outline", x.ID, s)
			}
		}
		for _, d := range x.DependsOn {
			if rePart.MatchString(d) && p.Part(d) == nil {
				add("part %s: depends_on %s, which is not a part", x.ID, d)
			}
		}
	}
	for _, q := range p.Questions {
		for _, b := range q.Blocks {
			if rePart.MatchString(b) && p.Part(b) == nil {
				add("question %s: blocks %s, which is not a part", q.ID, b)
			}
		}
	}
	covered := map[int]bool{}
	for _, c := range p.Context {
		s := o.Find(c)
		if s == nil {
			if reSection.MatchString(c) {
				add("context section %s is not in the spec outline", c)
			}
			continue
		}
		for l := s.Start; l <= s.End; l++ {
			covered[l] = true
		}
	}
	if o.Lines > contextMinSize && len(covered)*100 > o.Lines*MaxContextPct {
		add("context sections cover %d of %d lines (over %d%%): every part must read them, so keep only shared sections", len(covered), o.Lines, MaxContextPct)
	}
	if cyc := FindCycle(p); len(cyc) > 0 {
		add("dependency cycle: %s", strings.Join(cyc, " -> "))
	}
	for _, m := range o.Markers {
		found := false
		for _, q := range p.Questions {
			if q.Line == m.Line {
				found = true
				break
			}
		}
		if !found {
			add("spec line %d has an open marker (%s) and no question with line=%d", m.Line, clipRunes(m.Text, 50), m.Line)
		}
	}
	return out
}

// FindCycle returns one dependency cycle (first part repeated at the end), or nil.
func FindCycle(p Plan) []string {
	deps := map[string][]string{}
	for _, x := range p.Parts {
		deps[x.ID] = x.DependsOn
	}
	state := map[string]int{} // 1 visiting, 2 done
	var stack []string
	var found []string
	var visit func(id string) bool
	visit = func(id string) bool {
		state[id] = 1
		stack = append(stack, id)
		for _, d := range deps[id] {
			if _, ok := deps[d]; !ok {
				continue
			}
			if state[d] == 1 {
				i := len(stack) - 1
				for stack[i] != d {
					i--
				}
				found = append(append([]string{}, stack[i:]...), d)
				return true
			}
			if state[d] == 0 && visit(d) {
				return true
			}
		}
		stack = stack[:len(stack)-1]
		state[id] = 2
		return false
	}
	ids := make([]string, 0, len(deps))
	for _, x := range p.Parts {
		ids = append(ids, x.ID)
	}
	for _, id := range ids {
		if state[id] == 0 && visit(id) {
			return found
		}
	}
	return nil
}

// PartState is what the engine knows of a part's item.
type PartState struct {
	Item   string // "" when the part has no item yet
	Status string // the item's status
}

// Kind classes an item status for ordering.
type Kind int

const (
	None      Kind = iota // no item yet
	Open                  // an item is being worked on
	Done                  // verified, checked, reviewed, closed with exception
	Review                // ready for the owner's review: counts as done for dependents, with a warning
	Cancelled             // stops dependents
	Stuck                 // blocked: stops dependents
)

// Classify maps a part's item to a Kind.
func (s PartState) Classify() Kind {
	switch s.Status {
	case "":
		if s.Item == "" {
			return None
		}
		return Open
	case "verified", "checked", "reviewed", "closed_with_exception", "answered":
		return Done
	case "ready_for_review":
		return Review
	case "cancelled":
		return Cancelled
	case "blocked":
		return Stuck
	}
	return Open
}

// Unanswered lists the questions that block part id and have neither an assumption nor
// an answer.
func Unanswered(p Plan, id string, answered func(qid string) bool) []string {
	var out []string
	for _, q := range p.Questions {
		if strings.TrimSpace(q.Assume) != "" || answered(q.ID) {
			continue
		}
		for _, b := range q.Blocks {
			if b == id {
				out = append(out, q.ID)
				break
			}
		}
	}
	return out
}

// Ready picks the next part to work on and explains why the others wait. next is the
// first part in plan order that has no item yet (or an open one, to resume), whose
// dependencies are all done, and that no unanswered question blocks. blocked maps each
// unfinished part that can't go yet to its reasons: "Q2" (an unanswered question), "P1"
// (a dependency not done yet), "P2 cancelled" or "P2 blocked" (a dependency that stops it).
func Ready(p Plan, status func(partID string) PartState, answered func(qid string) bool) (next string, blocked map[string][]string) {
	blocked = map[string][]string{}
	kind := map[string]Kind{}
	for _, x := range p.Parts {
		kind[x.ID] = status(x.ID).Classify()
	}
	for _, x := range p.Parts {
		k := kind[x.ID]
		if k == Done || k == Review || k == Cancelled {
			continue
		}
		var why []string
		for _, d := range x.DependsOn {
			switch kind[d] {
			case Done, Review:
			case Cancelled:
				why = append(why, d+" cancelled")
			case Stuck:
				why = append(why, d+" blocked")
			default:
				why = append(why, d)
			}
		}
		why = append(why, Unanswered(p, x.ID, answered)...)
		if len(why) > 0 {
			blocked[x.ID] = why
			continue
		}
		if next == "" && (k == None || k == Open || k == Stuck) {
			next = x.ID
		}
	}
	return next, blocked
}

// validateTasks checks one part's tasks: the shape always, the whole-part rules (at
// least one task, depends_on, cycles, accept coverage) only when final.
func validateTasks(pid string, x Part, final bool, elsewhere map[int]bool) []string {
	var out []string
	add := func(f string, a ...any) { out = append(out, fmt.Sprintf("part %s: ", pid)+fmt.Sprintf(f, a...)) }
	seenT, seenC := map[string]bool{}, map[string]bool{}
	covered := map[int]bool{}
	for _, t := range x.Tasks {
		id := t.ID
		switch {
		case !reTaskID.MatchString(id):
			add("task id %q: use T1, T2, … (a letter, then letters, digits, - or _, up to 16)", id)
			id = "?"
		case seenT[id]:
			add("task %s appears twice", id)
		}
		seenT[id] = true
		if !between(t.Title, 1, 80) {
			add("task %s: title must be 1-80 characters", id)
		}
		if len(t.Writes) == 0 {
			add("task %s: writes is empty; name the files or globs this task changes, e.g. \"writes\":[\"src/cart.ts\"]", id)
		}
		out = append(out, setupProblems(fmt.Sprintf("part %s: task %s: pre", pid, id), t.Pre)...)
		out = append(out, setupProblems(fmt.Sprintf("part %s: task %s: run", pid, id), t.Run)...)
		for _, c := range t.Criteria {
			cid := c.ID
			switch {
			case !reTaskID.MatchString(cid):
				add("task %s: criterion id %q: use short ids like AC1 (a letter, then letters, digits, - or _, up to 16)", id, cid)
				cid = "?"
			case seenC[cid]:
				add("criterion %s appears twice (ids are unique within a part)", cid)
			}
			seenC[cid] = true
			if strings.TrimSpace(c.Expect) == "" {
				add("criterion %s: expect (what must be true) is required", cid)
			}
			if strings.TrimSpace(c.Check) == "" {
				add("criterion %s: check (the command that proves it) is required", cid)
			}
			for _, n := range c.Covers {
				if n >= 1 && n <= len(x.Accept) {
					covered[n] = true
				}
			}
		}
	}
	if !final {
		return out
	}
	if len(x.Tasks) == 0 {
		add("needs at least one task (tasks=[{id, title, writes, criteria}])")
		return out
	}
	for _, t := range x.Tasks {
		for _, d := range t.DependsOn {
			if !seenT[d] {
				add("task %s depends_on %s, which is not a task of this part", t.ID, d)
			}
		}
		for _, c := range t.Criteria {
			for _, n := range c.Covers {
				if n < 1 || n > len(x.Accept) {
					add("criterion %s: covers %d, but the part has %d accept lines (1-based)", c.ID, n, len(x.Accept))
				}
			}
		}
	}
	if cyc := findTaskCycle(x.Tasks); len(cyc) > 0 {
		add("task cycle: %s", strings.Join(cyc, " -> "))
	}
	for i, a := range x.Accept {
		if !covered[i+1] && !elsewhere[i+1] {
			add("accept line %d is covered by no criterion (covers:[%d]): %q", i+1, i+1, clipRunes(a, 60))
		}
	}
	return out
}

// findTaskCycle returns one dependency cycle among tasks (first id repeated), or nil.
func findTaskCycle(ts []Task) []string {
	deps := map[string][]string{}
	for _, t := range ts {
		deps[t.ID] = t.DependsOn
	}
	state := map[string]int{}
	var stack, found []string
	var visit func(id string) bool
	visit = func(id string) bool {
		state[id] = 1
		stack = append(stack, id)
		for _, d := range deps[id] {
			if _, ok := deps[d]; !ok {
				continue
			}
			if state[d] == 1 {
				i := len(stack) - 1
				for stack[i] != d {
					i--
				}
				found = append(append([]string{}, stack[i:]...), d)
				return true
			}
			if state[d] == 0 && visit(d) {
				return true
			}
		}
		stack = stack[:len(stack)-1]
		state[id] = 2
		return false
	}
	for _, t := range ts {
		if state[t.ID] == 0 && visit(t.ID) {
			return found
		}
	}
	return nil
}

// PartProblems checks the tasks of part x of p with the whole-part rules; p knows which lines
// a person or a journey proves.
func (p Plan) PartProblems(x Part) []string {
	off := 0
	for i := range p.Parts {
		if p.Parts[i].ID == x.ID {
			return validateTasks(x.ID, x, true, p.provenElsewhere(i, off))
		}
		off += len(p.Parts[i].Accept)
	}
	return validateTasks(x.ID, x, true, nil)
}

// provenElsewhere are the accept lines of part i (from 1) that need no criterion: a person
// judges them, or a journey covers them.
func (p Plan) provenElsewhere(i, off int) map[int]bool {
	m := p.manualIn(i, off)
	for _, j := range p.Journeys {
		for _, l := range j.Lines() {
			if l.Part == p.Parts[i].ID {
				m[l.N] = true
			}
		}
	}
	return m
}

// manualIn maps the plan's manual lines (numbered across the parts) to the 1-based accept
// lines of part i, whose first line is number off+1.
func (p Plan) manualIn(i, off int) map[int]bool {
	m := map[int]bool{}
	for _, n := range p.Manual {
		if n > off && n <= off+len(p.Parts[i].Accept) {
			m[n-off] = true
		}
	}
	return m
}

// GapKinds are the kinds a gap may have.
var GapKinds = []string{"error_path", "state", "data", "platform", "contradiction", "floor", "other"}

var reGap = regexp.MustCompile(`^G[0-9]{1,2}$`)

func gapProblems(gs []Gap) []string {
	var out []string
	if len(gs) > MaxGaps {
		out = append(out, fmt.Sprintf("gaps has %d entries (at most %d)", len(gs), MaxGaps))
	}
	seen := map[string]bool{}
	for _, g := range gs {
		switch {
		case !reGap.MatchString(g.ID):
			out = append(out, fmt.Sprintf("gap id %q: use G1, G2, … (up to 2 digits)", g.ID))
		case seen[g.ID]:
			out = append(out, fmt.Sprintf("gap %s appears twice", g.ID))
		}
		seen[g.ID] = true
		if !slices.Contains(GapKinds, g.Kind) {
			out = append(out, fmt.Sprintf("gap %s: kind must be one of %s; got %q", g.ID, strings.Join(GapKinds, "|"), g.Kind))
		}
		if !between(g.Text, 1, 300) || utf8.RuneCountInString(g.Recommended) > 300 || g.Line < 0 {
			out = append(out, fmt.Sprintf("gap %s: text must be 1-300 characters, recommended at most 300, line 0 or an accept line", g.ID))
		}
		if g.ChangesBuild && strings.TrimSpace(g.Recommended) == "" {
			out = append(out, fmt.Sprintf("gap %s: changes_build needs a recommended answer (it becomes the question's assume)", g.ID))
		}
	}
	return out
}

var reExtra = regexp.MustCompile(`^E[0-9]{1,2}$`)

func extraProblems(p Plan, final bool) []string {
	var out []string
	if n := len(p.Extras); n > MaxExtras {
		out = append(out, fmt.Sprintf("extras has %d entries (at most %d): keep the ones a user misses most", n, MaxExtras))
	}
	seen := map[string]bool{}
	for _, x := range p.Extras {
		switch {
		case !reExtra.MatchString(x.ID):
			out = append(out, fmt.Sprintf("extra id %q: use E1, E2, E3", x.ID))
		case seen[x.ID]:
			out = append(out, fmt.Sprintf("extra %s appears twice", x.ID))
		}
		seen[x.ID] = true
		if !between(x.Text, 1, 200) {
			out = append(out, fmt.Sprintf("extra %s: text must be 1-200 characters", x.ID))
		}
		for _, l := range x.Lines {
			id, n, _ := strings.Cut(l, ":")
			i, err := strconv.Atoi(n)
			part := p.Part(id)
			if err != nil || final && (part == nil || i < 1 || i > len(part.Accept)) {
				out = append(out, fmt.Sprintf("extra %s: lines names %q, which is no accept line of the plan (part:number, like P1:3)", x.ID, l))
			}
		}
	}
	return out
}

// setupProblems checks the shape of setup, pre or run commands; the engine's deny list checks
// what they may do.
func setupProblems(where string, cs []SetupCmd) []string {
	var out []string
	if len(cs) > 8 {
		out = append(out, fmt.Sprintf("%s: %d commands (at most 8)", where, len(cs)))
	}
	for _, c := range cs {
		if !between(c.Command, 1, 300) || c.TimeoutS < 0 {
			out = append(out, fmt.Sprintf("%s: each command must be 1-300 characters, timeout_s >= 0", where))
			break
		}
	}
	return out
}

// interfaceProblems enforces the interface owners: every name a task consumes is produced
// by exactly one task, which runs earlier (a dependency of the task, or of its part), and
// no name has two producers.
func interfaceProblems(p Plan) []string {
	type at struct{ part, task string }
	prod := map[string][]at{}
	var names []string
	for _, x := range p.Parts {
		for _, t := range x.Tasks {
			for _, n := range t.Produces {
				if len(prod[n]) == 0 {
					names = append(names, n)
				}
				prod[n] = append(prod[n], at{x.ID, t.ID})
			}
		}
	}
	var out []string
	for _, n := range names {
		if len(prod[n]) > 1 {
			a, b := prod[n][0], prod[n][1]
			out = append(out, fmt.Sprintf("interface %q is produced by two tasks, %s/%s and %s/%s: one task owns it", n, a.part, a.task, b.part, b.task))
		}
	}
	partDeps := func(id string) map[string]bool {
		return closure(id, func(i string) []string {
			if x := p.Part(i); x != nil {
				return x.DependsOn
			}
			return nil
		})
	}
	for _, x := range p.Parts {
		pd := partDeps(x.ID)
		for _, t := range x.Tasks {
			td := closure(t.ID, func(i string) []string {
				for _, o := range x.Tasks {
					if o.ID == i {
						return o.DependsOn
					}
				}
				return nil
			})
			for _, n := range t.Consumes {
				ps := prod[n]
				switch {
				case len(ps) == 0:
					out = append(out, fmt.Sprintf("part %s task %s consumes %q, which no task produces: add it to a task's produces, or drop it", x.ID, t.ID, n))
				case len(ps) == 1 && !((ps[0].part == x.ID && ps[0].task != t.ID && td[ps[0].task]) || (ps[0].part != x.ID && pd[ps[0].part])):
					out = append(out, fmt.Sprintf("part %s task %s consumes %q, produced by %s/%s, which does not run before it: add depends_on", x.ID, t.ID, n, ps[0].part, ps[0].task))
				}
			}
		}
	}
	return out
}

// closure is every id reachable from id through deps (id itself excluded).
func closure(id string, deps func(string) []string) map[string]bool {
	seen := map[string]bool{}
	var visit func(string)
	visit = func(i string) {
		for _, d := range deps(i) {
			if !seen[d] {
				seen[d] = true
				visit(d)
			}
		}
	}
	visit(id)
	return seen
}

// journeyProblems checks the journeys and the app; what they refer to only when final.
func journeyProblems(p Plan, final bool) []string {
	var out []string
	if p.App != nil {
		out = p.App.Problems()
	}
	if n := len(p.Journeys); n > journey.Max {
		out = append(out, fmt.Sprintf("%d journeys (at most %d): keep the ones that show the main flows", n, journey.Max))
	}
	seen := map[string]bool{}
	for _, j := range p.Journeys {
		out = append(out, j.Problems()...)
		if seen[j.ID] {
			out = append(out, fmt.Sprintf("journey %s appears twice", j.ID))
		}
		seen[j.ID] = true
		if !final || !rePart.MatchString(j.After) {
			continue
		}
		x := p.Part(j.After)
		if x == nil {
			out = append(out, fmt.Sprintf("journey %s: after %s, which is not a part", j.ID, j.After))
			continue
		}
		for _, l := range j.Lines() {
			if l.Part == x.ID && (l.N < 1 || l.N > len(x.Accept)) {
				out = append(out, fmt.Sprintf("journey %s: covers %s:%d, but the part has %d accept lines (from 1)", j.ID, l.Part, l.N, len(x.Accept)))
			}
		}
	}
	if final && len(p.Journeys) > 0 && p.App == nil {
		out = append(out, `journeys need app, which says how to open it: {"start":"npm start","url":"http://localhost:$PORT"}, or {"static":"dist"}`)
	}
	return out
}
