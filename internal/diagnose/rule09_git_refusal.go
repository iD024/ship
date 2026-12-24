package diagnose

import (
	"fmt"
	"strings"
)

// Rule 9 answers "SHIP could not commit": git refused (with its own message), or a gate
// or run line mentions an unborn branch, read-tree trouble or untracked files that would
// be overwritten.
func rule09GitRefusal(in *Input) []Finding {
	phrases := []string{"unborn", "read-tree", "would be overwritten", "untracked working tree files"}
	ls := in.pick(func(l Line) bool {
		if l.Kind == "meter" || l.Kind == "hook" {
			return false
		}
		if l.Kind == "git" && l.Event == "refused" {
			return true
		}
		t := strings.ToLower(l.Text + " " + l.ErrorText)
		for _, p := range phrases {
			if strings.Contains(t, p) {
				return true
			}
		}
		return false
	})
	if len(ls) == 0 {
		return nil
	}
	return []Finding{{
		Title:    "Git refused",
		What:     fmt.Sprintf("Git (or a gate that ran it) refused %d time(s). Git's own message is in the evidence.", len(ls)),
		Evidence: capEvidence(in.evidence(ls...), 8),
		Cause:    "The checkout is in a state SHIP's commit cannot move through: a branch with no commit yet, files in the way that git would overwrite (untracked or changed), or a branch that moved.",
		Code:     "internal/engine/commit.go (*handle).commitToBranch / commitToBranch0 (update-ref, read-tree)",
		Next:     "Run `git status` in the repository: commit, stash or remove the files git names, or make a first commit on an unborn branch, then say continue.",
	}}
}
