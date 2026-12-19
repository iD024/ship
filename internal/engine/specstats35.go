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
	for _, p := range v.planned.SpecPlan.Parts {
		st := v.parts[p.ID]
		if st == nil {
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
	}
	fmt.Fprintf(&b, "%-6s %-26s %-12s %5d %8d %6d %8.1f\n", "total", "", "", runs, starts, added, mins)
	return b.String(), nil
}
