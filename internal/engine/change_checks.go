package engine

import (
	"fmt"
	"slices"

	"github.com/iD024/ship/internal/spec"
)

// A check the owner approved can turn out wrong, not the code. One yes from them, recorded
// as "change checks", allows one edit of the plan file's checks: the criteria's and the
// plan's done checks alike. The next ship_next gives them to the part that is being built.

const (
	noteNames  = "journey names" // what the edits of the plan file were, for the report
	noteChecks = "changed checks"
)

// withChecksOf is part x with the check commands of old, to see whether anything else differs.
func withChecksOf(x, old spec.Part) spec.Part {
	x.Tasks = slices.Clone(x.Tasks)
	for i := range x.Tasks {
		x.Tasks[i].Criteria = slices.Clone(x.Tasks[i].Criteria)
		for j := range x.Tasks[i].Criteria {
			c := &x.Tasks[i].Criteria[j]
			if o := criterionOf(old, c.ID); o != nil {
				c.Check = o.Check
			}
		}
	}
	return x
}

func criterionOf(x spec.Part, id string) *spec.TaskCriterion {
	for _, t := range x.Tasks {
		for i := range t.Criteria {
			if t.Criteria[i].ID == id {
				return &t.Criteria[i]
			}
		}
	}
	return nil
}

// checkEdits are the approved checks that np changes: those of parts that have an item, and
// the plan's done checks once one has.
func (v *specView) checkEdits(old, np spec.Plan) []string {
	var out []string
	started := false
	for _, op := range old.Parts {
		if v.parts[op.ID] == nil {
			continue
		}
		started = true
		x := np.Part(op.ID)
		for _, t := range op.Tasks {
			for _, c := range t.Criteria {
				if n := criterionOf(*x, c.ID); n != nil && n.Check != c.Check {
					out = append(out, fmt.Sprintf("%s %s: `%s` -> `%s`", op.ID, c.ID, c.Check, n.Check))
				}
			}
		}
	}
	if !started || sameJSON(old.DoneChecks, np.DoneChecks) {
		return out
	}
	for _, d := range old.DoneChecks {
		i := slices.IndexFunc(np.DoneChecks, func(n spec.DoneCheck) bool { return n.Name == d.Name })
		switch {
		case i < 0:
			out = append(out, fmt.Sprintf("done check %s: `%s` removed", d.Name, d.Command))
		case !sameJSON(d, np.DoneChecks[i]):
			out = append(out, fmt.Sprintf("done check %s: `%s` -> `%s`", d.Name, d.Command, np.DoneChecks[i].Command))
		}
	}
	for _, n := range np.DoneChecks {
		if !slices.ContainsFunc(old.DoneChecks, func(d spec.DoneCheck) bool { return d.Name == n.Name }) {
			out = append(out, fmt.Sprintf("done check %s: `%s` added", n.Name, n.Command))
		}
	}
	return out
}

// newChecks gives the parts that are being built the checks of np.
func (e *Engine) newChecks(v *specView, np spec.Plan) error {
	give := func(st *State, x spec.Part) error {
		release, err := e.begin(st.Item, "ship_next")
		if err != nil {
			return err
		}
		defer release()
		h, err := e.open(st.Item, true, false)
		if err != nil {
			return err
		}
		var crit []Criterion
		for _, c := range h.st.Criteria {
			if n := criterionOf(x, c.ID); n != nil && n.Check != c.Check {
				c.Check = n.Check
				crit = append(crit, c)
			}
		}
		if len(crit) > 0 {
			if err := h.recordCriteria(crit); err != nil {
				return err
			}
		}
		if sameJSON(h.st.RunChecks, np.DoneChecks) {
			return nil
		}
		return h.append("run_checks", "", map[string]any{"checks": np.DoneChecks})
	}
	for _, x := range np.Parts {
		if st := v.parts[x.ID]; st != nil && !Terminal(st.Status) {
			if err := give(st, x); err != nil {
				return err
			}
		}
	}
	return nil
}

// settledByOwner reports whether the Builder's question ended with the owner's word that the
// checks may change: it has nothing to build then, so SHIP doesn't wait for it.
func (s *State) settledByOwner(o *Handout) bool {
	return o.Kind == workAnswer && slices.ContainsFunc(s.Notes, func(n Note) bool {
		return n.Kind == "decision" && n.Source == "user_chat" && n.Ref == "change checks" && n.TS.After(o.TS)
	})
}

// checkHint tells the Lead what to do about a check that is wrong itself.
func (h *handle) checkHint() string {
	_, plan := specFilePaths(h.st.Spec)
	return " Is a check itself wrong? Ask the owner once, for all checks with that fault. After their yes: " + chatCall(h.st.Item, "change checks") + ", correct them in the json block of " + plan + ", done_checks too, then ship_next."
}

// approvedCheck refuses a criterion that replaces a check of the approved plan.
func (h *handle) approvedCheck(cs []Criterion) error {
	if !conductorDriven(h.st) {
		return nil
	}
	plan := h.partPlan()
	x := plan.Part(h.st.SpecPart)
	for _, c := range cs {
		if x == nil {
			break
		}
		if o := criterionOf(*x, c.ID); o != nil && c.Check != "" && c.Check != o.Check {
			return fmt.Errorf("criteria: %s's check is in the plan the owner approved.%s", c.ID, h.checkHint())
		}
	}
	return nil
}
