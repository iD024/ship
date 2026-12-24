package diagnose

import (
	"fmt"
	"slices"
	"time"
)

// turnsPerTask is how many Lead turns per Builder task are normal before this rule speaks.
const turnsPerTask = 8

// Rule 11 answers "the Lead keeps chatting while the Builder works": the number of Lead
// turns in a part's window divided by its Builder packets is over turnsPerTask. It is the
// "Now building... / Waiting on..." pattern, which spends your quota on narration. Tasks
// the Lead builds itself are no Builder tasks, and its turns for them are work: in a part
// with both, only the turns while a Builder had its task count.
func rule11LeadTurns(in *Input) []Finding {
	var out []Finding
	for _, it := range in.Items {
		if !in.mature(it) {
			continue // still young: the Lead's first turns are not yet narration
		}
		packets, own := 0, false
		type span struct{ from, to time.Time }
		var spans []span
		from, to := in.itemWindow(it)
		for _, p := range in.Packets {
			if p.Item != it.ID {
				continue
			}
			if p.ByLead {
				own = true
				continue
			}
			packets++
			at, _ := in.handout(p)
			spans = append(spans, span{at, in.reported(p.ID, at, to)})
		}
		if packets == 0 {
			continue
		}
		waiting := func(t time.Time) bool {
			return !own || slices.ContainsFunc(spans, func(s span) bool { return !t.Before(s.from) && !t.After(s.to) })
		}
		var turns []Line
		for _, l := range in.Lines {
			if l.Kind == "meter" && l.Event == "turn" && l.Role == "lead" && !l.TS.Before(from) && !l.TS.After(to) && waiting(l.TS) {
				turns = append(turns, l)
			}
		}
		if len(turns) <= turnsPerTask*packets {
			continue
		}
		ev := []string{fmt.Sprintf("%d lead turns, %d packet(s): %.1f turns per task (limit %d)", len(turns), packets, float64(len(turns))/float64(packets), turnsPerTask)}
		ev = append(ev, in.evidence(turns[0], turns[len(turns)-1])...)
		out = append(out, Finding{
			Title: "Lead turns per Builder task",
			What: fmt.Sprintf("Item %s%s had %d Lead turns for %d Builder task packet(s), about %.1f per task. Most of them are the Lead narrating or polling while the Builder works.",
				it.ID, partLabel(it), len(turns), packets, float64(len(turns))/float64(packets)),
			Evidence: ev,
			Cause:    "The Lead answers between every ship_next step ('Now building...', 'Waiting on...') instead of calling ship_next once and waiting; each turn costs quota.",
			Code:     "internal/engine/conductor.go (*conductor).next (the wait step the Lead should simply repeat); the Lead's ship_next guidance",
			Next:     "Tell the Lead to call ship_next and say nothing until it returns something to act on; watch the turn count on the next wave.",
		})
	}
	return out
}

// reported is when a packet's Builder handed in its report, or end.
func (in *Input) reported(packet string, from, end time.Time) time.Time {
	for _, l := range in.Lines {
		if l.Packet == packet && !l.TS.Before(from) && (l.Event == "task_reported" || l.Role == "builder" && l.Tool == "ship_report" && !l.Error) {
			return l.TS
		}
	}
	return end
}

func partLabel(it Item) string {
	if it.Part != "" {
		return " (" + it.Part + ")"
	}
	return ""
}
