package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/worktree"
)

// M3: the Crew block of `ship stats ITEM`, and `ship stats ITEM --compare OTHER`.
// Everything comes from the event log and the call counter: no file contents and no
// command output.

// crewStats is the Crew block, or "" for an item without a crew.
func crewStats(st *State, calls map[string]int) string {
	c := st.Crew
	if len(st.Tasks) == 0 || c == nil || len(c.Waves) == 0 {
		return ""
	}
	var b strings.Builder
	reasons := map[string]int{}
	for _, a := range c.Attempts {
		r := a.Reason
		if r == "" {
			r = "first"
		}
		reasons[r]++
	}
	fmt.Fprintf(&b, "Crew: %d wave(s) of %d planned, %d Builder attempt(s) (%s), %d early ship_wave poll(s).\n", len(c.Waves), len(c.wavePlan()), len(c.Attempts), countList(reasons), c.Polls)
	bcalls := map[string]int{}
	for k, n := range calls {
		if strings.HasPrefix(k, "builder:") {
			bcalls[strings.TrimPrefix(k, "builder:")] = n
		}
	}
	if len(bcalls) > 0 {
		fmt.Fprintf(&b, "Builder server calls: %s. Builder file reads: not visible (hooks don't fire in isolated subagents).\n", countList(bcalls))
	} else {
		b.WriteString("Builder server calls: not counted. Builder file reads: not visible.\n")
	}
	for _, t := range st.Tasks {
		var att, writes, runs, rej int
		var files []string
		var dur time.Duration
		for _, a := range c.Attempts {
			if a.Task != t.ID {
				continue
			}
			att++
			writes += a.Writes
			runs += len(a.Runs)
			rej += len(a.Rejections)
			if a.Report != nil {
				files = a.Report.Files
				if !a.Claimed.IsZero() {
					dur += a.Report.TS.Sub(a.Claimed)
				}
			}
		}
		if att == 0 {
			continue
		}
		line := fmt.Sprintf("- %s: %d attempt(s), %d write(s), %d run(s), %d refused report(s), %d file(s) changed", t.ID, att, writes, runs, rej, len(files))
		if cur := c.Current(t.ID); cur != nil && cur.Report != nil && st.Root != "" {
			cx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			r := worktree.Repo{Root: st.Root}
			if d, ok := diffSize(cx, r, cur.From, cur.Report.Commit); ok {
				line += fmt.Sprintf(", +%d/-%d lines (tests +%d)", d.added, d.removed, d.testAdded)
			}
			if deps := newDependencies(cx, r, cur.From, cur.Report.Commit); len(deps) > 0 {
				line += ", new dependency: " + strings.Join(deps, ", ")
			}
			cancel()
		}
		if dur > 0 {
			line += fmt.Sprintf(", %s claim to report", dur.Round(time.Second))
		}
		b.WriteString(line + "\n")
	}
	// A Builder that replied NO TOOLS is invoked again, so its packet is claimed late.
	// SHIP can't see the reply itself; a long start-to-claim gap is the trace it leaves.
	var claimed, slow int
	for _, a := range c.Attempts {
		if a.Claimed.IsZero() || a.Created.IsZero() {
			continue
		}
		claimed++
		if a.Claimed.Sub(a.Created) > slowClaim {
			slow++
		}
	}
	if claimed > 0 {
		fmt.Fprintf(&b, "Builder starts: %d of %d claimed their packet more than %s after it was issued (a re-invoke after NO TOOLS looks like this).\n", slow, claimed, slowClaim)
	}
	if n := reinvokes(st); n > 0 {
		fmt.Fprintf(&b, "NO TOOLS re-invokes by ship_next: %d.\n", n)
	}
	fmt.Fprintf(&b, "Builders working at the same time: %s in all.\n", overlap(c).Round(time.Second))
	for _, w := range c.Waves {
		if w.Integrated == nil {
			fmt.Fprintf(&b, "Wave %d: started %s, not integrated.\n", w.N, w.Started.Local().Format("15:04"))
			continue
		}
		last := w.Started
		for _, id := range w.Tasks {
			if a := c.Current(id); a != nil && a.Report != nil && a.Report.TS.After(last) {
				last = a.Report.TS
			}
		}
		fmt.Fprintf(&b, "Wave %d: %d integration check(s); last report %s after the start, integrated %s after it.\n", w.N, len(w.Integrated.Checks), last.Sub(w.Started).Round(time.Second), w.Integrated.TS.Sub(last).Round(time.Second))
	}
	switch {
	case c.Solo != "":
		fmt.Fprintf(&b, "Crew stopped: %s.\n", c.Solo)
	case c.Apply != nil && c.Apply.Applied:
		fmt.Fprintf(&b, "Applied: %d file(s).\n", len(c.Apply.Files))
	case c.Apply != nil:
		fmt.Fprintf(&b, "Held: %s.\n", c.Apply.Reason)
	}
	return b.String()
}

// slowClaim is the start-to-claim gap past which a Builder start is counted as slow.
const slowClaim = 90 * time.Second

// overlap is how long two or more Builders were working at once (claim to report, or
// to their last call).
func overlap(c *Crew) time.Duration {
	type edge struct {
		t time.Time
		d int
	}
	var es []edge
	for _, a := range c.Attempts {
		if a.Claimed.IsZero() {
			continue
		}
		end := a.LastSide
		if a.Report != nil {
			end = a.Report.TS
		}
		if !end.After(a.Claimed) {
			continue
		}
		es = append(es, edge{a.Claimed, 1}, edge{end, -1})
	}
	sort.Slice(es, func(i, j int) bool {
		if es[i].t.Equal(es[j].t) {
			return es[i].d < es[j].d
		}
		return es[i].t.Before(es[j].t)
	})
	var total time.Duration
	n := 0
	var since time.Time
	for _, e := range es {
		if n >= 2 {
			total += e.t.Sub(since)
		}
		n += e.d
		since = e.t
	}
	return total
}

// figures are the numbers --compare sets side by side.
type figures struct {
	time                          time.Duration
	calls, runs, rounds, finishes int
	attempts                      int
	added, removed, testAdded     int // -1 when the repository can't be read
}

func (e *Engine) itemFigures(item string) (figures, error) {
	var f figures
	_, dir, err := e.findItem(item)
	if err != nil {
		return f, err
	}
	lg, err := record.Open(dir, item)
	if err != nil {
		return f, err
	}
	evs, _, err := lg.Events()
	if err != nil || len(evs) == 0 {
		return f, fmt.Errorf("item %s has no events", item)
	}
	st := Project(evs)
	end := evs[len(evs)-1].TS
	for _, ev := range evs {
		switch ev.Kind {
		case "finish_attempt":
			f.finishes++
			end = ev.TS
		case "review_accepted":
			end = ev.TS
		}
	}
	f.time = end.Sub(evs[0].TS)
	_, f.calls, _ = readCalls(filepath.Join(dir, callsFile))
	f.runs = len(st.Runs)
	for _, r := range st.Reviews {
		if st.reportFor(r.Packet) != nil {
			f.rounds++
		}
	}
	if st.Crew != nil {
		f.attempts = len(st.Crew.Attempts)
	}
	f.added, f.removed, f.testAdded = -1, -1, -1
	if st.LastFinish != nil && st.LastFinish.Tree != "" && st.BaseTree != "" && st.Root != "" {
		cx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if d, ok := diffSize(cx, worktree.Repo{Root: st.Root}, st.BaseTree, st.LastFinish.Tree); ok {
			f.added, f.removed, f.testAdded = d.added, d.removed, d.testAdded
		}
		cancel()
	}
	return f, nil
}

// CompareStats prints item's figures beside other's (typically a solo run of similar
// work) with the differences.
func (e *Engine) CompareStats(item, other string) (string, error) {
	a, err := e.itemFigures(item)
	if err != nil {
		return "", err
	}
	o, err := e.itemFigures(other)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%-22s %14s %14s %10s\n", "", item[len(item)-6:], other[len(other)-6:], "change")
	row := func(name string, x, y int) {
		fmt.Fprintf(&b, "%-22s %14d %14d %+10d\n", name, x, y, x-y)
	}
	fmt.Fprintf(&b, "%-22s %14s %14s %10s\n", "time", a.time.Round(time.Second), o.time.Round(time.Second), signed(a.time-o.time))
	row("SHIP tool calls", a.calls, o.calls)
	row("commands run", a.runs, o.runs)
	row("review rounds", a.rounds, o.rounds)
	row("finish attempts", a.finishes, o.finishes)
	row("Builder attempts", a.attempts, o.attempts)
	if a.added >= 0 && o.added >= 0 {
		row("lines added", a.added, o.added)
		row("lines removed", a.removed, o.removed)
		row("test lines added", a.testAdded, o.testAdded)
	}
	return b.String(), nil
}

func signed(d time.Duration) string {
	d = d.Round(time.Second)
	if d >= 0 {
		return "+" + d.String()
	}
	return d.String()
}

// reinvokes counts the Builder starts ship_next repeated after NO TOOLS (0.3.7).
func reinvokes(st *State) int {
	n := 0
	for _, r := range st.Reinvoked {
		n += len(r)
	}
	return n
}
