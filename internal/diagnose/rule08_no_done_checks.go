package diagnose

import (
	"fmt"
	"strings"
)

// Rule 8 answers "it said verified but nothing checked the whole thing": the approved
// plan proposed done checks (the commands that prove the part works as a whole), the
// charter kept none, and the run had none, so 0.3.7's run_checks gate had nothing to run.
func rule08NoDoneChecks(in *Input) []Finding {
	if len(in.CharterDoneChecks) > 0 || len(in.PlanDoneChecks) == 0 || len(in.RunDoneChecks) > 0 {
		return nil
	}
	ev := []string{"the plan proposed: " + strings.Join(capStrings(in.PlanDoneChecks, 6), "; "), "the charter has: no done checks", "the run's gate list (run_checks): empty"}
	ev = append(ev, in.evidence(in.pick(func(l Line) bool {
		return l.Kind == "event" && (l.Event == "run_checks" || l.Event == "charter_approved")
	})...)...)
	return []Finding{{
		Title:    "No done checks gated the run",
		What:     fmt.Sprintf("The plan proposed %d done check(s), but the charter was approved without them and the run recorded none, so finishing a part was never gated on them.", len(in.PlanDoneChecks)),
		Evidence: capEvidence(ev, 8),
		Cause:    "The done checks were dropped between the plan and the charter (not carried into the approved charter), so run_checks had an empty list.",
		Code:     "internal/engine/spec_plan.go (plan done checks) and internal/engine/spec_intake.go (part item creation, runChecks); internal/engine/verification.go (*handle).runChecks",
		Next:     "Run the proposed commands yourself before you trust this build, or add them as done checks and start the run again.",
	}}
}
