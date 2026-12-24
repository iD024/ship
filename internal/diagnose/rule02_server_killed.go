package diagnose

import (
	"fmt"
	"strings"
	"time"
)

// Rule 2 answers "my run just stopped": a lead SHIP server started and never wrote an
// exit, stdin-closed or signal line, and a later lead server took over, so the host
// killed the process without letting it say so. Older stores have no exit lines at all,
// so there the rule only fires for a run that was left open or ended abandoned because
// "its SHIP server stopped", with a later lead initialize after the run started.
func rule02ServerKilled(in *Input) []Finding {
	isExit := func(l Line) bool {
		return l.Kind == "server" && (l.Event == "exit" || l.Event == "stdin_closed" || l.Event == "signal")
	}
	exits := in.pick(isExit)
	// Lead server starts: server start lines, plus initializes of servers without one.
	startPIDs := map[int]bool{}
	var starts []Line
	for _, l := range in.Lines {
		if l.Kind == "server" && l.Event == "start" && isLeadRole(l.Role) {
			starts = append(starts, l)
			if l.PID != 0 {
				startPIDs[l.PID] = true
			}
		}
	}
	for _, l := range in.Lines {
		if l.Kind == "call" && l.Method == "initialize" && l.Role == "lead" && !(l.PID != 0 && startPIDs[l.PID]) {
			starts = append(starts, l)
		}
	}
	sortLines(starts)
	hostStops := in.pick(func(l Line) bool {
		return l.Role == "host" && strings.Contains(strings.ToLower(l.Text), "stop mcp instance")
	})

	if len(exits) > 0 && !in.Degraded {
		var out []Finding
		for i, s := range starts {
			if i+1 >= len(starts) {
				break
			}
			ended := false
			for _, x := range exits {
				if x.TS.After(s.TS) && (s.PID == 0 || x.PID == s.PID || x.PID == 0) {
					ended = true
				}
			}
			next := starts[i+1]
			if ended || (s.PID != 0 && next.PID == s.PID) {
				continue
			}
			ev := in.evidence(s, next)
			ev = append(ev, in.evidence(in.near(hostStops, s.TS, next.TS)...)...)
			out = append(out, Finding{
				Title: "SHIP server killed by the host",
				What: fmt.Sprintf("The SHIP server (pid %d) started at %s and never wrote an exit, stdin-closed or signal line. A new lead server started at %s. The first one was killed from outside without a clean stop.",
					s.PID, tl(in, s.TS), tl(in, next.TS)),
				Evidence: ev,
				Cause:    "The host (Antigravity) stopped the MCP instance, for example when the chat or window was reloaded, and killed the process with SIGKILL, which SHIP cannot catch. Anything it was running was cut off.",
				Code:     "internal/mcp/server.go (*Server).ServeContext (writes the exit/stdin_closed/signal lines); internal/engine/ops.go (*handle).reapCutOff (abandons runs a dead server left open)",
				Next:     "Check what you did in the host at that time. Say continue so the new server reaps what was cut off, and keep the chat open while a run is going.",
			})
		}
		return out
	}

	// No exit lines on record: only when a run was cut off.
	var out []Finding
	for _, rs := range in.pick(func(l Line) bool { return l.Kind == "run" && l.Event == "start" }) {
		end, hasEnd := in.runEnd(rs.RunID)
		if hasEnd && !(end.Orphaned || strings.Contains(strings.ToLower(end.Text), "abandon") || strings.Contains(strings.ToLower(end.Text), "its ship server stopped")) {
			continue
		}
		var later []Line
		for _, s := range starts {
			if s.TS.After(rs.TS) {
				later = append(later, s)
			}
		}
		if len(later) == 0 {
			continue
		}
		ev := in.evidence(rs)
		what := fmt.Sprintf("Run %s started at %s and was left open", rs.RunID, tl(in, rs.TS))
		if hasEnd {
			ev = append(ev, in.evidence(end)...)
			what = fmt.Sprintf("Run %s started at %s and ended at %s as abandoned: its SHIP server stopped first", rs.RunID, tl(in, rs.TS), tl(in, end.TS))
		}
		ev = append(ev, capEvidence(in.evidence(later...), 3)...)
		ev = append(ev, in.evidence(in.near(hostStops, rs.TS, later[0].TS.Add(time.Minute))...)...)
		out = append(out, Finding{
			Title:    "SHIP server killed by the host",
			What:     what + fmt.Sprintf(". A lead SHIP server initialized %d time(s) after it. This store's records have no exit lines, so the stop is inferred from the run, not seen.", len(later)),
			Evidence: ev,
			Cause:    "The host stopped the SHIP MCP instance while the run was in flight and killed the process before it could record anything; a later server found the run orphaned.",
			Code:     "internal/mcp/server.go (*Server).ServeContext; internal/engine/ops.go (*handle).reapCutOff (ends a run its server was cut off from as abandoned)",
			Next:     "Check what you did in the host at that time. Say continue to start again; keep the chat open while a run is going.",
		})
	}
	return out
}

func sortLines(ls []Line) {
	for i := 1; i < len(ls); i++ {
		for j := i; j > 0 && ls[j].TS.Before(ls[j-1].TS); j-- {
			ls[j], ls[j-1] = ls[j-1], ls[j]
		}
	}
}

// near returns the lines of ls between from and to (inclusive).
func (in *Input) near(ls []Line, from, to time.Time) []Line {
	var out []Line
	for _, l := range ls {
		if !l.TS.Before(from) && !l.TS.After(to) {
			out = append(out, l)
		}
	}
	return out
}

// runEnd finds the end line of a run.
func (in *Input) runEnd(runID string) (Line, bool) {
	for _, l := range in.Lines {
		if l.Kind == "run" && l.Event == "end" && l.RunID == runID {
			return l, true
		}
	}
	return Line{}, false
}
