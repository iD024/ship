package diagnose

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Rule 7 answers "it keeps failing the same way": one check (same command, or the same
// criterion) failing three or more times in one item, and the same normalised error
// showing up in two or more different items within 14 days.
func rule07RepeatFailure(in *Input) []Finding {
	var out []Finding
	// Part A: per item and check.
	type key struct{ item, what string }
	runs := map[key]map[string]string{} // key -> run id -> evidence line
	add := func(k key, id, ev string) {
		if runs[k] == nil {
			runs[k] = map[string]string{}
		}
		runs[k][id] = ev
	}
	for _, f := range in.Failures {
		if f.Purpose == "red" { // the failing test that is written first
			continue
		}
		id := orStr(f.RunID, f.Ref)
		ev := fmt.Sprintf("%s  failed %s run %s exit %d  [%s]", tl(in, f.TS), clipStr(f.Command, 70), f.RunID, f.Exit, f.Ref)
		if c := strings.TrimSpace(f.Command); c != "" {
			add(key{f.Item, "command " + c}, id, ev)
		}
		if f.Criterion != "" {
			add(key{f.Item, "criterion " + f.Criterion}, id, ev)
		}
	}
	for _, l := range in.Lines {
		if l.Kind == "run" && l.Event == "end" && l.Error && l.Purpose != "red" && l.Item != "" && l.Command != "" {
			add(key{l.Item, "command " + strings.TrimSpace(l.Command)}, orStr(l.RunID, l.Ref), describe(in, l))
		}
	}
	var keys []key
	for k, m := range runs {
		if len(m) >= 3 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].item != keys[j].item {
			return keys[i].item < keys[j].item
		}
		return keys[i].what < keys[j].what
	})
	for _, k := range keys {
		var ev []string
		for _, e := range runs[k] {
			ev = append(ev, e)
		}
		sort.Strings(ev)
		out = append(out, Finding{
			Title:    "The same check keeps failing",
			What:     fmt.Sprintf("In item %s the %s failed %d times. Repeating the attempt is not changing the outcome.", k.item, clipStr(k.what, 90), len(runs[k])),
			Evidence: capEvidence(ev, 6),
			Cause:    "The failure is not what the attempts are changing: a wrong file is being edited, the check itself is broken or the environment is, or the fix text does not carry the real error.",
			Code:     "internal/engine/conductor.go (*conductor).finishFix and the fix-attempt limit; internal/engine/verification.go (*handle).runChecks",
			Next:     "Run the check yourself in the checkout and read the first error. Fix the environment or the check, or tell the Lead the real cause, before another attempt.",
		})
	}
	// Part B: the same error across items.
	byErr := map[string]map[string]Failure{} // normalised error -> item -> failure
	for _, f := range in.History {
		if f.Purpose == "red" || !in.Now.IsZero() && in.Now.Sub(f.TS) > 14*24*time.Hour {
			continue
		}
		n := normaliseError(f.Tail)
		if len(n) < 8 {
			continue
		}
		if byErr[n] == nil {
			byErr[n] = map[string]Failure{}
		}
		if old, ok := byErr[n][f.Item]; !ok || f.TS.After(old.TS) {
			byErr[n][f.Item] = f
		}
	}
	var errs []string
	for n, m := range byErr {
		if len(m) >= 2 {
			errs = append(errs, n)
		}
	}
	sort.Strings(errs)
	for _, n := range errs {
		var fs []Failure
		for _, f := range byErr[n] {
			fs = append(fs, f)
		}
		sort.Slice(fs, func(i, j int) bool { return fs[i].TS.Before(fs[j].TS) })
		var ev []string
		for _, f := range fs {
			ev = append(ev, fmt.Sprintf("%s  item %s run %s %s  [%s]", tl(in, f.TS), f.Item, f.RunID, clipStr(f.Command, 60), f.Ref))
		}
		out = append(out, Finding{
			Title:    "The same error across items",
			What:     fmt.Sprintf("The error %q appeared in %d different items in the last 14 days. It is probably the project or the machine, not the individual task.", clipStr(n, 100), len(fs)),
			Evidence: capEvidence(ev, 6),
			Cause:    "A shared cause outside any one task: a broken toolchain or dependency, a stale generated file, or a check that was never able to pass here.",
			Code:     "internal/engine/verification.go (*handle).runChecks (where the check runs); the project's own check command",
			Next:     "Reproduce it once by hand in the checkout and fix that cause, then restart the work. More attempts will repeat it.",
		})
	}
	return out
}

var (
	reTime = regexp.MustCompile(`\d{4}-\d\d-\d\d[T ][\d:.]+Z?|\b\d\d:\d\d(:\d\d)?\b`)
	reHex  = regexp.MustCompile(`0x[0-9a-fA-F]+|\b[0-9a-f]{7,}\b`)
	reLC   = regexp.MustCompile(`:\d+(:\d+)?`)
	reNum  = regexp.MustCompile(`\d+`)
)

// normaliseError takes the first line of tail that names an error and strips what varies
// between runs: timestamps, hex, line:col and numbers.
func normaliseError(tail string) string {
	for _, ln := range strings.Split(tail, "\n") {
		if !(strings.Contains(ln, "error") || strings.Contains(ln, "Error") || strings.Contains(ln, "FAILED") || strings.Contains(ln, "Exception")) {
			continue
		}
		ln = reTime.ReplaceAllString(ln, "")
		ln = reHex.ReplaceAllString(ln, "")
		ln = reLC.ReplaceAllString(ln, "")
		ln = reNum.ReplaceAllString(ln, "")
		return strings.Join(strings.Fields(ln), " ")
	}
	return ""
}
