package diagnose

import (
	"fmt"
	"time"
)

// Rule 5 answers "who changed my files": repository files changed while no Builder was
// running. Either the Conductor recorded a Lead takeover, or the Lead itself wrote files
// (meter lines) during the crew phase of a crew item at a time when no packet was out.
func rule05Takeover(in *Input) []Finding {
	var out []Finding
	for _, l := range in.pick(func(l Line) bool { return l.Kind == "conduct" && l.Event == "takeover" }) {
		out = append(out, Finding{
			Title:    "Takeover outside a wave",
			What:     fmt.Sprintf("The Lead took over files of task %s at %s (%d file(s)): the Builder was not doing the work.", orStr(l.Task, "?"), tl(in, l.TS), l.Count),
			Evidence: in.evidence(l),
			Cause:    "A wave ended with files the Builder could not finish (after an owner question, or a failed attempt) and the Conductor let the Lead write them directly.",
			Code:     "internal/engine/conductor.go (*conductor).takeover (records lead_takeover)",
			Next:     "Review those files by hand: they did not go through a Builder's task checks. Say stop if you want the Builder to redo them.",
		})
	}
	// Lead writes while no packet is out.
	type span struct{ from, to time.Time }
	var spans []span
	for _, it := range in.Items {
		if !it.Crew {
			continue
		}
		from, to := in.itemWindow(it)
		first := time.Time{}
		for _, p := range in.Packets {
			if p.Item == it.ID {
				if at, _ := in.handout(p); !at.IsZero() && (first.IsZero() || at.Before(first)) {
					first = at
				}
			}
		}
		if first.IsZero() {
			continue // the crew phase never started
		}
		if first.After(from) {
			from = first
		}
		spans = append(spans, span{from, to})
	}
	if len(spans) == 0 {
		return out
	}
	type pk struct{ at, end time.Time }
	var pks []pk
	for _, id := range sortedPacketIDs(in.Packets) {
		p := in.Packets[id]
		at, _ := in.handout(p)
		end := time.Time{}
		for _, l := range in.Lines {
			if l.Packet == id && (l.Event == "task_reported" || l.Event == "task_rejected" || l.Event == "task_report_failed") && !l.TS.Before(at) {
				if end.IsZero() || l.TS.Before(end) {
					end = l.TS
				}
			}
		}
		pks = append(pks, pk{at, end})
	}
	outstanding := func(t time.Time) bool {
		for _, p := range pks {
			if !p.at.After(t) && (p.end.IsZero() || p.end.After(t)) {
				return true
			}
		}
		return false
	}
	inCrew := func(t time.Time) bool {
		for _, s := range spans {
			if !t.Before(s.from) && !t.After(s.to) {
				return true
			}
		}
		return false
	}
	var writes []Line
	for _, l := range in.Lines {
		if l.Kind == "meter" && l.Event == "write" && l.Role == "lead" && inCrew(l.TS) && !outstanding(l.TS) {
			writes = append(writes, l)
		}
	}
	if len(writes) > 0 {
		ev := in.evidence(writes...)
		out = append(out, Finding{
			Title: "Takeover outside a wave",
			What: fmt.Sprintf("The Lead wrote repository files %d time(s) between %s and %s while a crew item was open and no Builder packet was out.",
				len(writes), tl(in, writes[0].TS), tl(in, writes[len(writes)-1].TS)),
			Evidence: capEvidence(ev, 8),
			Cause:    "The Lead did the Builder's work itself instead of calling ship_next (often after a NO TOOLS or a failed attempt), so those changes were not scoped to a task packet.",
			Code:     "internal/engine/meter.go (*Engine).meter (records the write); internal/engine/conductor.go (*conductor).takeover (the sanctioned way to take files)",
			Next:     "Review those files by hand. If the Lead keeps writing, ask it to call ship_next and let the Builder do it.",
		})
	}
	return out
}
