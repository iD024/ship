package diagnose

import (
	"strings"
	"time"
)

// waitedForOwner reports whether the silence from a to b was the owner's turn: SHIP had asked
// them something or shown a finished item, or the agent had ended its turn with nobody at
// work, and nothing was done after that; or their answer is the first thing after it.
func (in *Input) waitedForOwner(a, b time.Time) bool {
	asked, stopped, busy := false, false, false
	for _, l := range in.pick(func(l Line) bool { return !l.TS.After(a) }) {
		switch {
		case l.Kind == "conduct" && l.Event == "ask", l.Kind == "conduct" && l.Event == "step" && l.Action == "ask":
			asked, busy = true, false
		case l.Kind == "gate" && l.Event == "finish":
			asked = l.Decision == "ready_for_review"
		case l.Kind == "hook" && l.Event == "Stop" && l.Role == "lead":
			stopped = l.Decision == "stop"
			asked = asked || l.Reason == "asks_owner"
		case l.Kind == "conduct" && l.Event == "step":
			asked, stopped = false, false
			busy = l.Action == "invoke" || l.Action == "do" || l.Action == "wait"
		case l.Kind == "run" || l.Kind == "call" && l.Method == "tools/call" && !looksOnly(l.Tool) && !(l.Tool == "ship_next" && l.Action == "ask"):
			asked, stopped = false, false
		}
	}
	if asked || stopped && !busy {
		return true
	}
	next := in.pick(func(l Line) bool { return !l.TS.Before(b) && l.Kind == "call" && l.Method == "tools/call" })
	return len(next) > 0 && next[0].Tool == "ship_record" && strings.Contains(next[0].Args, "source=user_chat")
}

// looksOnly: a call that does no work; ship_finish has its gate line.
func looksOnly(tool string) bool {
	return tool == "ship_status" || tool == "ship_doctor" || tool == "ship_handoff" || tool == "ship_finish"
}
