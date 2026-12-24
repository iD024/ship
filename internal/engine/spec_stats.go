package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/iD024/ship/internal/host"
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
	win := []partWindow{}
	from, to := v.planned.Created, v.planned.Updated
	if q := v.planned.Quota; len(q) > 0 {
		fmt.Fprintf(&b, "Quota at intake: %s\n", quotaSpan(q))
	}
	for _, p := range v.planned.SpecPlan.Parts {
		st := v.parts[p.ID]
		if st == nil || st.run() != run {
			fmt.Fprintf(&b, "%-6s not started\n", p.ID)
			continue
		}
		n := len(st.Crew.builderAttempts())
		add := "?"
		if f, err := e.itemFigures(st.Item); err == nil && f.added >= 0 {
			add = fmt.Sprint(f.added)
			added += f.added
		}
		win = append(win, partWindow{p.ID, st.Created, st.Updated})
		if st.Created.Before(from) {
			from = st.Created
		}
		if st.Updated.After(to) {
			to = st.Updated
		}
		m := st.Updated.Sub(st.Created).Minutes()
		ran := len(st.allRan())
		runs += ran
		starts += n
		mins += m
		fmt.Fprintf(&b, "%-6s %-26s %-12s %5d %8d %6s %8.1f\n", p.ID, st.Item, st.Status, ran, n, add, m)
		f := figuresOf(st)
		tot.add(f)
		fmt.Fprintf(&b, "       %s\n", f.line())
		for _, l := range waveLines(st) { // 0.3.10
			fmt.Fprintf(&b, "       %s\n", l)
		}
	}
	fmt.Fprintf(&b, "%-6s %-26s %-12s %5d %8d %6d %8.1f\n", "total", "", "", runs, starts, added, mins)
	fmt.Fprintf(&b, "Run total: %s\n", tot.line())
	b.WriteString(firstPassLines(v.firstPasses(v.planned.SpecPlan, run)))
	b.WriteString(e.tokenSection(root, from, to, win))
	return b.String(), nil
}

// partWindow is the span one part's item was open.
type partWindow struct {
	id           string
	start, close time.Time
}

// tokenSection is the owner-only token report from Antigravity's conversation files.
// It prints nothing when no conversation of the workspace is found; "Tokens: unknown"
// when conversations were found but no row decoded. CLI only: no MCP tool calls SpecStats.
func (e *Engine) tokenSection(root string, from, to time.Time, win []partWindow) string {
	convs, _ := e.hostConversations(root, from, to)
	var lead, builders, rest host.Usage
	var nLead, nBuild, nRest int
	perPart := map[string]*host.Usage{}
	perCount := map[string]int{}
	for _, c := range convs {
		if c.Parent == "" {
			lead.Add(c.Usage)
			nLead++
			continue
		}
		builders.Add(c.Usage)
		nBuild++
		// The conversation's title names its part ("SHIP Builder P5 T2"); failing that,
		// the part opened last before it started (part windows end together, so the
		// start is the reliable edge).
		id := ""
		for _, f := range strings.Fields(c.Title) {
			for _, w := range win {
				if f == w.id {
					id = w.id
				}
			}
		}
		if id == "" {
			var best time.Time
			for _, w := range win {
				if !c.Created.Before(w.start) && !c.Created.After(w.close) && (id == "" || w.start.After(best)) {
					id, best = w.id, w.start
				}
			}
		}
		placed := id != ""
		if placed {
			if perPart[id] == nil {
				perPart[id] = &host.Usage{}
			}
			perPart[id].Add(c.Usage)
			perCount[id]++
		}
		if !placed {
			rest.Add(c.Usage)
			nRest++
		}
	}
	if len(convs) == 0 {
		return ""
	}
	if lead.Rows+builders.Rows == 0 {
		return "Tokens: unknown\n"
	}
	var b strings.Builder
	b.WriteString("Tokens (Antigravity, read from its conversation files)\n")
	fmt.Fprintf(&b, "  Lead:    %d conversations; %s\n", nLead, tokenLine(lead))
	fmt.Fprintf(&b, "  Builder: %d conversations; %s\n", nBuild, tokenLine(builders))
	for _, w := range win {
		if u := perPart[w.id]; u != nil {
			fmt.Fprintf(&b, "  %-6s %d Builder conversations; %s\n", w.id, perCount[w.id], tokenLine(*u))
		}
	}
	if nRest > 0 {
		fmt.Fprintf(&b, "  not in a part's window: %d Builder conversations; %s\n", nRest, tokenLine(rest))
	}
	return b.String()
}

func tokenLine(u host.Usage) string {
	return fmt.Sprintf("input %d, output %d, cache-read %d, thinking %d", u.Input, u.Output, u.CacheRead, u.Thinking)
}

// partFigures are the per-part counts `ship stats --spec` adds, all from the event log.
type partFigures struct {
	quota                            []QuotaReading
	builders                         map[string]int // Builder starts by agent
	fix, takeovers, leadBuilt, setup int
	ownerSolo                        int            // parts the owner switched to solo
	refused                          map[string]int // refused Builder reports by reason
}

func figuresOf(st *State) partFigures {
	f := partFigures{quota: st.Quota, builders: map[string]int{}, refused: map[string]int{}, takeovers: len(st.Takeovers), leadBuilt: st.Did + afterAsk(st.Takeovers), ownerSolo: countReason(st.Takeovers, reasonOwnerSolo), setup: len(st.SetupRuns)}
	if pb := st.PartBuilder; f.ownerSolo == 0 && (pb != nil && pb.byOwner() || pb == nil && st.Crew != nil && st.Crew.Solo != "") {
		f.ownerSolo = 1 // this part only
	}
	if st.Crew != nil {
		for _, a := range st.Crew.builderAttempts() {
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
	f.ownerSolo += o.ownerSolo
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
	s := fmt.Sprintf("%s; builders %s; fix steps %d; takeovers %d; lead-built %d; setup %d; refused %s", q, countList(f.builders), f.fix, f.takeovers, f.leadBuilt, f.setup, countList(f.refused))
	if f.ownerSolo > 0 {
		s += "; owner switched to solo"
	}
	return s
}

func countReason(ts []Takeover, reason string) int {
	n := 0
	for _, t := range ts {
		if t.Reason == reason {
			n++
		}
	}
	return n
}

// afterAsk counts the hand edits recorded after a failed part finish.
func afterAsk(ts []Takeover) int {
	n := 0
	for _, t := range ts {
		if t.Reason == "after_ask" {
			n++
		}
	}
	return n
}
