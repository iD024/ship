package diagnose

import (
	"fmt"
	"slices"
	"strings"
)

// Rule 20: a Builder's or Reviewer's ship_report that failed, with the error it got. One
// that was refused for the work in it and put right by the same subagent is no finding.
func rule20Reports(in *Input) []Finding {
	var out []Finding
	for _, refused := range []bool{false, true} {
		var ev, who []string
		first, n := "", 0
		for _, r := range in.Reports {
			if r.Refused != refused || !r.Later.IsZero() && (r.Refused || r.Role == "reviewer") {
				continue
			}
			name := strings.TrimSpace(r.Part + " " + orStr(r.Task, orStr(r.Role, "report")))
			n++
			if !slices.Contains(who, name) {
				who = append(who, name)
			}
			first = orStr(first, r.Err)
			ev = append(ev, evidenceAt(in, r.TS, fmt.Sprintf("%s, %s: %s", name, r.Packet, clipStr(r.Err, 300)), r.Ref))
			if !r.Later.IsZero() {
				ev = append(ev, "  it went through at "+tl(in, r.Later))
			}
		}
		if len(who) == 0 {
			continue
		}
		f := Finding{Evidence: capEvidence(ev, 12), Code: "internal/engine/task.go (*builderCtx).handIn; internal/engine/handin.go"}
		count := fmt.Sprintf("%d reports", n)
		if n == 1 {
			count = "1 report"
		}
		if refused {
			f.Title = "Report refused and never put right"
			f.What = fmt.Sprintf("SHIP refused %s (%s), and no later one went through. The reason it gave: %s", count, strings.Join(who, ", "), clipStr(first, 300))
			f.Cause = "The work lacked something SHIP checks (a passing run, a file outside the task), and the subagent stopped before it was put right."
			f.Next = "Read the reason above. Say continue: SHIP starts the task again with that reason, or asks you."
		} else {
			f.Title = "Report failed"
			f.What = fmt.Sprintf("%s (%s) failed with an error, not for the work in it: %s", count, strings.Join(who, ", "), clipStr(first, 300))
			f.Cause = "SHIP or git couldn't take the finished work (a lock left behind, a full disk, a folder git refuses), or the call itself was wrong. The error says which."
			f.Next = "Put right what the error names and say continue: SHIP hands the same files in again. If the error is about a command SHIP itself made, report it as a SHIP bug; the files stay in the Builder's folder."
		}
		out = append(out, f)
	}
	return out
}
