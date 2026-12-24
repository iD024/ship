package diagnose

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Rule 4 answers "the fix attempt changed nothing useful": a fix packet whose text is
// only the boilerplate sentences (the failing output never reached the Builder), or
// whose permitted writes include no file the failing output names (the Builder was
// pointed at the wrong files).
func rule04EmptyFix(in *Input) []Finding {
	var out []Finding
	for _, id := range sortedPacketIDs(in.Packets) {
		p := in.Packets[id]
		hl := (*Line)(nil)
		at, hl := in.handout(p)
		text := p.Fix
		if text == "" && hl != nil {
			text = strings.TrimPrefix(hl.Text, "fix: ")
		}
		isFix := strings.Contains(strings.ToLower(p.Reason), "fix") || p.Attempt > 1 && strings.TrimSpace(p.Fix) != ""
		if !isFix {
			continue
		}
		var ev []string
		if hl != nil {
			ev = append(ev, describe(in, *hl))
		} else {
			ev = append(ev, fmt.Sprintf("%s  packet %s (item %s, task %s, attempt %d, reason %q) created", tl(in, at), id, p.Item, p.Task, p.Attempt, p.Reason))
		}
		left := withoutBoilerplate(text)
		empty := len(left) < 20
		// Second branch: the writes must cover a file the failing output names.
		var fails []Failure
		for _, f := range in.Failures {
			if f.Item == p.Item && f.Purpose != "red" && (f.TS.Before(p.Created) || p.Created.IsZero()) {
				fails = append(fails, f)
			}
		}
		if len(fails) > 2 {
			fails = fails[len(fails)-2:]
		}
		named := map[string]bool{}
		var names []string
		for _, f := range fails {
			for _, n := range outputPaths(f.Tail + "\n" + f.Command) {
				if !named[n] {
					named[n] = true
					names = append(names, n)
				}
			}
		}
		covered := len(names) == 0 || len(p.Writes) == 0
		for _, n := range names {
			for _, w := range p.Writes {
				if writeCovers(w, n) {
					covered = true
				}
			}
		}
		if covered && !empty {
			continue
		}
		if empty {
			ev = append(ev, fmt.Sprintf("fix text: %q (%d chars left after removing the standard sentences)", clipStr(text, 160), len(left)))
		}
		for _, f := range fails {
			ev = append(ev, fmt.Sprintf("%s  failed check %s run %s exit %d  [%s]", tl(in, f.TS), clipStr(f.Command, 70), f.RunID, f.Exit, f.Ref))
		}
		if len(names) > 0 {
			ev = append(ev, "files the failing output names: "+strings.Join(capStrings(names, 6), ", "))
		}
		if len(p.Writes) > 0 {
			ev = append(ev, "files the packet may write: "+strings.Join(capStrings(p.Writes, 6), ", "))
		}
		if empty {
			what := fmt.Sprintf("The fix packet %s for task %s (item %s) carries only the standard sentences. The output of the failing check, which is what the Builder needs to fix, is not in it.", id, p.Task, p.Item)
			if !covered {
				what += " Its permitted writes also include none of the files the failing output names, so the Builder could neither see nor touch what failed."
			}
			out = append(out, Finding{
				Title:    "Fix packet without the failing output",
				What:     what,
				Evidence: ev,
				Cause:    "The fix text was built from a check run whose output could not be read (no output blob, or the failing check was not found in the item state), so the tails section stayed empty.",
				Code:     "internal/engine/conductor.go (*conductor).finishFix (builds the fix text; h.outputTail supplies the tail, and the task and writes are picked there)",
				Next:     "Do not trust the Builder's next attempt. Read the failing output with ship_status or the run log yourself and tell the Builder what to fix, or say stop and fix it by hand.",
			})
			continue
		}
		out = append(out, Finding{
			Title: "Fix packet aimed at the wrong files",
			What: fmt.Sprintf("The fix packet %s for task %s (item %s) may write none of the files the failing output names, so the Builder could not fix what failed.",
				id, p.Task, p.Item),
			Evidence: ev,
			Cause:    "The fix task was picked from the first failing criterion's owner, or the last task, whose write list does not include the files in the output.",
			Code:     "internal/engine/conductor.go (*conductor).finishFix (picks the task and widens the writes)",
			Next:     "Tell the Builder which files the output names, or fix those files yourself: the packet will keep failing the same check.",
		})
	}
	return out
}

var boilerplate = []string{
	"the part's finish gate failed on the checkout after the crew's work was applied.",
	"fix only what the output below shows.",
	"last lines of its output:",
}

func withoutBoilerplate(s string) string {
	s = strings.ToLower(s)
	for _, b := range boilerplate {
		s = strings.ReplaceAll(s, b, "")
	}
	return strings.Join(strings.Fields(s), "")
}

var (
	pathRe = regexp.MustCompile(`[A-Za-z0-9_@.\-]+(?:/[A-Za-z0-9_@.\-]+)+\.[A-Za-z0-9]{1,5}\b`)
	// a path under a usual source directory, with or without an extension
	dirRe = regexp.MustCompile(`\b(?:lib|test|tests|src|app|cmd|internal|pkg|android|ios|web|spec)/[A-Za-z0-9_@.\-]+(?:/[A-Za-z0-9_@.\-]+)*`)
)

// outputPaths extracts repository-relative file paths from check output. Absolute paths
// (an absolute path's tail is also matched, so it is cut at the directory root) and URLs
// are skipped.
func outputPaths(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, re := range []*regexp.Regexp{pathRe, dirRe} {
		for _, ix := range re.FindAllStringIndex(s, -1) {
			m := strings.TrimRight(s[ix[0]:ix[1]], ".")
			if ix[0] > 0 && (s[ix[0]-1] == '/' || s[ix[0]-1] == ':' && ix[0] > 1 && s[ix[0]-2] != ' ' && strings.Contains(s[max(0, ix[0]-8):ix[0]], "package")) {
				continue
			}
			m = strings.TrimPrefix(m, "./")
			if seen[m] || strings.Contains(m, "://") {
				continue
			}
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// writeCovers reports whether a packet write entry (a path or a glob like android/**)
// covers file n.
func writeCovers(w, n string) bool {
	w = strings.TrimPrefix(w, "./")
	if w == n || !strings.Contains(path.Base(n), ".") && strings.HasPrefix(w, n+".") {
		return true
	}
	if ok, _ := path.Match(w, n); ok {
		return true
	}
	if i := strings.IndexAny(w, "*?["); i >= 0 {
		return strings.HasPrefix(n, w[:i])
	}
	return strings.HasSuffix(w, "/") && strings.HasPrefix(n, w)
}

func capStrings(s []string, n int) []string {
	if len(s) <= n {
		return s
	}
	return append(append([]string{}, s[:n]...), fmt.Sprintf("… +%d more", len(s)-n))
}
