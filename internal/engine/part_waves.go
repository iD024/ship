package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/policy"
)

// Builders only where two or more can work at once. With team.parallel
// "auto" the Lead builds a wave of one task in the checkout, and a wave of two or more goes
// to Builders; "on" always uses Builders, "off" never does. The layout is part of the
// part_builder event, so it is fixed when the part starts. In a part with both kinds, each
// Builder wave starts from a fresh copy of the checkout and is applied to it before the
// next wave.

const (
	whyOff     = "team.parallel is off"
	whyOn      = "team.parallel is on"
	whyOneTask = "one task"
)

// PartWave is one wave of a part's recorded layout: its tasks, who builds it, and why.
type PartWave struct {
	Tasks []string `json:"tasks"`
	By    string   `json:"by"` // lead | builders
	Why   string   `json:"why,omitempty"`
}

// withLayout adds the waves of tasks to a setting that is about to be recorded, and hands
// the part to the Lead when no wave needs Builders. An older version's crew that is already
// at work keeps the layout it started with.
func (h *handle) withLayout(pb PartBuilder, l PlanLayout, tasks []Task) PartBuilder {
	if c := h.st.Crew; len(tasks) == 0 || c != nil && len(c.Waves) > 0 {
		return pb
	}
	mode := h.charter.Team.ParallelMode()
	all := "" // why Builders take every wave
	if mode == "on" {
		all = whyOn
	}
	par, why := ParallelPart(l, tasks, mode, h.madeAlready)
	waves, placed := l.Waves, 0
	for _, w := range waves {
		placed += len(w)
	}
	if !par || placed != len(tasks) {
		var err error
		if waves, err = oneByOne(tasks); err != nil {
			return pb
		}
	}
	if pb.Who == byBuilders {
		switch {
		case mode == "off":
			pb = PartBuilder{Who: byLead, Why: whyOff}
		case all == "" && !slices.ContainsFunc(waves, func(w []string) bool { return len(w) > 1 }):
			pb = PartBuilder{Who: byLead, Why: "one task at a time" + prefixed(": ", why)}
		}
	}
	for _, w := range waves {
		pw := PartWave{Tasks: w, By: pb.Who, Why: pb.Why}
		switch {
		case pb.Who == byLead:
		case all != "":
			pw.Why = all
		case len(w) > 1:
			pw.Why = fmt.Sprintf("%d tasks at once", len(w))
		default:
			pw.By, pw.Why = byLead, whyOneTask
		}
		pb.Waves = append(pb.Waves, pw)
	}
	return pb
}

// madeAlready reports whether a consumed name is there before the part starts: a finished
// part of this run made it, or the repository has the file ("src/a.js" or "src/a.js:sum").
func (h *handle) madeAlready(name string) bool {
	for _, p := range h.e.specViewOf(h.st.Project, h.st.Spec).parts {
		if p.run() == h.st.run() && p.Item != h.st.Item && (finished(p) || p.Status == StReadyForReview) &&
			slices.ContainsFunc(p.Tasks, func(t Task) bool { return slices.Contains(t.Produces, name) }) {
			return true
		}
	}
	files, err := repoFiles(context.Background(), h.st.Root)
	return err == nil && inRepo(files, name)
}

func inRepo(files []string, name string) bool {
	f, _, _ := strings.Cut(name, ":")
	return slices.Contains(files, f) || strings.HasSuffix(f, "/") && slices.ContainsFunc(files, func(x string) bool { return strings.HasPrefix(x, f) })
}

// oneAtATime names, for the owner, each part whose tasks are built one after another and
// why. It lays the plan out by the rule the part itself will use.
func oneAtATime(s *State) []string {
	c, _, err := policy.Load(s.Root)
	if err != nil {
		return nil
	}
	files, _ := repoFiles(context.Background(), s.Root) // none in a folder without git
	made := map[string]bool{}
	var out []string
	for _, p := range s.SpecPlan.Parts {
		tasks, crit := partTasks(p)
		l, norm, err := LayoutPlan(tasks, crit, files, c.Team.Builders())
		if err == nil && len(norm) > 1 {
			if why := serialWhy(l, norm, c, func(n string) bool { return made[n] || inRepo(files, n) }); why != "" {
				out = append(out, p.ID+"'s tasks are built one after another: "+why)
			}
		}
		for _, t := range tasks {
			for _, n := range t.Produces {
				made[n] = true
			}
		}
	}
	return out
}

// serialWhy says in plain words why a part's tasks don't run at once, or "" when they do.
func serialWhy(l PlanLayout, tasks []Task, c policy.Charter, have func(string) bool) string {
	par, why := ParallelPart(l, tasks, c.Team.ParallelMode(), have)
	switch {
	case c.SpecRunner() == "lead" || c.Team.ParallelMode() == "off":
		return "the project's charter has one agent build everything"
	case c.Team.ParallelMode() == "on":
		return ""
	case len(l.LeadFirst) > 0:
		return strings.Join(l.LeadFirst, ", ") + " changes the list of packages, which only the main agent may do"
	case par:
		return ""
	case !slices.ContainsFunc(l.Waves, func(w []string) bool { return len(w) > 1 }):
		var ws []string
		for _, t := range tasks {
			w := l.Why[t.ID]
			if rest, ok := strings.CutPrefix(w, "after "); ok {
				w = "needs " + rest + " first"
			}
			if w != "" {
				ws = append(ws, t.ID+" "+w)
			}
		}
		return strings.Join(ws[:min(len(ws), 3)], "; ")
	case l.Files < CrewMinFiles:
		return fmt.Sprintf("they write only %d files, too few to gain from a second agent", l.Files)
	}
	return why
}

func prefixed(pre, s string) string {
	if s == "" {
		return ""
	}
	return pre + s
}

// oneByOne is one task per wave in plan order, dependencies first.
func oneByOne(tasks []Task) ([][]string, error) {
	var out [][]string
	done := map[string]bool{}
	for len(done) < len(tasks) {
		before := len(done)
		for _, t := range tasks {
			if !done[t.ID] && !slices.ContainsFunc(t.DependsOn, func(d string) bool { return !done[d] }) {
				done[t.ID] = true
				out = append(out, []string{t.ID})
				break
			}
		}
		if len(done) == before {
			return nil, fmt.Errorf("the part's tasks depend on each other in a cycle")
		}
	}
	return out, nil
}

// covers reports whether the layout is about exactly these tasks.
func (b *PartBuilder) covers(tasks []Task) bool {
	n := 0
	for _, w := range b.Waves {
		for _, id := range w.Tasks {
			if !slices.ContainsFunc(tasks, func(t Task) bool { return t.ID == id }) {
				return false
			}
			n++
		}
	}
	return n == len(tasks)
}

// taskWaves is the recorded layout as lists of task ids.
func (b *PartBuilder) taskWaves() [][]string {
	var out [][]string
	for _, w := range b.Waves {
		out = append(out, w.Tasks)
	}
	return out
}

// mixed reports whether the part has waves of both kinds.
func (s *State) mixed() bool {
	return s.PartBuilder != nil && s.PartBuilder.Who == byBuilders &&
		slices.ContainsFunc(s.PartBuilder.Waves, func(w PartWave) bool { return w.By == byLead })
}

// turn is the first wave of a mixed part that isn't in the checkout yet (from 1) and who
// builds it; 0 when all are.
func (s *State) turn() (int, string) {
	for i, w := range s.PartBuilder.Waves {
		if w.By == byLead {
			if slices.ContainsFunc(w.Tasks, func(id string) bool { return !s.Issued["done:"+id] }) {
				return i + 1, byLead
			}
			continue
		}
		c := s.Crew
		if c == nil || c.Wave(i+1) == nil || c.Wave(i+1).Integrated == nil ||
			c.Waves[len(c.Waves)-1].N == i+1 && (c.Apply == nil || !c.Apply.Applied) {
			return i + 1, byBuilders
		}
	}
	return 0, ""
}

// leadTask reports whether the Lead builds task id of a mixed part.
func (s *State) leadTask(id string) bool {
	return s.mixed() && slices.ContainsFunc(s.PartBuilder.Waves, func(w PartWave) bool {
		return w.By == byLead && slices.Contains(w.Tasks, id)
	})
}

// builtBy says who builds the part, for the status and the handoff.
func (s *State) builtBy() string {
	if s.leadBuilds() {
		return "the Lead (" + s.PartBuilder.Why + ")"
	}
	if !s.mixed() {
		return ""
	}
	var lead, crew []string
	for i, w := range s.PartBuilder.Waves {
		if w.By == byLead {
			lead = append(lead, itoaInt(i+1))
		} else {
			crew = append(crew, itoaInt(i+1))
		}
	}
	return fmt.Sprintf("Builders in wave %s (two or more tasks at once), the Lead in wave %s", strings.Join(crew, ", "), strings.Join(lead, ", "))
}

// builderAttempts are the attempts a Builder was started for; the others are the packets of
// tasks handed to the Lead.
func (c *Crew) builderAttempts() []*TaskAttempt {
	if c == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(c.Attempts), func(a *TaskAttempt) bool { return a.Wave == 0 })
}

// inCheckout are the tasks whose merged Builder work is in the checkout: every integrated
// wave, less those whose work is held on the crew's branch.
func (c *Crew) inCheckout() map[string]bool {
	out := integratedTasks(c)
	if c == nil || c.Apply == nil || c.Apply.Applied {
		return out
	}
	for i := len(c.Waves) - 1; i >= 0; i-- {
		for _, id := range c.Waves[i].Tasks {
			delete(out, id)
		}
		if c.Waves[i].Fresh {
			break
		}
	}
	return out
}

// waveLines says for each wave of a part who built it and why (`ship stats --spec`).
func waveLines(s *State) []string {
	var out []string
	add := func(n int, tasks []string, who, why string) {
		out = append(out, fmt.Sprintf("wave %d: %s %s", n, strings.Join(tasks, ", "), who)+prefixed(" (", why)+strings.Repeat(")", min(1, len(why))))
	}
	c := s.Crew
	if c == nil {
		c = &Crew{}
	}
	pb := s.PartBuilder
	if pb == nil || len(pb.Waves) == 0 { // a log of 0.3.9 or older
		for _, w := range c.Waves {
			if w.Integrated == nil && c.Solo != "" {
				add(w.N, w.Tasks, "started by Builders, finished by the Lead", c.Solo)
				continue
			}
			add(w.N, w.Tasks, "by Builders", "")
		}
		return out
	}
	for i, w := range pb.Waves {
		cw := c.Wave(i + 1)
		switch {
		case cw != nil && cw.Integrated == nil && s.leadBuilds():
			add(i+1, w.Tasks, "started by Builders, finished by the Lead", pb.Why)
		case cw != nil:
			add(i+1, w.Tasks, "by Builders", w.Why)
		case w.By == byLead:
			add(i+1, w.Tasks, "by the Lead", w.Why)
		case s.leadBuilds():
			add(i+1, w.Tasks, "by the Lead", pb.Why)
		default:
			add(i+1, w.Tasks, "by Builders", w.Why)
		}
	}
	return out
}

// partLayout lays the recorded tasks out for a setting that isn't recorded yet.
func (h *handle) partLayout(ctx context.Context) PartBuilder {
	pb := h.whoBuilds()
	l, err := h.crewLayout(ctx)
	if err != nil {
		l = PlanLayout{} // one task per wave
	}
	return h.withLayout(pb, l, h.st.Tasks)
}
