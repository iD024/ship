package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/spec"
)

// 0.3.10: what cancels the user's one yes. Until its first real run, every recorded spec
// event did, also the same gap sent again. Now only a change of what will be built does.

// userAnswer is the latest answer the user gave to question q on this item, if any.
func (s *State) userAnswer(q string) *Note {
	for i := len(s.Notes) - 1; i >= 0; i-- {
		if n := &s.Notes[i]; n.Kind == "decision" && n.Source == "user_chat" && n.Ref == q {
			return n
		}
	}
	return nil
}

// buildChanged reports whether plan np differs from the recorded one in what will be built.
// A gap counts with what is assumed for it (or whether it still waits for an answer), not
// with the words that describe the problem.
func (s *State) buildChanged(np spec.Plan) bool {
	strip := func(p spec.Plan) (spec.Plan, map[string]string) {
		gaps := map[string]string{}
		own := map[string]bool{} // questions made from gaps
		for _, g := range p.Gaps {
			q := gapQuestionID(g)
			own[q] = own[q] || g.ChangesBuild
			gaps[g.ID] = fmt.Sprintf("%t %s", g.ChangesBuild && s.userAnswer(q) == nil, strings.Join(strings.Fields(g.Recommended), " "))
		}
		p.Questions = slices.DeleteFunc(slices.Clone(p.Questions), func(q spec.Question) bool { return own[q.ID] })
		if len(p.Questions) == 0 {
			p.Questions = nil
		}
		p.Gaps = nil
		return p, gaps
	}
	a, ga := strip(s.SpecPlan)
	b, gb := strip(np)
	return !sameJSON(a, b) || !sameJSON(ga, gb)
}

// newAnswer reports whether note n changes an answer the user gave before.
func (s *State) newAnswer(n Note) bool {
	if n.Kind != "decision" || n.Source != "user_chat" || n.Ref == "" || s.SpecRole != "intake" {
		return false
	}
	old := s.userAnswer(n.Ref)
	return old != nil && !strings.EqualFold(strings.TrimSpace(old.Text), strings.TrimSpace(n.Text))
}

// keepAgreed keeps the recommendation of a gap the user answered while their yes stands:
// "yes" meant that text. It returns a line for the Lead when it kept something.
func (s *State) keepAgreed(g *spec.Gap) string {
	q := gapQuestionID(*g)
	if specYes(s) == nil || s.userAnswer(q) == nil {
		return ""
	}
	i := slices.IndexFunc(s.SpecPlan.Gaps, func(o spec.Gap) bool { return o.ID == g.ID })
	if i < 0 || strings.Join(strings.Fields(s.SpecPlan.Gaps[i].Recommended), " ") == strings.Join(strings.Fields(g.Recommended), " ") {
		return ""
	}
	g.Recommended = s.SpecPlan.Gaps[i].Recommended
	return fmt.Sprintf("gap %s: kept the answer the user agreed to (%q), so their yes stands. If the user changed it, record their new words first: ship_record(kind=decision, source=user_chat, ref=%s, text=…).", g.ID, clip(g.Recommended, 120), q)
}
