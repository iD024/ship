package engine

import (
	"context"
	"fmt"
	"strings"
)

// SpecStats is `ship stats --spec PATH`: per part of the planned spec, in plan order,
// the item, status, commands run, Builder starts, lines added and minutes, then totals.
func (e *Engine) SpecStats(ctx context.Context, project, path string) (string, error) {
	root, pid, _, err := e.ensureProject(ctx, project, false)
	if err != nil {
		return "", err
	}
	rel, _, err := resolveSpecFile(root, path)
	if err != nil {
		return "", err
	}
	v := e.specViewOf(pid, rel)
	if v.planned == nil {
		return "", fmt.Errorf("%s has no finished plan yet; there are no parts to report", rel)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Spec %s\n%-6s %-26s %-12s %5s %8s %6s %8s\n", rel, "part", "item", "status", "runs", "builders", "added", "minutes")
	var runs, starts, added int
	var mins float64
	var tot partFigures
	run := v.planned.run()
	if q := v.planned.Quota; len(q) > 0 {
		fmt.Fprintf(&b, "Quota at intake: %s\n", quotaSpan(q))
	}
	for _, p := range v.planned.SpecPlan.Parts {
		st := v.parts[p.ID]
		if st == nil || st.run() != run {
			fmt.Fprintf(&b, "%-6s not started\n", p.ID)
			continue
		}
		n := 0
		if st.Crew != nil {
			n = len(st.Crew.Attempts)
		}
		add := "?"
		if f, err := e.itemFigures(st.Item); err == nil && f.added >= 0 {
			add = fmt.Sprint(f.added)
			added += f.added
		}
		m := st.Updated.Sub(st.Created).Minutes()
		runs += len(st.Runs)
		starts += n
		mins += m
		fmt.Fprintf(&b, "%-6s %-26s %-12s %5d %8d %6s %8.1f\n", p.ID, st.Item, st.Status, len(st.Runs), n, add, m)
		f := figuresOf(st)
		tot.add(f)
		fmt.Fprintf(&b, "       %s\n", f.line())
	}
	fmt.Fprintf(&b, "%-6s %-26s %-12s %5d %8d %6d %8.1f\n", "total", "", "", runs, starts, added, mins)
	fmt.Fprintf(&b, "Run total: %s\n", tot.line())
	return b.String(), nil
}

// partFigures are the per-part counts `ship stats --spec` adds, all from the event log.
type partFigures struct {
	quota                            []QuotaReading
	builders                         map[string]int // Builder starts by agent
	fix, takeovers, leadBuilt, setup int
	refused                          map[string]int // refused Builder reports by reason
}

func figuresOf(st *State) partFigures {
	f := partFigures{quota: st.Quota, builders: map[string]int{}, refused: map[string]int{}, takeovers: len(st.Takeovers), leadBuilt: st.Did + afterAsk(st.Takeovers), setup: len(st.SetupRuns)}
	if st.Crew != nil {
		for _, a := range st.Crew.Attempts {
			ag := a.Agent
			if ag == "" {
				ag = "ship-builder"
			}
			f.builders[ag]++
			if a.Reason == "fix" || a.Reason == "finish_fix" {
				f.fix++
			}
			for _, r := range a.Rejections {
				f.refused[refusalReason(r)]++
			}
		}
	}
	return f
}

// refusalReason is the first sentence of a refusal, short enough to group by.
func refusalReason(r string) string {
	r = strings.TrimSpace(r)
	if i := strings.IndexAny(r, ".:\n"); i > 0 {
		r = r[:i]
	}
	return clip(r, 60)
}

func (f *partFigures) add(o partFigures) {
	if f.builders == nil {
		f.builders, f.refused = map[string]int{}, map[string]int{}
	}
	f.quota = append(f.quota, o.quota...)
	for k, n := range o.builders {
		f.builders[k] += n
	}
	for k, n := range o.refused {
		f.refused[k] += n
	}
	f.fix += o.fix
	f.takeovers += o.takeovers
	f.leadBuilt += o.leadBuilt
	f.setup += o.setup
}

func quotaSpan(q []QuotaReading) string {
	if len(q) == 0 {
		return "not recorded"
	}
	if len(q) == 1 {
		return fmt.Sprintf("%d%%", q[0].Percent)
	}
	return fmt.Sprintf("%d%% -> %d%%", q[0].Percent, q[len(q)-1].Percent)
}

func (f partFigures) line() string {
	q := "quota not recorded"
	if len(f.quota) > 0 {
		q = "quota " + quotaSpan(f.quota)
	}
	return fmt.Sprintf("%s; builders %s; fix steps %d; takeovers %d; lead-built %d; setup %d; refused %s", q, countList(f.builders), f.fix, f.takeovers, f.leadBuilt, f.setup, countList(f.refused))
}

// afterAsk counts the hand edits recorded after a failed part finish (0.3.7).
func afterAsk(ts []Takeover) int {
	n := 0
	for _, t := range ts {
		if t.Reason == "after_ask" {
			n++
		}
	}
	return n
}
