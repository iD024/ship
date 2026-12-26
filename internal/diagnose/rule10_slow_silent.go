package diagnose

import (
	"fmt"
	"time"
)

// Slow and silent thresholds.
const (
	slowCallMS = 15000
	silentGap  = 5 * time.Minute
)

// Rule 10 answers "it just sat there": a tool call that took longer than 15 s (or a slow
// line, with its goroutine dump), and a gap of more than five minutes with no SHIP line
// at all while an item was open. ship_run, ship_run_wait and ship_next are not counted as
// slow: they run the owner's checks and legitimately take minutes.
func rule10SlowOrSilent(in *Input) []Finding {
	var out []Finding
	slow := in.pick(func(l Line) bool {
		return l.Tool != "ship_run" && l.Tool != "ship_run_wait" && l.Tool != "ship_next" && (l.Kind == "slow" || l.Kind == "call" && l.MS > slowCallMS && l.Synth != "servers")
	})
	if len(slow) > 0 {
		out = append(out, Finding{
			Title:    "Slow call",
			What:     fmt.Sprintf("%d SHIP call(s) took longer than 15 seconds. A goroutine dump file is named where one was written.", len(slow)),
			Evidence: capEvidence(in.evidence(slow...), 8),
			Cause:    "The call waited on something: a check that was running, a lock held by another server, git, or the host. The dump shows where the server was stuck.",
			Code:     "internal/mcp/trace.go (slow-call watch, goroutine dump); internal/mcp/server.go (*Server).dispatch",
			Next:     "Open the dump file named in the evidence (or the full-answer file) and look for the goroutine that is waiting; then report the slow tool.",
		})
	}
	// Silent gaps between consecutive lines, counted only while an item was alive.
	var ls []Line
	for _, l := range in.Lines {
		ls = append(ls, l)
	}
	sortLines(ls)
	var gaps []string
	n := 0
	for i := 1; i < len(ls); i++ {
		a, b := ls[i-1].TS, ls[i].TS
		if b.Sub(a) <= silentGap || in.waitedForOwner(a, b) {
			continue
		}
		open := ""
		for _, it := range in.Items {
			from, to := in.itemWindow(it)
			if in.mature(it) && !a.Before(from) && !b.After(to) {
				open = it.ID
				break
			}
		}
		if open == "" {
			continue
		}
		n++
		if len(gaps) < 8 {
			gaps = append(gaps, fmt.Sprintf("%s to %s  no SHIP line for %s while item %s was open  [after %s, before %s]",
				tl(in, a), tl(in, b), b.Sub(a).Round(time.Second), open, orStr(ls[i-1].Ref, "?"), orStr(ls[i].Ref, "?")))
		}
	}
	if n > 0 {
		out = append(out, Finding{
			Title:    "Silent gap",
			What:     fmt.Sprintf("%d stretch(es) of more than 5 minutes with no SHIP line at all while an item was open. Nothing was being built or recorded then.", n),
			Evidence: gaps,
			Cause:    "The host (or a model turn) was stalled, or the server was dead; SHIP itself wrote nothing.",
			Code:     "internal/trace/trace.go (Append: every server, hook and run writes lines); the Conductor's wait step in internal/engine/conductor.go",
			Next:     "Check the host window at those times for a stuck turn or a permission prompt waiting for you; say continue if the run stalled.",
		})
	}
	return out
}
