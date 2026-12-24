package engine

import (
	"slices"
	"strings"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
)

// What the final report says about a finished run. It is read from the records of
// each part's own finish, never from a name alone.

// checkKey identifies criterion c's command, or "" when its folder is outside the project.
func (s *State) checkKey(c Criterion) string {
	_, rel, err := within(s.Root, c.Cwd)
	if err != nil {
		return ""
	}
	return evidence.CommandKey(c.Check, rel)
}

// about reports whether run r ran criterion c's command, as c defines it now, on the
// part's own files. Which criterion the run was recorded for doesn't matter: a command
// that several have runs once for all of them.
func (s *State) about(r evidence.Record, c Criterion) bool {
	return r.CommandKey == s.checkKey(c) && r.Purpose != "setup" && r.Derived == "" && s.RunSeq[r.ID] > s.CriterionSeq[c.ID]
}

// provenBy is the run that proves criterion id on the files s was finished with: the newest
// one there, if it passed. An earlier pass doesn't count when a later run failed.
func provenBy(s *State, id string) *evidence.Record {
	if s.LastFinish == nil {
		return nil
	}
	for _, c := range s.Criteria {
		if c.ID != id {
			continue
		}
		for i := len(s.Runs) - 1; i >= 0; i-- {
			if r := &s.Runs[i]; r.Snapshot == s.LastFinish.Snapshot && s.about(*r, c) {
				if evidence.IsPass(*r) {
					return r
				}
				return nil
			}
		}
	}
	return nil
}

// provenWith are the criteria that run r counts for: its own and, unless the result was
// recorded for each of them, the others that have its command.
func provenWith(s *State, r evidence.Record) []string {
	var out []string
	for _, c := range s.Criteria {
		if c.ID == r.Criterion || r.Reused == "" && s.about(r, c) && !s.ownResult(r, c.ID) {
			out = append(out, c.ID)
		}
	}
	if len(out) == 0 {
		out = []string{r.Criterion}
	}
	return out
}

// ownResult reports whether run r's result was also recorded for criterion id.
func (s *State) ownResult(r evidence.Record, id string) bool {
	for _, x := range s.Runs {
		if x.Reused == r.ID && x.Criterion == id {
			return true
		}
	}
	return false
}

// started are the run's parts of the plan in the order they were started, which can differ
// from the plan's.
func (v *specView) started(plan spec.Plan, run string) []*State {
	var out []*State
	for _, p := range plan.Parts {
		if st := v.parts[p.ID]; st != nil && st.run() == run {
			out = append(out, st)
		}
	}
	slices.SortStableFunc(out, func(a, b *State) int { return a.Created.Compare(b.Created) })
	return out
}

// finishedLast is the plan's part whose finish came last: the one that ran the checks on
// everything that was built. Every part of the plan has an item.
func (v *specView) finishedLast(plan spec.Plan) *State {
	last := v.parts[plan.Parts[len(plan.Parts)-1].ID]
	for _, p := range plan.Parts {
		if st := v.parts[p.ID]; st != nil && st.LastFinish != nil && (last.LastFinish == nil || st.LastFinish.At.After(last.LastFinish.At)) {
			last = st
		}
	}
	return last
}

// notReviewedWhy says why standard-risk work ends without an independent review.
func notReviewedWhy(c policy.Charter) string {
	if c.Review == "" {
		return "standard parts aren't reviewed by default"
	}
	return ".ship/charter.json has \"review\": \"" + c.Review + "\""
}

// reviewPlan tells the owner, before their yes, which parts get an independent review.
func reviewPlan(s *State) string {
	c, exists, err := policy.Load(s.Root)
	if err != nil || len(s.SpecPlan.Parts) == 0 {
		return ""
	}
	var reviewed, sensitive, not []string
	routine := 0
	for _, p := range s.SpecPlan.Parts {
		var writes []string
		for _, t := range p.Tasks {
			writes = append(writes, t.Writes...)
		}
		switch {
		case p.Risk == "sensitive" || len(policy.SensitiveMatches(writes, append([]string{".ship/**"}, c.Sensitive...))) > 0:
			sensitive = append(sensitive, p.ID)
			reviewed = append(reviewed, p.ID)
		case p.Risk == "standard" && c.ReviewOn():
			reviewed = append(reviewed, p.ID)
		case p.Risk == "standard":
			not = append(not, p.ID)
		default:
			routine++
		}
	}
	if len(reviewed)+len(not) == 0 {
		return "No part gets an independent review: all are routine and end as \"verified\" when their checks pass."
	}
	verb := func(ids []string, one, more string) string {
		if len(ids) == 1 {
			return joinAnd(ids) + " " + one
		}
		return joinAnd(ids) + " " + more
	}
	var out []string
	switch {
	case len(reviewed) == 0:
		out = append(out, "No part gets an independent review.")
	case len(sensitive) == len(reviewed):
		out = append(out, verb(reviewed, "gets an independent review, and then needs", "get an independent review, and then need")+" the owner's OK.")
	case len(sensitive) == 0:
		out = append(out, verb(reviewed, "gets", "get")+" an independent review.")
	default:
		out = append(out, verb(reviewed, "gets", "get")+" an independent review; "+verb(sensitive, "then needs", "then need")+" the owner's OK too.")
	}
	if len(not) > 0 {
		it, how := "it", "put \"review\": \"on\" in .ship/charter.json"
		if !exists {
			how = "make a file .ship/charter.json with {\"review\": \"on\"} in it"
		}
		if len(not) > 1 {
			it = "them"
		}
		out = append(out, verb(not, "won't be reviewed and ends", "won't be reviewed and end")+" as \"checked\", not \"verified\", because "+notReviewedWhy(c)+". To have "+it+" reviewed, "+how+" before your yes.")
	}
	if routine > 0 {
		out = append(out, "The routine parts aren't reviewed: they end as \"verified\" when their checks pass.")
	}
	return strings.Join(out, " ")
}
