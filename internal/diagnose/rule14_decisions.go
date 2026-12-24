package diagnose

import (
	"fmt"
	"strings"
)

// accepted says that and how the owner accepted a review: SHIP asks for it by design, so it
// is told above the findings and is none itself.
func (d Decision) accepted() string {
	how := "in the terminal"
	if d.Chat {
		how = "in chat"
	}
	if d.Why != "" {
		how += fmt.Sprintf(": %q", clipStr(d.Why, 160))
	}
	if d.Chat {
		how += " (" + orStr(d.Proof, "no record of a check against the conversation") + ")"
	}
	return how
}

func (d Decision) isAccept() bool { return d.What == "review-accept" && !d.NoEffect }

func acceptances(in *Input) (out []string) {
	for _, d := range in.Decisions {
		if d.isAccept() {
			out = append(out, fmt.Sprintf("%s  %s was accepted %s", tl(in, d.TS), partName(d.Part, d.Item), d.accepted()))
		}
	}
	return out
}

// Rule 14: what the run asked of its owner after the plan was agreed, beyond accepting a
// finished review.
func rule14Decisions(in *Input) []Finding {
	var ev []string
	term, chat := 0, 0
	kinds, seen := []string{}, map[string]int{}
	for _, d := range in.Decisions {
		if d.NoEffect || d.isAccept() {
			continue
		}
		how := "in the terminal"
		if d.Chat {
			how = "in chat"
			chat++
		} else {
			term++
		}
		k, _, _ := strings.Cut(d.What, " ")
		if seen[k]++; seen[k] == 1 {
			kinds = append(kinds, k)
		}
		ev = append(ev, evidenceAt(in, d.TS, fmt.Sprintf("%s: %s, %s: %q", partName(d.Part, d.Item), d.What, how, clipStr(d.Why, 160)), d.Ref))
	}
	if len(ev) == 0 {
		return nil
	}
	var where []string
	if term > 0 {
		where = append(where, times(term)+" in the terminal")
	}
	if chat > 0 {
		where = append(where, times(chat)+" in chat")
	}
	cause, next := "SHIP stopped at a rule it may not lift by itself. The reasons above say which.", "Nothing to put right if you'd decide the same again."
	for i, k := range kinds {
		if n := seen[k]; n > 1 {
			cause += fmt.Sprintf(" %s came up %s: if the reasons are alike, the rule may be wrong, not the work.", k, times(n))
			next = "Look for a reason that repeats, and change that rule or the plan before the next run."
		}
		kinds[i] = fmt.Sprintf("%s %d", k, seen[k])
	}
	return []Finding{{
		What:     fmt.Sprintf("This run needed the owner's decision %s: %s.", strings.Join(where, " and "), strings.Join(kinds, ", ")),
		Evidence: capEvidence(ev, 20),
		Cause:    cause,
		Code:     "internal/engine/ops.go (*handle).decide; internal/engine/decisions.go (*Engine).decideInChat",
		Next:     next + " waive red:…, unblock, retry-task, go-solo, restart and cancel can also be answered in chat.",
	}}
}
