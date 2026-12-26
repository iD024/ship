package engine

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/spec"
)

// Extras. A spec is silent about much that a good developer would bring up. The plan offers
// up to three such improvements beside it, and the owner picks: a plain yes builds the spec
// alone. A picked extra becomes accept lines like any other, so it is built and proven.

// reAnswerRef is a question the owner answers or an extra they pick.
var reAnswerRef = regexp.MustCompile(`^[QqEe][0-9]+$`)

// extrasOf splits the extras of a plan in those that are in it and those that are only offered.
func extrasOf(p spec.Plan) (picked, offered []spec.Extra) {
	for _, x := range p.Extras {
		if len(x.Lines) > 0 {
			picked = append(picked, x)
		} else {
			offered = append(offered, x)
		}
	}
	return picked, offered
}

// extraAt tells which accept lines, like "P1:11", make an extra.
func extraAt(p spec.Plan) map[string]bool {
	at := map[string]bool{}
	for _, x := range p.Extras {
		for _, l := range x.Lines {
			at[l] = true
		}
	}
	return at
}

func extraIDs(xs []spec.Extra) []string {
	var ids []string
	for _, x := range xs {
		ids = append(ids, x.ID)
	}
	return ids
}

// checkExtraRef validates a decision's ref=En.
func (s *State) checkExtraRef(ref, src string) error {
	if !reAnswerRef.MatchString(ref) || reQuestionLike.MatchString(ref) {
		return nil
	}
	if src != "user_chat" {
		return fmt.Errorf("decision: ref=%s records the owner's pick: source must be user_chat, with their words in text", ref)
	}
	if ids := extraIDs(s.SpecPlan.Extras); !slices.Contains(ids, strings.ToUpper(ref)) {
		return fmt.Errorf("decision: no extra %s in the plan (extras: %s)", ref, orDash(ids))
	}
	return nil
}

// offeredFirst refuses an extra that goes into the plan before the owner could see it, and
// keeps the words they saw.
func (s *State) offeredFirst(x *spec.Extra) string {
	if len(x.Lines) == 0 {
		return ""
	}
	i := slices.IndexFunc(s.SpecPlan.Extras, func(o spec.Extra) bool { return o.ID == x.ID })
	if i < 0 {
		return "it has lines, but the owner hasn't seen it: record it without lines, and leave it out of the plan until they pick it"
	}
	x.Text = s.SpecPlan.Extras[i].Text
	return ""
}

// extrasProblem says why the owner's yes, which picks the extras in refs, doesn't fit the
// plan: every extra they picked must be in it, and no other.
func (s *State) extrasProblem(refs []string) error {
	named := func(x spec.Extra) bool {
		return slices.ContainsFunc(refs, func(r string) bool { return strings.EqualFold(r, x.ID) })
	}
	in, out := extrasOf(s.SpecPlan)
	in = slices.DeleteFunc(in, named)
	out = slices.DeleteFunc(out, func(x spec.Extra) bool { return !named(x) })
	switch {
	case len(out) > 0:
		return fmt.Errorf("decision: the owner picked %s, which the plan doesn't have yet. Nothing was recorded. %s. Then record the same words again; don't ask again", strings.Join(extraIDs(out), ", "), addExtras)
	case len(in) > 0:
		return fmt.Errorf("decision: the plan has %s, but this yes doesn't pick it. Nothing was recorded. If the owner's words pick it, name it in ref as well (ref=\"%s yes\"); if not, take its lines out of the plan and set its lines to []", strings.Join(extraIDs(in), ", "), strings.Join(extraIDs(in), " "))
	}
	return nil
}

const addExtras = `Add exactly those to the design and the plan (accept lines, their tasks, criteria or journeys, and the extra's "lines":["P1:11"]), nothing else: ` + planFileCall

// extrasOffer is what the one message to the owner says about the extras.
func (s *State) extrasOffer() string {
	_, offered := extrasOf(s.SpecPlan)
	if len(offered) == 0 {
		return ""
	}
	var list []string
	for i, x := range offered {
		list = append(list, fmt.Sprintf("%d. %s", i+1, x.Text))
	}
	ids := extraIDs(offered)
	return fmt.Sprintf(" After the plan, offer the extras, which the spec doesn't ask for and the plan doesn't have: \"%s\". Say that a plain yes builds without them and that \"yes, with 1\" adds one. If they pick any (1 is %s), first: %s; then record their words with ref=\"%s yes\", without asking again.",
		strings.Join(list, " "), ids[0], addExtras, ids[0])
}

// pickedNext is the next step when extras were put in the plan and the yes isn't recorded.
func (s *State) pickedNext(open []string) string {
	picked, _ := extrasOf(s.SpecPlan)
	if len(picked) == 0 {
		return ""
	}
	ref := strings.Join(append(append(slices.Clone(open), extraIDs(picked)...), "yes"), " ")
	return fmt.Sprintf("The plan now has %s. If the owner's reply picked it, don't ask again: ship_record(kind=decision, source=user_chat, ref=\"%s\", text=<their words>), which finishes the plan. Only if something else changed too, show them the new summary first.", strings.Join(extraIDs(picked), ", "), ref)
}

func extraLines(pre string, xs []spec.Extra) string {
	var b strings.Builder
	for _, x := range xs {
		b.WriteString("- " + pre + x.Text + "\n")
	}
	return b.String()
}
