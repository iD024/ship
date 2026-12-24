package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// The bundle of a two-day run stopped at 00:58 of its first night, a few
// minutes before the crash it was made for. Its rows all differed (each check run is a
// "started" and an "ended" row with its own command), so folding repeats saved nothing and
// the size limit cut everything after that point.

// tlRow is one entry of the rendered timeline: a row with the lines under it, or a line
// that isn't a row (header, date).
type tlRow struct {
	text  string // the whole first line
	time  string // "" when it isn't a row
	body  string // the text after time and role
	under []string
	warn  bool
	n     int // rows it stands for
}

func (r tlRow) String() string {
	return strings.Join(append([]string{r.text}, r.under...), "\n")
}

func parseTimeline(tl string) (rows []tlRow) {
	for _, ln := range strings.Split(tl, "\n") {
		m := rowRE.FindStringSubmatch(ln)
		switch {
		case m != nil:
			rows = append(rows, tlRow{text: ln, time: m[1], body: m[3], warn: strings.HasPrefix(m[3], "⚠"), n: 1})
		case strings.HasPrefix(ln, "         ") && len(rows) > 0 && rows[len(rows)-1].time != "": // failure output
			rows[len(rows)-1].under = append(rows[len(rows)-1].under, ln)
		default:
			rows = append(rows, tlRow{text: ln})
		}
	}
	return rows
}

// shortTimeline keeps the first and last rows, every date line and every warning, and
// replaces the rows between them by counts. When the warnings alone don't fit, those that
// differ only in numbers and ids become one line with a count, and as a last resort the
// middle goes; the first line always says what was done.
func shortTimeline(tl string, room int) string {
	rows := parseTimeline(tl)
	total := countRows(rows)
	const where = " `ship timeline` prints all of them."
	for _, alike := range []bool{false, true} {
		var out string
		for _, keep := range []int{0, 25, 50, 100, 200, 400, 800} { // rows kept whole at each end
			body, folded := foldMiddle(rows, max(keep, 10), alike)
			note := fmt.Sprintf("Shortened to fit: %d of %d rows are counted in the lines marked ⋯. The start, the end and every warning are here.", folded, total)
			if alike {
				note = fmt.Sprintf("Shortened to fit: %d of %d rows are counted in the lines marked ⋯, and warnings that differ only in numbers or ids share one line. The start, the end and every kind of warning are here.", folded, total)
			}
			if s := note + where + "\n" + body; len(s) <= room {
				out = s
			} else {
				break
			}
		}
		if out != "" {
			return out
		}
	}
	body, _ := foldMiddle(rows, 10, true)
	lines := strings.Split(body, "\n")
	note := fmt.Sprintf("Shortened to fit: this run has %d rows, more than fit even when folded, so the middle is left out where it says so.", total) + where + "\n"
	left := room - len(note) - 120
	head, tail := 0, len(lines)
	for a, b := 0, 0; head < tail; {
		if a <= b {
			a += len(lines[head]) + 1
			head++
		} else {
			tail--
			b += len(lines[tail]) + 1
		}
		if a+b > left {
			if a <= b || head == 0 {
				tail++
			} else {
				head--
			}
			break
		}
	}
	return note + strings.Join(lines[:head], "\n") + fmt.Sprintf("\n⋯ %d lines left out here ⋯\n", tail-head) + strings.Join(lines[tail:], "\n")
}

func countRows(rows []tlRow) (n int) {
	for _, r := range rows {
		if r.time != "" {
			n++
		}
	}
	return n
}

// foldMiddle renders rows with keep rows whole at each end and the ordinary ones between
// them counted. With alike, a warning like an earlier one (but for numbers and ids) is
// counted there.
func foldMiddle(rows []tlRow, keep int, alike bool) (body string, folded int) {
	total, at := countRows(rows), 0
	var out []tlRow
	var mid []tlRow
	flush := func() {
		if len(mid) == 0 {
			return
		}
		if len(mid) == 1 && len(mid[0].under) == 0 {
			out = append(out, mid[0])
		} else {
			folded += len(mid)
			out = append(out, tlRow{text: fmt.Sprintf("%s  ⋯ %d rows until %s: %s", mid[0].time, len(mid), mid[len(mid)-1].time, countKinds(mid))})
		}
		mid = nil
	}
	first := map[string]int{} // a warning's text without numbers -> its place in out
	for _, r := range rows {
		if r.time == "" {
			flush()
			out = append(out, r)
			continue
		}
		at++
		if at <= keep || at > total-keep {
			flush()
			out = append(out, r)
			continue
		}
		if !r.warn {
			mid = append(mid, r)
			continue
		}
		if key := digitRE.ReplaceAllString(r.body, "#"); alike {
			if i, ok := first[key]; ok {
				f := &out[i]
				if f.n > 1 {
					f.under = f.under[:len(f.under)-1]
				}
				f.n++
				f.under = append(f.under[:len(f.under):len(f.under)], fmt.Sprintf("         ⋯ and %d similar until %s", f.n-1, r.time))
				folded++
				continue
			}
			flush()
			first[key] = len(out)
		}
		flush()
		out = append(out, r)
	}
	flush()
	ls := make([]string, len(out))
	for i, r := range out {
		ls[i] = r.String()
	}
	return strings.Join(ls, "\n"), folded
}

var (
	runEndRE = regexp.MustCompile(`^run .* ended (\S+)`)
	toolRE   = regexp.MustCompile(`\bship_[a-z_]+`)
)

// countKinds says what rows were, commonest first: "14 runs passed, 6 ship_run, 2 git".
func countKinds(rows []tlRow) string {
	count := map[string]int{}
	for _, r := range rows {
		k := ""
		if m := runEndRE.FindStringSubmatch(r.body); m != nil {
			k = map[string]string{"pass": "runs passed", "fail": "runs failed"}[m[1]]
			if k == "" {
				k = "runs ended"
			}
		} else if strings.HasPrefix(r.body, "run ") && strings.HasSuffix(r.body, " started") {
			k = "runs started"
		} else if k = toolRE.FindString(r.body); k == "" {
			k, _, _ = strings.Cut(strings.TrimLeft(r.body, "·⏸ "), " ")
		}
		count[k]++
	}
	kinds := make([]string, 0, len(count))
	for k := range count {
		kinds = append(kinds, k)
	}
	sort.Slice(kinds, func(i, j int) bool {
		if count[kinds[i]] != count[kinds[j]] {
			return count[kinds[i]] > count[kinds[j]]
		}
		return kinds[i] < kinds[j]
	})
	var out []string
	other := 0
	for i, k := range kinds {
		if i < 5 {
			out = append(out, fmt.Sprintf("%d %s", count[k], k))
		} else {
			other += count[k]
		}
	}
	if other > 0 {
		out = append(out, fmt.Sprintf("%d other", other))
	}
	return strings.Join(out, ", ")
}

// The bundle keeps the whole timeline. Repeated lines are shortened instead of
// the end being cut off: a run of identical rows becomes "12 × ship_record → Recorded
// decision", and only when that still does not fit, a run of rows that differ only in
// numbers and ids is folded too. A long run whose rows all differ goes on to shortTimeline
// (bundle.go).

// bundleMax is the most a bundle file holds. A long run's timeline fits after folding.
const bundleMax = 120 << 10

// bundleSectionMax caps every section except the timeline.
const bundleSectionMax = 16 << 10

var (
	rowRE   = regexp.MustCompile(`^(\d\d:\d\d:\d\d)  (.{8}) (.*)$`)
	digitRE = regexp.MustCompile(`[0-9]+|\b[0-9a-f]{7,}\b`)
)

// foldTimeline shortens runs of repeated rows. With loose it also folds rows that differ
// only in numbers and ids. Date lines and failure-tail lines are never folded.
func foldTimeline(tl string, loose bool) string {
	lines := strings.Split(strings.TrimRight(tl, "\n"), "\n")
	var out []string
	type group struct {
		first, last, role, text, key string
		n                            int
		differ                       bool
	}
	var g *group
	flush := func() {
		if g == nil {
			return
		}
		switch {
		case g.n == 1:
			out = append(out, fmt.Sprintf("%s  %s %s", g.first, g.role, g.text))
		case g.differ:
			out = append(out, fmt.Sprintf("%s  %s %d × similar rows, first: %s (until %s)", g.first, g.role, g.n, g.text, g.last))
		default:
			out = append(out, fmt.Sprintf("%s  %s %d × %s (until %s)", g.first, g.role, g.n, g.text, g.last))
		}
		g = nil
	}
	for _, ln := range lines {
		m := rowRE.FindStringSubmatch(ln)
		if m == nil {
			flush()
			out = append(out, ln)
			continue
		}
		key := m[2] + "\x00" + m[3]
		if loose {
			key = m[2] + "\x00" + digitRE.ReplaceAllString(m[3], "#")
		}
		if g != nil && g.key == key {
			g.n++
			g.last = m[1]
			if m[3] != g.text {
				g.differ = true
			}
			continue
		}
		flush()
		g = &group{first: m[1], last: m[1], role: m[2], text: m[3], key: key, n: 1}
	}
	flush()
	return strings.Join(out, "\n")
}

// fitTimeline returns the whole timeline, folded as far as needed to fit in room bytes.
// 0.3.10 never cuts the end off: past the two folds, shortTimeline keeps the start, the end
// and every warning, and counts the rest.
func fitTimeline(tl string, room int) string {
	tl = strings.TrimRight(tl, "\n")
	for _, loose := range []bool{false, true} {
		if short := foldTimeline(tl, loose); len(short) <= room {
			return short
		}
	}
	return shortTimeline(tl, room)
}
