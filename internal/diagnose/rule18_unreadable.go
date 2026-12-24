package diagnose

import (
	"fmt"
	"strings"
)

// Rule 18: git can't read the run's branch, a recorded commit or an item's starting files.
func rule18Unreadable(in *Input) []Finding {
	if len(in.Unreadable) == 0 {
		return nil
	}
	var ev, what []string
	for _, u := range in.Unreadable {
		what = append(what, u.What)
		ev = append(ev, strings.TrimSpace(fmt.Sprintf("%s %s: %s", u.Part, u.Item, u.Err)))
	}
	return []Finding{{
		What:     "Git can't read " + strings.Join(what, ", ") + ".",
		Evidence: capEvidence(ev, 12),
		Cause:    "The machine or WSL stopped before git's files reached the disk, so an object is empty or missing.",
		Code:     "internal/engine/protect.go (*Engine).repairRun and (*handle).ensureBase (both repair on the next ship_next)",
		Next:     "Don't run git gc, prune or reset. Say continue: SHIP rebuilds the lost commits from its records and says so, or names the file it can't get back.",
	}}
}
