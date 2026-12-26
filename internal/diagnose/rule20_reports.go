package diagnose

import (
	"fmt"
)

// Rule 20: a Reviewer's ship_report that failed and that no later one put right, with the
// error it got.
func rule20Reports(in *Input) []Finding {
	var ev []string
	first := ""
	for _, r := range in.Reports {
		if !r.Later.IsZero() {
			continue
		}
		first = orStr(first, r.Err)
		ev = append(ev, evidenceAt(in, r.TS, fmt.Sprintf("%s, %s: %s", partName(r.Part, r.Item), r.Packet, clipStr(r.Err, 300)), r.Ref))
	}
	if len(ev) == 0 {
		return nil
	}
	return []Finding{{
		Title:    "Report failed",
		What:     fmt.Sprintf("The Reviewer's report failed %s and no later one went through: %s", times(len(ev)), clipStr(first, 300)),
		Evidence: capEvidence(ev, 12),
		Cause:    "The report lacked something SHIP checks (a quote from the changed file, a criterion), or the call itself was wrong. The error says which.",
		Code:     "internal/engine/review.go (*Engine).Report",
		Next:     "Say continue: SHIP starts the Reviewer again. If the error is about a command SHIP itself made, report it as a SHIP bug.",
	}}
}
