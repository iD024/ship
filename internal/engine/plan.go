package engine

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
)

// A task plan. The Lead sends tasks with the criteria (ship_record kind=criteria) or alone
// (kind=plan). The engine checks them, and they are built one after another.

// maxTasks is the most tasks one item may plan. A bigger plan goes through Design and is
// split into items.
const maxTasks = 6

// Task is one unit of work with its own proof.
type Task struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Criteria  []string `json:"criteria,omitempty"`
	Writes    []string `json:"writes"`
	DependsOn []string `json:"depends_on,omitempty"`
	// Consumes and Produces name what the task needs from earlier tasks and leaves for
	// later ones; Design lists design-doc ranges to read.
	Consumes []string `json:"consumes,omitempty"`
	Produces []string `json:"produces,omitempty"`
	Design   []string `json:"design,omitempty"`
	// Pre are commands the engine runs before the task's files are written.
	Pre []spec.SetupCmd `json:"pre,omitempty"`
	// Run are commands the engine runs once the task's files are written, before its checks.
	Run []spec.SetupCmd `json:"run,omitempty"`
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

func cleanWrites(ws []string) ([]string, error) {
	var out []string
	for _, w := range ws {
		c, err := cleanWrite(w)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out, nil
}

// checkTasks checks a plan's tasks against the item's criteria and returns them with their
// write sets cleaned.
func checkTasks(tasks []Task, criteria []Criterion) ([]Task, error) {
	if len(tasks) == 0 {
		return nil, errors.New("tasks: give a list of {id, title, criteria, writes, depends_on}")
	}
	if len(tasks) > maxTasks {
		return nil, fmt.Errorf("%d tasks: at most %d tasks per item. Plan the larger change in Design mode and split it into items", len(tasks), maxTasks)
	}
	out := make([]Task, len(tasks))
	owner := map[string]string{}
	ids := map[string]bool{}
	for i, t := range tasks {
		t.ID, t.Title = strings.TrimSpace(t.ID), strings.TrimSpace(t.Title)
		switch {
		case !reTaskID.MatchString(t.ID):
			return nil, fmt.Errorf("task id %q: use short ids like t1", t.ID)
		case ids[t.ID]:
			return nil, fmt.Errorf("task id %q is used twice", t.ID)
		case t.Title == "":
			return nil, fmt.Errorf("task %s needs a title", t.ID)
		case len(t.Writes) == 0:
			return nil, fmt.Errorf("task %s needs writes: the files or globs it may change", t.ID)
		case len(t.Criteria) == 0 && !slices.ContainsFunc(t.Writes, isManifest) && !slices.ContainsFunc(criteria, func(c Criterion) bool { return isJourney(c.Check) }):
			return nil, fmt.Errorf("task %s needs criteria: what proves it, as a check {id, expect, check, covers}. Only in a part with a journey after it may a task do without", t.ID)
		}
		ids[t.ID] = true
		var err error
		if t.Writes, err = cleanWrites(t.Writes); err != nil {
			return nil, fmt.Errorf("task %s writes %v", t.ID, err)
		}
		for _, c := range t.Criteria {
			if !slices.ContainsFunc(criteria, func(k Criterion) bool { return k.ID == c }) {
				return nil, fmt.Errorf("task %s: unknown criterion %q (record it in criteria first)", t.ID, c)
			}
			if o, ok := owner[c]; ok && o != t.ID {
				return nil, fmt.Errorf("criterion %s belongs to both %s and %s: each criterion belongs to at most one task", c, o, t.ID)
			}
			owner[c] = t.ID
		}
		out[i] = t
	}
	for _, t := range out {
		for _, d := range t.DependsOn {
			if d == t.ID {
				return nil, fmt.Errorf("task %s depends on itself", t.ID)
			}
			if !ids[d] {
				return nil, fmt.Errorf("task %s depends on unknown task %q", t.ID, d)
			}
		}
	}
	_, err := inOrder(out)
	return out, err
}

// checkPlan is checkTasks for this item.
func (h *handle) checkPlan(tasks []Task, criteria []Criterion) ([]Task, error) {
	if h.st.Mode != "build" && h.st.Mode != "debug" {
		return nil, fmt.Errorf("tasks belong to build and debug items, not %s", h.st.Mode)
	}
	return checkTasks(tasks, criteria)
}

// planText lists the tasks for the Lead, in the order it builds them.
func planText(tasks []Task, criteria []Criterion) string {
	order, _ := inOrder(tasks) // checked before
	var b strings.Builder
	fmt.Fprintf(&b, "Plan: %d task(s). Build them yourself, in this order:", len(tasks))
	for i, id := range order {
		t := tasks[slices.IndexFunc(tasks, func(t Task) bool { return t.ID == id })]
		fmt.Fprintf(&b, "\n%d. %s %s", i+1, id, t.Title)
		if len(t.DependsOn) > 0 {
			b.WriteString(" (after " + strings.Join(t.DependsOn, ", ") + ")")
		}
	}
	var free []string
	for _, c := range criteria {
		if !slices.ContainsFunc(tasks, func(t Task) bool { return slices.Contains(t.Criteria, c.ID) }) {
			free = append(free, c.ID)
		}
	}
	if len(free) > 0 {
		slices.Sort(free)
		b.WriteString("\nCriteria no task owns: " + strings.Join(free, ", ") + ".")
	}
	return b.String()
}

// recordTasks appends the plan event: the tasks, and one step per task for readers
// that know only steps.
func (h *handle) recordTasks(tasks []Task) error {
	steps := make([]Step, len(tasks))
	for i, t := range tasks {
		steps[i] = Step{ID: t.ID, Title: t.Title, Status: "todo"}
	}
	return h.append("plan", "", map[string]any{"steps": steps, "tasks": tasks})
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

// reviewOffLine tells the Lead of standard-risk work that the independent Reviewer is off, so
// it neither requests a review nor reports the result as VERIFIED. Routine work never gets a
// review and sensitive work always does.
func reviewOffLine(mode, risk string, c policy.Charter) string {
	if (mode != "build" && mode != "debug") || risk != "standard" || c.ReviewOn() {
		return ""
	}
	return "Review: off for standard-risk work (" + notReviewedWhy(c) + "). Don't call ship_review_request; ship_finish ends CHECKED, NOT REVIEWED. Sensitive work still needs a review."
}

func (h *handle) task(id string) (Task, bool) {
	for _, t := range h.st.Tasks {
		if t.ID == id {
			return t, true
		}
	}
	return Task{}, false
}

// inOrder are the ids of the tasks in plan order, dependencies first.
func inOrder(tasks []Task) ([]string, error) {
	var out []string
	for len(out) < len(tasks) {
		i := slices.IndexFunc(tasks, func(t Task) bool {
			return !slices.Contains(out, t.ID) && !slices.ContainsFunc(t.DependsOn, func(d string) bool { return !slices.Contains(out, d) })
		})
		if i < 0 {
			var left []string
			for _, t := range tasks {
				if !slices.Contains(out, t.ID) {
					left = append(left, t.ID)
				}
			}
			return nil, fmt.Errorf("tasks depend on each other in a cycle: %s", strings.Join(left, ", "))
		}
		out = append(out, tasks[i].ID)
	}
	return out, nil
}

// mayWrite reports whether p is one of the task's files or matches one of its globs.
func (t Task) mayWrite(p string) bool {
	for _, w := range t.Writes {
		if w == p || isGlob(w) && policy.MatchGlob(w, p) {
			return true
		}
	}
	return false
}

func prefixed(pre, s string) string {
	if s == "" {
		return ""
	}
	return pre + s
}
