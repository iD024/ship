package diagnose

import (
	"fmt"
	"strings"
)

// Rule 17: a part SHIP called finished that isn't on the run's branch.
func rule17Uncommitted(in *Input) []Finding {
	var ev, parts []string
	for _, it := range in.Items {
		if !it.Finished || !it.Commits || it.Commit != "" || it.NoChange {
			continue
		}
		parts = append(parts, orStr(it.Part, it.ID))
		ev = append(ev, evidenceAt(in, it.Updated, fmt.Sprintf("%s %s: %s, no commit recorded", it.Part, it.ID, it.Status), it.ID+"/events.jsonl"))
	}
	if len(parts) == 0 {
		return nil
	}
	return []Finding{{
		What:     fmt.Sprintf("%s finished, but no commit of it was recorded on the run's branch. Its files are only in the checkout.", strings.Join(parts, ", ")),
		Evidence: ev,
		Cause:    "The commit was made in a later step than the finish (up to 0.3.9), and the run ended or the part was finished by hand before that step; or the commit was refused (see \"git\" lines in the timeline).",
		Code:     "internal/engine/protect.go (*handle).closePart; internal/engine/commit.go (*handle).commitToBranch",
		Next:     "Say continue: ship_next commits it (0.3.10). Until then, don't clean or reset the checkout.",
	}}
}
