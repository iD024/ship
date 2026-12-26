package engine

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/journey"
	"github.com/iD024/ship/internal/runner"
	"github.com/iD024/ship/internal/spec"
)

// A plan's journeys inside the build. Each one is a check of the part it runs after, with a
// command like any other check, so evidence, reuse, review and the finish gate need no
// second way. The command names the steps by digest: changed steps, or another way to open
// the app, never use an old pass. No task owns it, and it needs no failing run first,
// because it was written before the code.

var reJourneyCheck = regexp.MustCompile(`^ship journey (J[0-9]{1,2})@[0-9a-f]{12}$`)

func isJourney(command string) bool { return reJourneyCheck.MatchString(command) }

// journeyExit is what `ship journey` also returns when there was no browser.
const journeyExit = 3

// notSeen is what every report says of a journey without a browser.
const notSeen = "not checked in a browser"

// unseen reports whether r stands for a criterion without proving it.
func unseen(r *evidence.Record) bool { return r != nil && r.Verdict == evidence.Unavailable }

func journeyCheck(p spec.Plan, j journey.Journey) Criterion {
	return Criterion{ID: j.ID, Expect: j.Title, Check: "ship journey " + j.ID + "@" + j.Digest(*p.App), Cwd: "."}
}

// journeysAfter are the journeys of the plan that run after part, as its checks.
func journeysAfter(p spec.Plan, part string) []Criterion {
	var out []Criterion
	for _, j := range p.Journeys {
		if j.After == part && p.App != nil {
			out = append(out, journeyCheck(p, j))
		}
	}
	return out
}

// partPlan is the plan the item's part belongs to, as it stands now.
func (h *handle) partPlan() spec.Plan {
	if h.st.SpecRole != "part" {
		return spec.Plan{}
	}
	_, plan, _ := h.e.specViewOf(h.st.Project, h.st.Spec).planFor(h.st)
	return plan
}

// syncJourneys gives a part that is about to finish its journeys as the plan has them now.
func (h *handle) syncJourneys() error {
	if len(h.st.Tasks) == 0 { // its tasks aren't loaded yet
		return nil
	}
	want := journeysAfter(h.partPlan(), h.st.SpecPart)
	var gone []string
	for _, c := range h.st.Criteria {
		if isJourney(c.Check) && !slices.ContainsFunc(want, func(w Criterion) bool { return w.ID == c.ID }) {
			gone = append(gone, c.ID)
		}
	}
	want = slices.DeleteFunc(want, func(w Criterion) bool { return slices.Contains(h.st.Criteria, w) })
	if len(want)+len(gone) == 0 {
		return nil
	}
	return h.append("criteria", "", map[string]any{"criteria": want, "dropped": gone})
}

// runJourney does the journey that command names and writes what it saw to out, as the
// runner does for other commands.
func (h *handle) runJourney(ctx context.Context, command, runID, out string, started func(pid, pgid int)) runner.Result {
	begun := time.Now()
	text, exit := h.doJourney(ctx, command, runID, started)
	r := runner.Result{Outcome: runner.Exited, Exit: exit, Duration: time.Since(begun), OutputBytes: int64(len(text))}
	if ctx.Err() != nil {
		r.Outcome = runner.Canceled
	}
	if err := os.WriteFile(out, []byte(text), 0o600); err != nil {
		r.Outcome, r.Error = runner.StartError, err.Error()
	}
	return r
}

func (h *handle) doJourney(ctx context.Context, command, runID string, started func(pid, pgid int)) (text string, exit int) {
	p := h.partPlan()
	i := slices.IndexFunc(p.Journeys, func(j journey.Journey) bool { return p.App != nil && journeyCheck(p, j).Check == command })
	if i < 0 {
		return "The plan has no such journey, or its steps changed since: call ship_next.\n", 127
	}
	run := h.e.knobs.journey
	if run == nil {
		run = func(ctx context.Context, root string, a journey.App, j journey.Journey, shots string) (journey.Result, error) {
			b, err := journey.Find(h.e.Home)
			if err != nil {
				return journey.Result{Journey: j, Outcome: journey.Unavailable, Why: err.Error()}, nil
			}
			journey.Use(h.e.Home, Version)
			b.Started = started
			return journey.Run(ctx, root, a, j, b, shots)
		}
	}
	shots := h.e.shotsDir(h.pid, runID)
	if err := fsx.MkdirPrivate(shots); err != nil {
		shots = ""
	}
	r, err := run(ctx, h.st.Root, *p.App, p.Journeys[i], shots)
	if r.Outcome == journey.Passed { // the newest pass is what the owner's page shows
		keep := h.e.shotsDir(h.pid, passShots(h.st.run(), r.Journey.ID))
		_ = os.RemoveAll(keep)
		_ = os.Rename(shots, keep)
	}
	_ = os.Remove(shots) // only when it's empty: the app didn't start
	switch {
	case err != nil:
		return err.Error() + "\n", 127
	case r.Outcome == journey.Unavailable:
		return r.String(), journeyExit
	case r.Outcome == journey.Failed:
		return r.String(), 1
	}
	return r.String(), 0
}

// failText is what the agent reads about a failed check: a hint of the output, or all that
// a journey found. Its notes are for the owner, and the app's own output is only there when
// the app didn't start.
func failText(command, output string) string {
	if !isJourney(command) {
		return failHint(output)
	}
	fails, _, _ := strings.Cut(output, "\nnote: ")
	if strings.Contains(fails, " Its last output:\n") {
		return clip(strings.TrimSpace(fails), 2000)
	}
	return clip(strings.TrimSpace(fails), 600)
}

// renameHint tells the Lead where the plan is corrected, when it is what fails.
func (h *handle) renameHint(failing []string) string {
	journeys := func(m string) bool { return strings.Contains(m, "`ship journey J") }
	if !slices.ContainsFunc(failing, journeys) {
		return h.checkHint()
	}
	_, plan := specFilePaths(h.st.Spec)
	return " If a button, field or list only has another name than a journey's step says, and that name is good, write it into that step in the json block of " + plan + " instead. The other words of a journey are the owner's."
}

// journeyLines are the journeys that run after the item's part, for a task that writes pages.
func (h *handle) journeyLines() []string {
	var out []string
	for _, j := range h.partPlan().Journeys {
		if j.After == h.st.SpecPart {
			out = append(out, j.ID+" "+j.Title+": "+strings.Join(j.Steps, "; "))
		}
	}
	return out
}

// journeyRun is the newest run of journey j in the plan's run: every later part repeats it.
func (v *specView) journeyRun(p spec.Plan, j journey.Journey) *evidence.Record {
	if p.App == nil || v.planned == nil {
		return nil
	}
	key := evidence.CommandKey(journeyCheck(p, j).Check, ".")
	var last *evidence.Record
	for _, st := range v.started(p, v.planned.run()) {
		for i := range st.Runs {
			if r := &st.Runs[i]; r.CommandKey == key && (last == nil || r.Started.After(last.Started)) {
				last = r
			}
		}
	}
	return last
}

// journeyProof says how the journeys prove accept line n of a part. eyes: one of them had no
// browser.
func (v *specView) journeyProof(p spec.Plan, part string, n int) (proofs []string, proven, eyes bool) {
	for _, j := range p.Journeys {
		if !slices.Contains(j.Lines(), journey.Line{Part: part, N: n}) {
			continue
		}
		switch r := v.journeyRun(p, j); {
		case r == nil || !evidence.Stands(*r):
			proofs = append(proofs, j.ID+" NOT PROVEN")
		case evidence.IsPass(*r):
			proven = true
			proofs = append(proofs, j.ID)
		default:
			eyes = true
			proofs = append(proofs, j.ID+" "+notSeen)
		}
	}
	return proofs, proven, eyes
}

// journeyResults is one line for each journey of a finished run.
func (v *specView) journeyResults(p spec.Plan) string {
	if len(p.Journeys) == 0 {
		return ""
	}
	out := "Clicked through in a browser:\n"
	for _, j := range p.Journeys {
		how := "NOT PROVEN"
		if r := v.journeyRun(p, j); unseen(r) {
			how = notSeen
		} else if r != nil && evidence.IsPass(*r) {
			how = "passed at phone and desktop width"
			if w := j.Widths(); len(w) == 1 {
				how = fmt.Sprintf("passed at %d px", w[0])
			}
		}
		out += "- " + j.ID + " " + j.Title + ": " + how + "\n"
	}
	return out
}

// unseenLines are what a person has to look at because no browser did.
func (v *specView) unseenLines(p spec.Plan) []string {
	var out []string
	for _, j := range p.Journeys {
		if !unseen(v.journeyRun(p, j)) {
			continue
		}
		if len(j.Lines()) == 0 {
			out = append(out, j.ID+" "+j.Title+": "+notSeen)
		}
		for _, l := range j.Lines() {
			if x := p.Part(l.Part); x != nil && l.N <= len(x.Accept) {
				out = append(out, fmt.Sprintf("%s #%d: %s (%s %s)", l.Part, l.N, clip(x.Accept[l.N-1], 200), j.ID, notSeen))
			}
		}
	}
	return out
}

// ---------- journeys changed after the yes ----------

// journeyEdits compares the journeys whose part has started. names are the controls that
// only got another name; changed are the journeys (and "app") with any other change.
func journeyEdits(old, np spec.Plan, started func(part string) bool) (names, changed []string) {
	app := false
	for _, j := range old.Journeys {
		if !started(j.After) {
			continue
		}
		app = true
		i := slices.IndexFunc(np.Journeys, func(n journey.Journey) bool { return n.ID == j.ID })
		if i < 0 {
			changed = append(changed, j.ID)
		} else if n, ok := j.Renamed(np.Journeys[i]); ok {
			names = append(names, n...)
		} else {
			changed = append(changed, j.ID)
		}
	}
	if app && !sameJSON(old.App, np.App) {
		changed = append(changed, "app")
	}
	return names, changed
}

// notAllowed says what the edited journeys need the owner's words for, or "". A decision
// allows one edit: one made before the plan last changed is used up.
func (v *specView) notAllowed(changed []string) string {
	for _, id := range changed {
		var open *State
		allowed := false
		for _, st := range v.parts {
			if !Terminal(st.Status) {
				open = st
			}
			allowed = allowed || slices.ContainsFunc(st.Notes, func(n Note) bool {
				return n.Kind == "decision" && n.Source == "user_chat" && n.Ref == "change "+id && n.TS.After(v.planned.Updated)
			})
		}
		if allowed {
			continue
		}
		what := "journey " + id
		if id == "app" {
			what = "the app entry"
		}
		if id == "checks" {
			what = "a check the owner approved changed. Undo that change, or "
		} else {
			what += " belongs to a part that already has an item, and more than the name of a button, field or list changed. Undo that change, or "
		}
		if open == nil {
			return what + "replan: ship_start(project, spec=" + v.path + ", replan=true)"
		}
		return what + "ask the owner; once they agree: " + chatCall(open.Item, "change "+id)
	}
	return ""
}

// openLine says how the owner opens the finished app, or "".
func openLine(root string, a *journey.App) string {
	switch {
	case a == nil:
		return ""
	case a.Start != "":
		start := strings.ReplaceAll(a.Start, "$PORT", "8080")
		if start == a.Start && strings.Contains(a.URL, "$PORT") {
			start = "PORT=8080 " + start
		}
		return "run `" + start + "`, then open " + strings.ReplaceAll(a.URL, "$PORT", "8080")
	}
	page := path.Join(a.Static, "index.html")
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(page)))
	switch {
	case err != nil:
		return ""
	case bytes.Contains(b, []byte(`type="module"`)): // a browser loads no modules from a file
		return "run `python3 -m http.server -d " + a.Static + " 8080`, then open http://localhost:8080"
	}
	return "open " + page + " in a browser"
}

// planEdits are the edits of the approved plan that were noted as kind.
func (v *specView) planEdits(kind string) []string {
	var out []string
	for _, n := range v.planned.Notes {
		if n.Ref == kind {
			out = append(out, n.Text)
		}
	}
	return out
}

// noJourneys asks once per recorded plan for journeys when the plan writes pages.
func noJourneys(p spec.Plan) string {
	if len(p.Journeys) > 0 {
		return ""
	}
	for _, x := range p.Parts {
		for _, t := range x.Tasks {
			if slices.ContainsFunc(t.Writes, func(w string) bool { return uiExt[strings.ToLower(filepath.Ext(w))] }) {
				return "the plan writes pages but has no journeys: add app and 1 to 5 journeys, so SHIP clicks through the finished app itself, or leave them out if there is nothing to open in a browser."
			}
		}
	}
	return ""
}
