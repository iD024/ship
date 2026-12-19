package engine

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/snapshot"
	"github.com/iD024/ship/internal/spec"
)

// M3: a task plan. The Lead sends tasks with the criteria (ship_record kind=criteria) or
// alone (kind=plan). The engine validates them and lays them out in waves; Builders
// (Day 4 onward) take one task each. Tasks ride on the existing "plan" event, beside
// steps derived from them, so a 0.2.x binary replaying the log sees an ordinary plan.

// MaxTasks is the most tasks one item may plan. A bigger plan goes through Design and is
// split into items.
const MaxTasks = 6

// DefaultMaxBuilders is how many Builders may work at once unless the charter says more.
const DefaultMaxBuilders = 2

// CrewMinFiles is the smallest union of write sets that qualifies for a crew.
const CrewMinFiles = 4

// Task is one unit of work a Builder can do in its own worktree.
type Task struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Criteria  []string `json:"criteria,omitempty"`
	Writes    []string `json:"writes"`
	DependsOn []string `json:"depends_on,omitempty"`
	// Consumes and Produces name what the task needs from earlier tasks and leaves for
	// later ones; Design lists design-doc ranges to read (0.3.5).
	Consumes []string `json:"consumes,omitempty"`
	Produces []string `json:"produces,omitempty"`
	Design   []string `json:"design,omitempty"`
	// Serial: the task's checks need a fixed port or another shared resource, so it
	// never shares a wave.
	Serial bool `json:"serial,omitempty"`
	// LeadFirst is set by the engine: the task changes a dependency manifest, which
	// Builders can't install, so the Lead does it solo before wave 1.
	LeadFirst bool `json:"lead_first,omitempty"`
	// Pre are commands the engine runs in the task's worktree before its Builder starts (0.3.6).
	Pre []spec.SetupCmd `json:"pre,omitempty"`
}

// PlanLayout is how a valid plan runs.
type PlanLayout struct {
	LeadFirst   []string          // tasks the Lead does solo before wave 1
	Waves       [][]string        // task ids per wave, in order
	Why         map[string]string // task -> why it isn't in an earlier wave
	Integration []string          // criteria no task owns, proven at integration and finish
	Files       int               // files in the union of the crew tasks' write sets
	MaxBuilders int
}

var reTaskID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,15}$`)

// reManifest matches dependency manifests and lockfiles by base name.
var reManifest = regexp.MustCompile(`^(package\.json|package-lock\.json|npm-shrinkwrap\.json|yarn\.lock|pnpm-lock\.yaml|bun\.lockb?|go\.mod|go\.sum|pyproject\.toml|poetry\.lock|uv\.lock|Pipfile|Pipfile\.lock|requirements[^/]*\.txt|Cargo\.toml|Cargo\.lock|Gemfile|Gemfile\.lock|composer\.json|composer\.lock)$`)

func isManifest(p string) bool { return reManifest.MatchString(path.Base(p)) }

func isGlob(p string) bool { return strings.ContainsAny(p, "*?") }

// cleanWrite normalizes one write-set entry, or says why it can't be used.
func cleanWrite(w string) (string, error) {
	w = strings.TrimSpace(strings.ReplaceAll(w, "\\", "/"))
	dir := strings.HasSuffix(w, "/")
	if w == "" {
		return "", fmt.Errorf("an empty path")
	}
	if strings.HasPrefix(w, "/") || strings.HasPrefix(w, "~") || (len(w) > 1 && w[1] == ':') {
		return "", fmt.Errorf("%q: write sets are repository-relative paths inside the repository", w)
	}
	if strings.ContainsAny(w, "[]{}") {
		return "", fmt.Errorf("%q: write sets use *, ? and ** only", w)
	}
	for _, seg := range strings.Split(strings.Trim(w, "/"), "/") {
		if seg == ".." {
			return "", fmt.Errorf("%q: write sets are repository-relative paths inside the repository (no ..)", w)
		}
	}
	w = path.Clean(w)
	if w == "." {
		return "", fmt.Errorf("the whole repository: name the files or directories the task changes")
	}
	if dir {
		w += "/**"
	}
	for _, p := range []string{".ship", ".git"} {
		if w == p || strings.HasPrefix(w, p+"/") {
			return "", fmt.Errorf("%q: %s/ is never a task's to write", w, p)
		}
	}
	return w, nil
}

// globPrefix is the literal part of a pattern before its first wildcard.
func globPrefix(p string) string {
	if i := strings.IndexAny(p, "*?"); i >= 0 {
		return p[:i]
	}
	return p
}

// writeOverlap returns a description of what two write sets share, or "". Two patterns
// overlap if an existing path matches both, or if a path either could create could
// match the other: checked exactly for a literal against a glob, and conservatively on
// literal prefixes for two globs.
func writeOverlap(a, b, files []string) string {
	for _, p := range a {
		for _, q := range b {
			switch {
			case !isGlob(p) && !isGlob(q):
				if p == q {
					return p
				}
			case isGlob(p) && !isGlob(q):
				if policy.MatchGlob(p, q) {
					return q
				}
			case !isGlob(p) && isGlob(q):
				if policy.MatchGlob(q, p) {
					return p
				}
			default:
				for _, f := range files {
					if policy.MatchGlob(p, f) && policy.MatchGlob(q, f) {
						return f
					}
				}
				pp, qp := globPrefix(p), globPrefix(q)
				if strings.HasPrefix(pp, qp) || strings.HasPrefix(qp, pp) {
					return p + " and " + q
				}
			}
		}
	}
	return ""
}

// LayoutPlan validates tasks against the item's criteria and the repository's files
// (repository-relative, slash-separated) and lays them out in waves of at most
// maxBuilders. It returns the tasks normalized (write sets cleaned, LeadFirst set).
func LayoutPlan(tasks []Task, criteria []Criterion, files []string, maxBuilders int) (PlanLayout, []Task, error) {
	if maxBuilders < 1 {
		maxBuilders = DefaultMaxBuilders
	}
	l := PlanLayout{Why: map[string]string{}, MaxBuilders: maxBuilders}
	if len(tasks) == 0 {
		return l, nil, fmt.Errorf("tasks: give a list of {id, title, criteria, writes, depends_on}")
	}
	if len(tasks) > MaxTasks {
		return l, nil, fmt.Errorf("%d tasks: at most %d tasks per item. Plan the larger change in Design mode and split it into items", len(tasks), MaxTasks)
	}
	known := map[string]bool{}
	for _, c := range criteria {
		known[c.ID] = true
	}
	norm := make([]Task, len(tasks))
	byID := map[string]int{}
	owner := map[string]string{}
	for i, t := range tasks {
		t.ID, t.Title = strings.TrimSpace(t.ID), strings.TrimSpace(t.Title)
		if !reTaskID.MatchString(t.ID) {
			return l, nil, fmt.Errorf("task id %q: use short ids like t1", t.ID)
		}
		if _, dup := byID[t.ID]; dup {
			return l, nil, fmt.Errorf("task id %q is used twice", t.ID)
		}
		byID[t.ID] = i
		if t.Title == "" {
			return l, nil, fmt.Errorf("task %s needs a title", t.ID)
		}
		if len(t.Writes) == 0 {
			return l, nil, fmt.Errorf("task %s needs writes: the files or globs it may change", t.ID)
		}
		var ws []string
		for _, w := range t.Writes {
			c, err := cleanWrite(w)
			if err != nil {
				return l, nil, fmt.Errorf("task %s writes %v", t.ID, err)
			}
			if !slices.Contains(ws, c) {
				ws = append(ws, c)
			}
		}
		t.Writes = ws
		t.LeadFirst = false
		for _, w := range ws {
			if !isGlob(w) && isManifest(w) {
				t.LeadFirst = true
			}
			if isGlob(w) {
				for _, f := range files {
					if isManifest(f) && policy.MatchGlob(w, f) {
						t.LeadFirst = true
					}
				}
			}
		}
		for _, c := range t.Criteria {
			if !known[c] {
				return l, nil, fmt.Errorf("task %s: unknown criterion %q (record it in criteria first)", t.ID, c)
			}
			if o, ok := owner[c]; ok && o != t.ID {
				return l, nil, fmt.Errorf("criterion %s belongs to both %s and %s: each criterion belongs to at most one task", c, o, t.ID)
			}
			owner[c] = t.ID
		}
		if len(t.Criteria) == 0 && !t.LeadFirst {
			return l, nil, fmt.Errorf("task %s needs criteria: the criterion ids its Builder proves (a task without its own check can't be proven alone)", t.ID)
		}
		norm[i] = t
	}
	for _, t := range norm {
		for _, d := range t.DependsOn {
			if d == t.ID {
				return l, nil, fmt.Errorf("task %s depends on itself", t.ID)
			}
			if _, ok := byID[d]; !ok {
				return l, nil, fmt.Errorf("task %s depends on unknown task %q", t.ID, d)
			}
		}
	}
	if cyc := findCycle(norm, byID); cyc != nil {
		return l, nil, fmt.Errorf("tasks depend on each other in a cycle: %s", strings.Join(cyc, " → "))
	}
	for _, c := range criteria {
		if _, ok := owner[c.ID]; !ok {
			l.Integration = append(l.Integration, c.ID)
		}
	}

	// Waves: topological layers, split greedily by overlap, serial tasks and the cap.
	placed := map[string]int{} // task -> wave index (-1 = lead-first)
	var pending []int
	union := map[string]bool{}
	for i, t := range norm {
		if t.LeadFirst {
			l.LeadFirst = append(l.LeadFirst, t.ID)
			placed[t.ID] = -1
			continue
		}
		pending = append(pending, i)
		for _, w := range t.Writes {
			if !isGlob(w) {
				union[w] = true
				continue
			}
			for _, f := range files {
				if policy.MatchGlob(w, f) {
					union[f] = true
				}
			}
		}
	}
	l.Files = len(union)
	for len(pending) > 0 {
		w := len(l.Waves)
		var wave []int
		var rest []int
		for _, i := range pending {
			t := norm[i]
			why := ""
			var waiting []string
			for _, d := range t.DependsOn {
				if _, ok := placed[d]; !ok {
					waiting = append(waiting, d)
				}
			}
			switch {
			case len(waiting) > 0:
				why = "after " + strings.Join(waiting, ", ")
			case len(wave) >= maxBuilders:
				why = fmt.Sprintf("at most %d Builders at once", maxBuilders)
			case t.Serial && len(wave) > 0:
				why = "serial: runs alone"
			}
			for _, j := range wave {
				if why != "" {
					break
				}
				o := norm[j]
				if o.Serial {
					why = o.ID + " is serial and runs alone"
				} else if s := writeOverlap(t.Writes, o.Writes, files); s != "" {
					why = "shares " + s + " with " + o.ID
				}
			}
			if why != "" {
				if _, seen := l.Why[t.ID]; !seen {
					l.Why[t.ID] = why
				}
				rest = append(rest, i)
				continue
			}
			wave = append(wave, i)
		}
		if len(wave) == 0 { // unreachable after cycle detection; never loop forever
			return l, nil, fmt.Errorf("tasks can't be ordered")
		}
		var ids []string
		for _, i := range wave {
			placed[norm[i].ID] = w
			ids = append(ids, norm[i].ID)
		}
		l.Waves = append(l.Waves, ids)
		pending = rest
	}
	return l, norm, nil
}

func findCycle(ts []Task, byID map[string]int) []string {
	const (
		white = iota
		grey
		black
	)
	color := make([]int, len(ts))
	var stack []string
	var cyc []string
	var visit func(i int) bool
	visit = func(i int) bool {
		color[i] = grey
		stack = append(stack, ts[i].ID)
		for _, d := range ts[i].DependsOn {
			j := byID[d]
			if color[j] == grey {
				k := slices.Index(stack, d)
				cyc = append(append([]string{}, stack[k:]...), d)
				return true
			}
			if color[j] == white && visit(j) {
				return true
			}
		}
		stack = stack[:len(stack)-1]
		color[i] = black
		return false
	}
	for i := range ts {
		if color[i] == white && visit(i) {
			return cyc
		}
	}
	return nil
}

// Qualify reports whether a plan runs as a crew, or why it doesn't. parallel is the
// charter's team.parallel ("auto" or "off"); roleInstalled says whether the ship-builder
// role is installed for this repository.
func Qualify(l PlanLayout, parallel string, roleInstalled bool) (bool, string) {
	switch {
	case parallel == "off":
		return false, "team.parallel is off"
	case !roleInstalled:
		return false, "the Builder role isn't installed for this repository"
	}
	two := false
	for _, w := range l.Waves {
		if len(w) >= 2 {
			two = true
		}
	}
	if !two {
		return false, "no wave has two tasks"
	}
	if l.Files < CrewMinFiles {
		return false, fmt.Sprintf("the tasks write %d files; a crew needs %d or more", l.Files, CrewMinFiles)
	}
	return true, ""
}

// ParallelPart decides how a spec part's Builders run (0.3.6, conductor mode). "on" forces
// the layout's waves, "off" is one task at a time. "auto" runs a wave in parallel only
// when some wave has two or more tasks (their write sets already don't overlap), every
// interface the tasks consume is produced by a task of the part, and the part writes at
// least CrewMinFiles files. The reason shows in the plan summary.
func ParallelPart(l PlanLayout, tasks []Task, mode string) (bool, string) {
	switch mode {
	case "off":
		return false, "team.parallel is off"
	case "on":
		return true, ""
	}
	two := slices.ContainsFunc(l.Waves, func(w []string) bool { return len(w) >= 2 })
	if !two {
		return false, "no wave has two tasks"
	}
	owned := map[string]bool{}
	for _, t := range tasks {
		for _, n := range t.Produces {
			owned[n] = true
		}
	}
	for _, t := range tasks {
		for _, n := range t.Consumes {
			if !owned[n] {
				return false, fmt.Sprintf("%s consumes %s, which no task of the part produces", t.ID, n)
			}
		}
	}
	if l.Files < CrewMinFiles {
		return false, fmt.Sprintf("the part writes %d files; parallel needs %d or more", l.Files, CrewMinFiles)
	}
	return true, ""
}

// renderLayout describes the plan for the Lead: the waves, why each later task waits,
// the integration criteria and the crew line.
func renderLayout(l PlanLayout, tasks []Task, crew bool, why string) string {
	var b strings.Builder
	title := map[string]string{}
	for _, t := range tasks {
		title[t.ID] = t.Title
	}
	fmt.Fprintf(&b, "Plan: %d task(s)", len(tasks))
	if len(l.Waves) > 0 {
		fmt.Fprintf(&b, " in %d wave(s)", len(l.Waves))
	}
	b.WriteString(".\n")
	if len(l.LeadFirst) > 0 {
		fmt.Fprintf(&b, "- Lead first: %s (changes a dependency manifest; Builders can't install)\n", strings.Join(l.LeadFirst, ", "))
	}
	for i, w := range l.Waves {
		var parts []string
		for _, id := range w {
			s := id + " " + title[id]
			if r := l.Why[id]; r != "" {
				s += " (" + r + ")"
			}
			parts = append(parts, s)
		}
		fmt.Fprintf(&b, "- Wave %d: %s\n", i+1, strings.Join(parts, "; "))
	}
	if len(l.Integration) > 0 {
		ids := append([]string{}, l.Integration...)
		sort.Strings(ids)
		fmt.Fprintf(&b, "- Integration criteria, owned by no task: %s. Record their RED in your checkout before wave 1.\n", strings.Join(ids, ", "))
	}
	if crew {
		b.WriteString("Crew: available.")
	} else {
		b.WriteString("Crew: unavailable (" + why + "). Build the tasks yourself, in the order above.")
	}
	return b.String()
}

// planResult is a validated plan ready to record.
type planResult struct {
	tasks  []Task
	layout PlanLayout
	text   string
	crew   bool   // the plan runs as a crew
	why    string // why it doesn't, when crew is false
}

// mergeCriteria returns the criteria as they will stand after upserting more by id.
func mergeCriteria(cur, more []Criterion) []Criterion {
	out := append([]Criterion{}, cur...)
	for _, c := range more {
		found := false
		for i := range out {
			if out[i].ID == c.ID {
				out[i], found = c, true
			}
		}
		if !found {
			out = append(out, c)
		}
	}
	return out
}

// builderRolePath is where `ship connect antigravity --project` installs the Builder.
func builderRolePath(root string) string {
	return filepath.Join(root, ".agents", "agents", "ship-builder.md")
}

// liteRolePath is where the same install puts the small-task Builder (0.3.6).
func liteRolePath(root string) string {
	return filepath.Join(root, ".agents", "agents", "ship-builder-lite.md")
}

// repoFiles lists the repository's tracked and untracked (not ignored) files.
func repoFiles(ctx context.Context, root string) ([]string, error) {
	out, err := snapshot.Git(ctx, root, nil, "ls-files", "-z", "-c", "-o", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("listing files for the plan: %v", err)
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

// layoutTasks validates tasks for this item and renders the layout for the Lead.
func (h *handle) layoutTasks(ctx context.Context, tasks []Task, criteria []Criterion) (*planResult, error) {
	if h.st.Mode != "build" && h.st.Mode != "debug" {
		return nil, fmt.Errorf("tasks belong to build and debug items, not %s", h.st.Mode)
	}
	files, err := repoFiles(ctx, h.st.Root)
	if err != nil {
		return nil, err
	}
	// Until the owner approves a changed charter, the approved team limits apply.
	team := h.charter.Team
	if h.policyPending {
		if b := itemBaseline(ctx, h.st); b != nil {
			team = b.Team
		}
	}
	l, norm, err := LayoutPlan(tasks, criteria, files, team.Builders())
	if err != nil {
		return nil, err
	}
	_, statErr := os.Stat(builderRolePath(h.st.Root))
	parallel := "auto"
	if team.Off() || h.charter.Team.Off() {
		parallel = "off"
	}
	crew, why := Qualify(l, parallel, statErr == nil)
	text := renderLayout(l, norm, crew, why)
	if h.st.SpecRole == "part" && crew {
		if par, why := ParallelPart(l, norm, h.charter.Team.ParallelMode()); par {
			text += "\nBuilders: in parallel where the waves allow."
		} else {
			text += "\nBuilders: one task at a time (" + why + ")."
		}
	}
	return &planResult{tasks: norm, layout: l, text: text, crew: crew, why: why}, nil
}

// recordTasks appends the plan event: the tasks, and one step per task for readers
// that know only steps.
func (h *handle) recordTasks(p *planResult) error {
	steps := make([]Step, len(p.tasks))
	for i, t := range p.tasks {
		steps[i] = Step{ID: t.ID, Title: t.Title, Status: "todo"}
	}
	return h.append("plan", "", map[string]any{"steps": steps, "tasks": p.tasks, "crew": p.crew, "crew_why": p.why})
}

// reviewOffLine tells a Build or Debug Lead that the independent Reviewer is off, so it
// neither requests a review nor reports the result as VERIFIED.
func reviewOffLine(mode string, c policy.Charter) string {
	if (mode != "build" && mode != "debug") || c.ReviewOn() {
		return ""
	}
	return "Review: off for standard-risk work (charter \"review\": \"off\"). Don't call ship_review_request; ship_finish ends CHECKED, NOT REVIEWED. Sensitive work still needs a review."
}

// crewLine is the briefing's crew line for Build and Debug items: whether a plan with
// independent tasks can run as a crew here, and what it costs.
func crewLine(root, mode string, c policy.Charter) string {
	if mode != "build" && mode != "debug" {
		return ""
	}
	if c.Team.Off() {
		return "Crew: off (team.parallel is off); build tasks yourself."
	}
	if _, err := os.Stat(builderRolePath(root)); err != nil {
		// Only an opted-in repository that lacks the Builder (wired by 0.2.x) hears about
		// it; elsewhere the line would cost every start for nothing.
		if _, rerr := os.Stat(filepath.Join(root, ".agents", "agents", "ship-reviewer.md")); rerr != nil {
			return ""
		}
		return "Crew: unavailable (the Builder role isn't installed; the user runs `ship connect antigravity --project " + root + "`)."
	}
	return fmt.Sprintf("Crew: available for 2+ independent tasks writing %d+ files (up to %d Builders at once, each a separate model run).", CrewMinFiles, c.Team.Builders())
}
