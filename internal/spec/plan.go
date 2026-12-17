package spec

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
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
}

// Limits and formats, named so refusals can quote them.
const (
	MaxParts       = 40
	MaxContextPct  = 25
	contextMinSize = 80 // lines; a short spec may be mostly context
)

// Format is the exact shape the engine accepts, shown with a refusal.
const Format = `parts=[{id:"P1", title:<=80 chars, goal:<=400, sections:["S2"], accept:[<=12 lines quoted from the spec], depends_on:["P0"], risk:routine|standard|sensitive}] context=["S2"] questions=[{id:"Q1", text:<=300, line:<spec line of a marker>, assume:<=300 (your default; leave out to ask the user), blocks:["P2"]}]`

var (
	rePart    = regexp.MustCompile(`^P[0-9]{1,3}$`)
	reQuest   = regexp.MustCompile(`^Q[0-9]{1,3}$`)
	reSection = regexp.MustCompile(`^S[0-9]{1,5}$`)
)

// ValidPartID and ValidQuestionID report whether s has the form of an id.
func ValidPartID(s string) bool     { return rePart.MatchString(s) }
func ValidQuestionID(s string) bool { return reQuest.MatchString(s) }

// Normalize fills defaults: an empty risk is routine.
func (p *Plan) Normalize() {
	for i := range p.Parts {
		p.Parts[i].Risk = strings.ToLower(strings.TrimSpace(p.Parts[i].Risk))
		if p.Parts[i].Risk == "" {
			p.Parts[i].Risk = "routine"
		}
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
	out := Plan{Context: old.Context}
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
	out.Normalize()
	return out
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
	for _, x := range p.Parts {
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
	if !final {
		return out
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

// SortedKeys returns a map's keys in part order of p.
func SortedKeys(p Plan, m map[string][]string) []string {
	var out []string
	for _, x := range p.Parts {
		if _, ok := m[x.ID]; ok {
			out = append(out, x.ID)
		}
	}
	return out
}
