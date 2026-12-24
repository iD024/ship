package diagnose

import "fmt"

// Rule 3 answers "something is still running": a run started, never ended, and its
// process group still has members. It is a hung or orphaned build that no server owns.
// A never-ended run whose group is gone (or unknown) is left to rule 2.
func rule03HungGroup(in *Input) []Finding {
	if in.GroupAlive == nil {
		return nil
	}
	var out []Finding
	for _, rs := range in.pick(func(l Line) bool { return l.Kind == "run" && l.Event == "start" && l.PGID > 0 }) {
		if _, ended := in.runEnd(rs.RunID); ended || !in.GroupAlive(rs.PGID) {
			continue
		}
		out = append(out, Finding{
			Title: "Process group left running",
			What: fmt.Sprintf("Run %s (%s) started at %s and has no end line, and process group %d still has live members. A build or test is still running with nothing waiting for it.",
				rs.RunID, clipStr(rs.Command, 80), tl(in, rs.TS), rs.PGID),
			Evidence: in.evidence(rs),
			Cause:    "The run hung, or its SHIP server went away while the child kept going; no server owns the group any more.",
			Code:     "internal/engine/ops.go (*handle).reapCutOff and the run runner's process-group handling (internal/fsx GroupMembers)",
			Next:     fmt.Sprintf("Look at it with `ps -g %d`; stop it with `kill -TERM -%d` if it is stuck, then say continue so SHIP records the run as abandoned.", rs.PGID, rs.PGID),
		})
	}
	return out
}
