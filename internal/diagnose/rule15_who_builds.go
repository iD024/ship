package diagnose

import (
	"fmt"
	"strings"
	"time"
)

// Rule 15: a task of a part went from the Lead to Builders or back without the owner asking.
func rule15WhoBuilds(in *Input) []Finding {
	var out []Finding
	for _, it := range in.Items {
		var ev, tasks []string
		redone := false
		last := map[string]Build{}
		for _, b := range it.Builds {
			p, ok := last[b.Task]
			if ok && p.By != b.By && !(b.By == "lead" && in.soloBefore(it.ID, b.TS)) {
				if len(tasks) == 0 || !containsID(strings.Join(tasks, ","), b.Task) {
					tasks = append(tasks, b.Task)
				}
				was := "given to the " + who15(p.By)
				if p.Done {
					was, redone = "already built by the "+who15(p.By), true
				}
				ev = append(ev, evidenceAt(in, p.TS, fmt.Sprintf("%s %s", b.Task, was), p.Ref),
					evidenceAt(in, b.TS, strings.TrimSpace(fmt.Sprintf("%s given to the %s %s", b.Task, who15(b.By), b.Packet)), b.Ref))
			}
			if !b.Done || ok {
				last[b.Task] = b
			}
		}
		if len(ev) == 0 {
			continue
		}
		what := fmt.Sprintf("Who builds changed in the middle of %s, for %s, without the owner asking for it.", partName(it.Part, it.ID), strings.Join(tasks, ", "))
		if redone {
			what += " The task was already built when it was handed out again, so the part could wait for work nobody had to do."
		}
		out = append(out, Finding{
			What:     what,
			Evidence: capEvidence(ev, 8),
			Cause:    "The choice between Lead and Builders was made again on a later step (up to 0.3.9: when agents were installed, or the risk changed, during the part). Since 0.3.10 it is fixed when the part starts.",
			Code:     "internal/engine/solo.go (*handle).setBuilder and whoBuilds",
			Next:     "With 0.3.10 or later, report this as a SHIP bug. In a part stuck this way, tell the agent \"go solo\", or \"restart\" the part.",
		})
	}
	return out
}

func who15(by string) string {
	if by == "lead" {
		return "Lead"
	}
	return "Builders"
}

// soloBefore: the owner's go-solo for item took effect before t.
func (in *Input) soloBefore(item string, t time.Time) bool {
	for _, d := range in.Decisions {
		if d.Item == item && d.What == "go-solo" && !d.NoEffect && !d.TS.After(t) {
			return true
		}
	}
	return false
}
