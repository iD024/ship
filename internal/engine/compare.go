package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/worktree"
)

// `ship stats ITEM --compare OTHER`.
// Everything comes from the event log and the call counter: no file contents and no
// command output.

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
	f.runs = st.ran()
	for _, r := range st.Reviews {
		if st.reportFor(r.Packet) != nil {
			f.rounds++
		}
	}
	f.attempts = len(st.Handouts)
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
