package diagnose

import (
	"fmt"
	"strings"
	"time"
)

// Rule 1 answers "the Builder said NO TOOLS": the Conductor had to invoke a Builder again
// because it never fetched its packet, or a Builder's SHIP server started
// within a couple of seconds of the hand-out and the packet was then never claimed. The
// host started the subagent before its MCP tools were connected.
func rule01ServerRace(in *Input) []Finding {
	var out []Finding
	for _, id := range sortedPacketIDs(in.Packets) {
		p := in.Packets[id]
		at, hl := in.handout(p)
		if at.IsZero() || p.ByLead {
			continue
		}
		claimed := p.Claimed
		var fetched time.Time
		var retries []Line
		for _, l := range in.Lines {
			if l.Packet != id {
				continue
			}
			if l.Event == "task_claimed" || l.Role == "builder" && l.Kind == "call" && l.Tool == "ship_packet" {
				claimed = true
				if fetched.IsZero() && !l.TS.Before(at) {
					fetched = l.TS
				}
			}
			if l.Kind == "conduct" && l.Event == "no_tools_retry" && !l.TS.Before(at) {
				retries = append(retries, l)
			}
		}
		// The start that belongs to this hand-out: up to the retry (or the fetch), for a
		// minute at most. Under load the host needs several seconds (0.3.10, run 3: four).
		until := at.Add(time.Minute)
		if len(retries) > 0 && retries[0].TS.Before(until) {
			until = retries[0].TS
		}
		if !fetched.IsZero() && fetched.Before(until) {
			until = fetched
		}
		var starts []Line
		quick := false // the race this rule was written for
		for _, l := range in.Lines {
			isStart := l.Kind == "call" && l.Method == "initialize" || l.Kind == "server" && l.Event == "start"
			if l.Role == "builder" && isStart && l.TS.After(at.Add(-time.Second)) && l.TS.Before(until) {
				starts = append(starts, l)
				quick = quick || l.TS.Before(at.Add(3*time.Second))
			}
		}
		if len(retries) == 0 && !(quick && !claimed) {
			continue
		}
		var ev []string
		if hl != nil {
			ev = append(ev, describe(in, *hl))
		} else {
			ev = append(ev, fmt.Sprintf("%s  packet %s handed out (packet record, item %s)", tl(in, at), id, p.Item))
		}
		ev = append(ev, in.evidence(starts...)...)
		ev = append(ev, in.evidence(retries...)...)
		var what []string
		say := func(f string, a ...any) { what = append(what, fmt.Sprintf(f, a...)) }
		if len(retries) > 0 {
			say("The Builder for task %s (packet %s, item %s) didn't fetch its packet, so the Conductor invoked it again %s (NO TOOLS retry).", p.Task, id, p.Item, times(len(retries)))
		} else {
			say("The Builder for task %s (packet %s, item %s) never fetched its packet.", p.Task, id, p.Item)
		}
		if len(starts) > 0 {
			say("A Builder's SHIP server started %s after the hand-out.", max(0, starts[0].TS.Sub(at)).Round(100*time.Millisecond))
		} else {
			say("SHIP's logs have no start of a Builder's SHIP server between the hand-out and %s.", tl(in, until))
		}
		switch {
		case len(retries) == 0:
		case !fetched.IsZero():
			say("It fetched its packet at %s.", tl(in, fetched))
		case !claimed:
			say("The packet was never claimed.")
		}
		out = append(out, Finding{
			Title:    "Builder started without its tools or packet (NO TOOLS / NO PACKET)",
			What:     strings.Join(what, " "),
			Evidence: ev,
			Cause:    "The host launched the Builder subagent before its SHIP MCP tools had finished connecting, so the Builder saw no ship_packet tool and answered NO TOOLS.",
			Code:     "internal/engine/conductor.go (*conductor).unstarted (re-invokes up to maxReinvokes, then asks the owner); internal/mcp/server.go (*Server).ServeContext (Builder role server)",
			Next:     next01(claimed),
		})
	}
	return out
}

func next01(claimed bool) string {
	if claimed {
		return "Nothing to do now: the second start worked. If it happens in most runs, restart the Antigravity app or reconnect the ship_build server."
	}
	return "Call ship_next again: it starts that Builder again. If it repeats, restart the Antigravity app or reconnect the ship_build server, then say continue."
}
