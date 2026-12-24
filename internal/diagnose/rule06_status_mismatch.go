package diagnose

import (
	"fmt"
	"regexp"
	"strings"
)

// Rule 6 answers "the Lead told me something that is not true": a ship_status answer
// names a state that disagrees with the newest Conductor step, gate or status line for
// the same item (active while the part was already done, verified after a refused
// finish). Only live trace lines carry an answer, so degraded input yields nothing.
func rule06StatusMismatch(in *Input) []Finding {
	var out []Finding
	for _, c := range in.pick(func(l Line) bool {
		return l.Kind == "call" && l.Tool == "ship_status" && l.AnswerFirst != "" && l.Item != "" && l.Synth == ""
	}) {
		said := statusWord(c.AnswerFirst)
		if said == "" {
			continue
		}
		impl, src := in.impliedState(c.Item, c)
		if impl == "" || !statusConflict(said, impl) {
			continue
		}
		out = append(out, Finding{
			Title: "ship_status disagrees with the Conductor",
			What: fmt.Sprintf("At %s ship_status for %s answered %q, but the newest record before it says the item was %s.",
				tl(in, c.TS), c.Item, said, impl),
			Evidence: in.evidence(src, c),
			Cause:    "The status answer was computed from a stale snapshot of the item (or the Lead read an older answer), so what the Lead told you may be behind what the Conductor did.",
			Code:     "internal/engine/ops.go (*Engine).Status; internal/engine/conductor.go (conductor step bookkeeping)",
			Next:     "Trust the Conductor's last step and the gate lines on the timeline (`ship timeline`), not the Lead's summary. Ask the Lead to call ship_status again.",
		})
	}
	return out
}

var statusRe = regexp.MustCompile(`(?i)\b(ready[_ ]for[_ ]review|verified|blocked|active|checked)\b`)

func statusWord(s string) string {
	m := statusRe.FindString(s)
	return strings.ReplaceAll(strings.ToLower(m), " ", "_")
}

// impliedState reads the newest conduct step, gate or status line of an item before c.
func (in *Input) impliedState(item string, c Line) (string, Line) {
	var best Line
	state := ""
	for _, l := range in.Lines {
		if l.Item != item || !l.TS.Before(c.TS) || l.Kind == "call" {
			continue
		}
		s := ""
		switch {
		case l.Kind == "event" && l.Event == "status":
			s = statusWord(strings.SplitN(l.Text, ":", 2)[0])
		case l.Kind == "gate" && l.Event == "finish":
			if l.Decision == "refused" {
				s = "refused"
			} else {
				s = statusWord(l.Decision)
			}
		case l.Kind == "conduct" && l.Event == "step" && l.Action == "done":
			s = "done"
		case l.Kind == "git" && l.Event == "commit":
			s = "committed"
		}
		if s != "" && (state == "" || !l.TS.Before(best.TS)) {
			state, best = s, l
		}
	}
	return state, best
}

func statusConflict(said, impl string) bool {
	switch said {
	case "active":
		return impl == "done" || impl == "committed" || impl == "verified" || impl == "ready_for_review"
	case "verified":
		return impl == "refused"
	case "blocked":
		return impl == "done" || impl == "committed" || impl == "verified"
	}
	return false
}
