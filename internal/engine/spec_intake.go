package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/spec"
)

// 0.3.4, spec intake. A spec file becomes an intake item (read-only; it plans parts) and
// then one ordinary Build item per part. The ledger is the items' own event logs:
//
//	spec_source  the outline of the file when the intake read it
//	spec         the intake's merged plan (parts, context, questions)
//
// plus the optional spec, spec_role, part and spec_intake fields of item_started. Part
// status is never stored: it is read from the part items.

const maxSpecBytes = 512 << 10

// specSource is the spec_source event: what the file looked like at intake.
type specSource struct {
	Path     string         `json:"path"`
	SHA      string         `json:"sha"`
	Bytes    int            `json:"bytes"`
	Lines    int            `json:"lines"`
	Sections []spec.Section `json:"sections"`
	Markers  []spec.Marker  `json:"markers,omitempty"`
	Warnings []spec.Marker  `json:"warnings,omitempty"`
}

func newSpecSource(path string, o spec.Outline) *specSource {
	return &specSource{Path: path, SHA: o.SHA, Bytes: o.Bytes, Lines: o.Lines, Sections: o.Sections, Markers: o.Markers, Warnings: o.Warnings}
}

func (s *specSource) outline() spec.Outline {
	return spec.Outline{Lines: s.Lines, Bytes: s.Bytes, SHA: s.SHA, Sections: s.Sections, Markers: s.Markers, Warnings: s.Warnings}
}

// specMeta is what the engine attaches to a StartInput for an intake or part item.
type specMeta struct {
	path, role, part, intake string
	src                      *specSource
	extra                    []string
	fresh                    bool             // a replan after the built code was deleted
	run                      string           // the run to join; "" starts a new one
	supersede                []string         // part items a new run closes
	runChecks                []spec.DoneCheck // the approved plan's done checks
	assets                   []string         // the approved plan's asset folders
	setup                    *SpecSetup       // what the folder lacks, offered with the plan
}

// resolveSpecFile checks a spec path: inside the project after symlinks, a regular .md
// file, at most 512 KiB. It returns the project-relative path and the real file.
func resolveSpecFile(root, p string) (rel, abs string, err error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", "", errors.New("spec: give the path of the Markdown file")
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", err
	}
	cand := p
	if !filepath.IsAbs(cand) {
		cand = filepath.Join(realRoot, cand)
	}
	real, err := filepath.EvalSymlinks(cand)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", fmt.Errorf("spec file %s does not exist (a relative path is read from the project root %s)", p, root)
		}
		return "", "", fmt.Errorf("spec file %s: %v", p, err)
	}
	r, err := filepath.Rel(realRoot, real)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
		return "", "", fmt.Errorf("spec file %s is outside the project (it must be inside %s, also after following symlinks)", p, root)
	}
	if !strings.HasSuffix(strings.ToLower(p), ".md") || !strings.HasSuffix(strings.ToLower(real), ".md") {
		return "", "", fmt.Errorf("spec file %s must be a Markdown file (.md)", p)
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", "", fmt.Errorf("spec file %s: %v", p, err)
	}
	if !fi.Mode().IsRegular() {
		return "", "", fmt.Errorf("spec file %s is not a regular file", p)
	}
	if fi.Size() > maxSpecBytes {
		return "", "", fmt.Errorf("spec file %s is %d KB; the limit is %d KB: split it into several files", p, fi.Size()>>10, maxSpecBytes>>10)
	}
	return filepath.ToSlash(r), real, nil
}

// projectStates projects every item of a project.
func (e *Engine) projectStates(pid string) []*State {
	dirs, _ := filepath.Glob(filepath.Join(e.projectDir(pid), "items", "it_*"))
	var out []*State
	for _, d := range dirs {
		lg, err := record.Open(d, filepath.Base(d))
		if err != nil {
			continue
		}
		evs, _, err := lg.Events()
		if err != nil || len(evs) == 0 {
			continue
		}
		out = append(out, Project(evs))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// ---------- the view of one spec in a project ----------

type specView struct {
	e       *Engine
	path    string
	root    string
	all     []*State // intake and part items of this spec, newest first
	intakes []*State // usable intakes (open or finished), newest first
	planned *State   // the newest finished intake
	parts   map[string]*State
}

func (e *Engine) specViewOf(pid, path string) *specView {
	v := &specView{e: e, path: path, parts: map[string]*State{}}
	defer v.dropBeforeFresh()
	for _, st := range e.projectStates(pid) {
		if st.Spec != path || st.SpecRole == "" {
			continue
		}
		v.root = st.Root
		v.all = append(v.all, st)
		switch st.SpecRole {
		case "intake":
			if st.Status == StCancelled || st.Status == StException {
				continue
			}
			if st.SpecSrc == nil && !Terminal(st.Status) {
				continue // half-written: the outline was never recorded, so it can't be resumed
			}
			v.intakes = append(v.intakes, st)
			if v.planned == nil && st.Status == StAnswered && st.SpecSrc != nil {
				v.planned = st
			}
		case "part":
			if v.parts[st.SpecPart] == nil {
				v.parts[st.SpecPart] = st
			}
		}
	}
	return v
}

// dropBeforeFresh forgets part items of other runs when the current plan is a fresh one
// : their code was deleted, so they don't count as done for it.
func (v *specView) dropBeforeFresh() {
	if v.planned == nil || !v.planned.SpecFresh {
		return
	}
	for id, st := range v.parts {
		if st.run() != v.planned.run() {
			delete(v.parts, id)
		}
	}
}

func (v *specView) status(id string) spec.PartState {
	if st := v.parts[id]; st != nil && !st.restarted() {
		return spec.PartState{Item: st.Item, Status: st.Status}
	}
	return spec.PartState{}
}

// answer is the user's recorded answer to a question, if any: a decision with ref=Qn on
// the plan's intake or on a part item made since.
func (v *specView) answer(q string) *Note {
	var found *Note
	for _, st := range v.all {
		if v.planned != nil && st.Created.Before(v.planned.Created) && !v.carries(st, q) {
			continue
		}
		for i := range st.Notes {
			n := &st.Notes[i]
			if n.Kind == "decision" && n.Ref == q && n.Source == "user_chat" && (found == nil || n.TS.After(found.TS)) {
				found = n
			}
		}
	}
	return found
}

// carries reports whether an answer to q recorded on st, which predates the current plan,
// still stands: the current plan has q with the same text as the plan st belongs to.
func (v *specView) carries(st *State, q string) bool {
	cur := v.planned.SpecPlan.Question(q)
	if cur == nil {
		return false
	}
	var old *State
	switch {
	case st.SpecRole == "intake":
		old = st
	default:
		for _, in := range v.all {
			if in.SpecRole == "intake" && in.Item == st.SpecIntake {
				old = in
			}
		}
	}
	if old == nil || old.SpecSrc == nil {
		return false
	}
	was := old.SpecPlan.Question(q)
	return was != nil && strings.TrimSpace(was.Text) == strings.TrimSpace(cur.Text)
}

func (v *specView) answered(q string) bool { return v.answer(q) != nil }

func (v *specView) next(plan spec.Plan) (string, map[string][]string) {
	return spec.Ready(plan, v.status, v.answered)
}

// planFor finds the plan and the outline that part item st was planned from: the newest
// finished intake if it still has the part, else the intake the item came from.
func (v *specView) planFor(st *State) (*specSource, spec.Plan, bool) {
	if v.planned != nil && v.planned.SpecPlan.Part(st.SpecPart) != nil {
		return v.planned.SpecSrc, v.planned.SpecPlan, true
	}
	for _, in := range v.all {
		if in.Item == st.SpecIntake && in.SpecSrc != nil && in.SpecPlan.Part(st.SpecPart) != nil {
			return in.SpecSrc, in.SpecPlan, true
		}
	}
	return nil, spec.Plan{}, false
}

func (v *specView) counts(plan spec.Plan) (done, review int) {
	for _, p := range plan.Parts {
		switch v.status(p.ID).Classify() {
		case spec.Done:
			done++
		case spec.Review:
			review++
		}
	}
	return
}

func progressFigure(done, review, total int) string {
	s := fmt.Sprintf("%d/%d parts done", done, total)
	if review > 0 {
		s += fmt.Sprintf(" (+%d awaiting the owner's review)", review)
	}
	return s
}

// waits turns Ready's blocked map into short phrases: "P7 waits on Q2", "P4 stopped by P2 cancelled".
func waits(plan spec.Plan, blocked map[string][]string) []string {
	var out []string
	for _, p := range plan.Parts {
		var qs, stops []string
		for _, r := range blocked[p.ID] {
			switch {
			case strings.HasPrefix(r, "Q"):
				qs = append(qs, r)
			case strings.Contains(r, " "):
				stops = append(stops, r)
			}
		}
		if len(qs) > 0 {
			out = append(out, fmt.Sprintf("%s waits on %s", p.ID, strings.Join(qs, ",")))
		}
		if len(stops) > 0 {
			out = append(out, fmt.Sprintf("%s stopped by %s", p.ID, strings.Join(stops, ",")))
		}
	}
	return out
}

func firstWords(ws []string, n int) string {
	if len(ws) > n {
		return strings.Join(ws[:n], "; ") + fmt.Sprintf("; … %d more", len(ws)-n)
	}
	return strings.Join(ws, "; ")
}

// idle says why no part can start, and what to do about it.
func (v *specView) idle(plan spec.Plan, blocked map[string][]string) string {
	done, review := v.counts(plan)
	total := len(plan.Parts)
	if total > 0 && done+review == total {
		if review > 0 {
			var wait []string
			for _, p := range plan.Parts {
				if v.status(p.ID).Classify() == spec.Review {
					wait = append(wait, p.ID)
				}
			}
			return fmt.Sprintf("Every part is finished; %d await the owner's review: %s. Tell the user what was built.", review, v.reviewAsks(wait))
		}
		if gone := v.goneNotice(context.Background(), plan); gone != "" {
			return fmt.Sprintf("The spec's %d parts were all done. %s", total, gone)
		}
		return fmt.Sprintf("The spec is complete: all %d parts are done. Tell the user what was built; each part item has its own result.", total)
	}
	var b strings.Builder
	b.WriteString("Nothing is ready: " + firstWords(waits(plan, blocked), 5) + ".")
	for _, p := range plan.Parts {
		for _, r := range blocked[p.ID] {
			if !strings.HasPrefix(r, "Q") || len(r) > 4 {
				continue
			}
			if q := plan.Question(r); q != nil {
				fmt.Fprintf(&b, " Ask the user %s (%s) once, in chat, then ship_start(project, spec=%s, part=%s) and record their answer there with ship_record(kind=decision, source=user_chat, ref=%s, text=<their words>).", q.ID, clip(q.Text, 100), v.path, p.ID, q.ID)
				return b.String()
			}
		}
	}
	var cancelled []string
	for _, p := range plan.Parts {
		if v.status(p.ID).Classify() == spec.Cancelled {
			cancelled = append(cancelled, p.ID)
		}
	}
	if len(cancelled) > 0 {
		fmt.Fprintf(&b, " Tell the user what stopped it. If they want %s built again: %s, then ship_next (parts that depend on it stay blocked until it is done); ship_start(project, spec=%s, replan=true) changes the plan.", cancelled[0], chatCall(v.status(cancelled[0]).Item, "restart"), v.path)
		return b.String()
	}
	fmt.Fprintf(&b, " Tell the user what stopped it; ship_start(project, spec=%s, replan=true) changes the plan.", v.path)
	return b.String()
}

func (v *specView) nextHint(plan spec.Plan) string {
	next, blocked := v.next(plan)
	if next != "" {
		p := plan.Part(next)
		return fmt.Sprintf("Next part: %s %s. Call ship_next(project=%s, spec=%s).", next, clip(p.Title, 60), v.root, v.path)
	}
	return v.idle(plan, blocked)
}

// ---------- ship_start(spec=…) ----------

func (e *Engine) startSpec(ctx context.Context, in StartInput) (string, error) {
	if err := e.readWithoutGit(ctx, in.Project, in.Spec); err != nil {
		return "", err
	}
	root, pid, created, err := e.ensureProject(ctx, in.Project, false)
	if err != nil {
		return "", err
	}
	rel, abs, err := resolveSpecFile(root, in.Spec)
	if err != nil {
		return "", err
	}
	v := e.specViewOf(pid, rel)
	var latest *State
	if len(v.intakes) > 0 {
		latest = v.intakes[0]
	}
	switch {
	case latest == nil || in.Replan && Terminal(latest.Status):
		if in.Part != "" {
			return "", fmt.Errorf("part %s: %s has no plan yet; start it without part to read the spec first", in.Part, rel)
		}
		return e.startIntake(ctx, in, root, pid, created, rel, abs, v)
	case !Terminal(latest.Status):
		if in.Part != "" {
			return "", fmt.Errorf("part %s: the intake %s for %s is still open; finish it first (ship_finish)", in.Part, latest.Item, rel)
		}
		if e.staleEmptyIntake(latest) {
			if err := e.closeStaleIntake(latest.Item); err != nil {
				return "", err
			}
			out, err := e.startIntake(ctx, in, root, pid, created, rel, abs, v)
			if err != nil {
				return "", err
			}
			return out + fmt.Sprintf("\nClosed %s: an empty intake from an earlier conversation (nothing was planned, designed or answered in it).\n", latest.Item), nil
		}
		return e.resume(ctx, latest.Item, in.Takeover)
	}
	if v, err = e.syncPlanFile(ctx, pid, v); err != nil {
		return "", err
	}
	return e.startPart(ctx, in, v)
}

// staleEmptyIntake reports whether an open intake can be closed and replaced instead of
// resumed (0.3.5 fix): nothing was planned, designed or answered in it, and the session
// that held it is gone. On ship-bench a "fresh start" resumed such an intake, with its old
// blocker, because its finish had been refused and the Lead had moved on.
func (e *Engine) staleEmptyIntake(st *State) bool {
	if len(st.SpecPlan.Parts)+len(st.SpecPlan.Questions) > 0 || st.SpecDesign != nil {
		return false
	}
	for _, n := range st.Notes {
		if n.Source == "user_chat" || n.Source == "user_cli" {
			return false
		}
	}
	_, dir, err := e.findItem(st.Item)
	if err != nil {
		return false
	}
	lg, err := record.Open(dir, st.Item)
	if err != nil {
		return false
	}
	le, err := lg.CurrentLease()
	if err != nil {
		return false
	}
	return le == nil || le.Session != e.Session && !le.Live(e.Now())
}

func (e *Engine) closeStaleIntake(item string) error {
	return e.cancelItem(item, "superseded: an empty intake from an earlier conversation; ship_start(spec) started a new one")
}

func (e *Engine) cancelItem(item, summary string) error {
	h, err := e.open(item, true, false)
	if err != nil {
		return err
	}
	defer h.log.Release(h.w)
	return h.append("status", "", map[string]string{"status": StCancelled, "summary": summary})
}

func (e *Engine) startIntake(ctx context.Context, in StartInput, root, pid string, created []string, rel, abs string, v *specView) (string, error) {
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf("spec file %s: %v", rel, err)
	}
	o, err := spec.Parse(data)
	if err != nil {
		return "", err
	}
	m := &specMeta{path: rel, role: "intake", src: newSpecSource(rel, o), setup: e.checkSetup(ctx, root)}
	if v.planned != nil {
		// A new run: a replan, or the earlier plan's code is mostly gone. Unfinished parts
		// of the old run are closed; with the code gone, none of its parts carry over.
		gone, total := v.goneFiles(ctx, v.planned.SpecPlan)
		m.fresh = len(gone) > 0 && (in.Replan || len(gone)*2 > total)
		if in.Replan || m.fresh {
			for _, s := range v.parts {
				if k := v.status(s.SpecPart).Classify(); k == spec.Open || k == spec.Stuck {
					m.supersede = append(m.supersede, s.Item)
				}
			}
		} else {
			m.run = v.planned.run()
		}
		if m.fresh {
			m.extra = append(m.extra, "Fresh plan: the code the earlier plan built is gone from the checkout, so none of its parts carry over. Number the parts from P1.")
		} else {
			m.extra = append(m.extra, previousPlanText(v))
		}
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(lessonsFile))); err == nil {
		hideLessons(ctx, root) // kept in the open up to 0.3.9
	}
	if l := lessonsBriefing(root, m.src.outline()); l != "" {
		m.extra = append(m.extra, l)
	}
	risk := strings.ToLower(strings.TrimSpace(in.Risk))
	if risk == "" {
		risk = "routine"
	}
	req, reason := strings.TrimSpace(in.Request), strings.TrimSpace(in.Reason)
	if req == "" {
		req = "Build from spec " + rel
	}
	if reason == "" {
		reason = "spec intake"
	}
	return e.create(ctx, StartInput{Project: in.Project, Request: req, Mode: "answer", Risk: risk, Reason: reason, meta: m}, root, pid, created)
}

func previousPlanText(v *specView) string {
	var b strings.Builder
	b.WriteString("Previous plan (a part id you keep keeps its item):\n")
	for _, p := range v.planned.SpecPlan.Parts {
		s := v.status(p.ID)
		state := "not started"
		if s.Item != "" {
			state = s.Status + " " + s.Item
		}
		fmt.Fprintf(&b, "- %s %s: %s\n", p.ID, clip(p.Title, 60), state)
	}
	return strings.TrimRight(b.String(), "\n")
}

func (e *Engine) startPart(ctx context.Context, in StartInput, v *specView) (string, error) {
	plan := v.planned.SpecPlan
	id := strings.ToUpper(strings.TrimSpace(in.Part))
	if id != "" {
		part := plan.Part(id)
		if part == nil {
			var ids []string
			for _, p := range plan.Parts {
				ids = append(ids, p.ID)
			}
			return "", fmt.Errorf("part %s is not in the plan of %s (parts: %s)", id, v.path, strings.Join(ids, ", "))
		}
		for _, d := range part.DependsOn {
			if k := v.status(d).Classify(); k != spec.Done && k != spec.Review {
				return "", fmt.Errorf("part %s depends on %s, which is %s; finish that first (ship_start(project, spec=%s) picks the next ready part)", id, d, orNotStarted(v.status(d)), v.path)
			}
		}
	} else {
		next, blocked := v.next(plan)
		if next == "" {
			done, review := v.counts(plan)
			return fmt.Sprintf("Spec %s: %s.\n%s\n", v.path, progressFigure(done, review, len(plan.Parts)), v.idle(plan, blocked)), nil
		}
		id = next
	}
	part := plan.Part(id)
	s := v.status(id)
	switch s.Classify() {
	case spec.Open, spec.Stuck:
		return e.resume(ctx, s.Item, in.Takeover)
	case spec.Done, spec.Review:
		return fmt.Sprintf("Part %s is already %s (item %s).\n%s\n", id, s.Status, s.Item, v.nextHint(plan)), nil
	}
	if err := e.readyIntake(ctx, v.planned); err != nil {
		return "", err
	}
	root, pid, created, err := e.ensureProject(ctx, in.Project, true)
	if err != nil {
		return "", err
	}
	risk := part.Risk
	if r := strings.ToLower(strings.TrimSpace(in.Risk)); policy.ValidRisk(r) && policy.Higher(r, risk) {
		risk = r
	}
	req := fmt.Sprintf("Spec %s part %s: %s. %s", v.path, part.ID, part.Title, part.Goal)
	return e.create(ctx, StartInput{Project: in.Project, Request: req, Mode: "build", Risk: risk, Reason: "spec part " + part.ID,
		meta: &specMeta{path: v.path, role: "part", part: part.ID, intake: v.planned.Item, run: v.planned.run(), runChecks: plan.DoneChecks, assets: e.runAssets(ctx, root, v.planned, plan)}}, root, pid, created)
}

func orNotStarted(s spec.PartState) string {
	if s.Item == "" {
		return "not started"
	}
	return s.Status
}

// continueAfterReview starts the next ready part of item's spec when item is a spec part
// ready for review. ok is false when item is not one or no part is ready.
func (e *Engine) continueAfterReview(ctx context.Context, in StartInput, pid, item string) (string, bool, error) {
	for _, st := range e.projectStates(pid) {
		if st.Item != item {
			continue
		}
		if st.SpecRole != "part" || st.Status != StReadyForReview {
			return "", false, nil
		}
		v := e.specViewOf(pid, st.Spec)
		if v.planned == nil {
			return "", false, nil
		}
		if next, _ := v.next(v.planned.SpecPlan); next == "" {
			return "", false, nil
		}
		out, err := e.startSpec(ctx, StartInput{Project: in.Project, Spec: st.Spec, Takeover: in.Takeover})
		return out, true, err
	}
	return "", false, nil
}

// continueSpec starts the next ready part of the most recently planned spec, when no
// item is open. ok is false when there is nothing to start.
func (e *Engine) continueSpec(ctx context.Context, in StartInput, pid string) (string, bool, error) {
	seen := map[string]bool{}
	states := e.projectStates(pid)
	sort.SliceStable(states, func(i, j int) bool { return states[i].Updated.After(states[j].Updated) })
	for _, st := range states {
		if st.SpecRole != "intake" || st.Status != StAnswered || st.SpecSrc == nil || seen[st.Spec] {
			continue
		}
		seen[st.Spec] = true
		if _, _, err := resolveSpecFile(st.Root, st.Spec); err != nil {
			continue
		}
		v := e.specViewOf(pid, st.Spec)
		if v.planned == nil {
			continue
		}
		if next, _ := v.next(v.planned.SpecPlan); next == "" {
			continue
		}
		out, err := e.startSpec(ctx, StartInput{Project: in.Project, Spec: st.Spec, Takeover: in.Takeover})
		return out, true, err
	}
	return "", false, nil
}

// ---------- what the Lead is shown ----------

func kb(n int) string { return fmt.Sprintf("%.1f KB", float64(n)/1024) }

func sectionLine(s spec.Section) string {
	title := s.Title
	if s.Level > 0 {
		title = strings.Repeat("#", s.Level) + " " + s.Title
	}
	return fmt.Sprintf("%-3s %s  L%d–%d  (%s)", s.ID, clip(title, 80), s.Start, s.End, kb(s.Bytes))
}

// planFileLine starts the line that says what a plan file holds.
const planFileLine = "Plan file:"

// specExtras are the spec lines of a briefing: the outline for an intake, the part
// section for a part. Nothing for any other item.
func (e *Engine) specExtras(st *State) []string {
	switch st.SpecRole {
	case "intake":
		if st.SpecSrc == nil {
			return nil
		}
		if st.SpecDesign == nil {
			return []string{intakeText(st), planFileLine + " " + spec.Format, strings.TrimRight(string(assets.PlanSteps), "\n")}
		}
		return []string{intakeText(st), planFileLine + " " + spec.Format}
	case "part":
		return []string{e.partSection(st)}
	}
	return nil
}

func intakeText(st *State) string {
	src := st.SpecSrc
	var b strings.Builder
	fmt.Fprintf(&b, "Spec: %s  %d lines, %s, sha %s\nOutline:\n", src.Path, src.Lines, kb(src.Bytes), src.SHA[:12])
	for _, s := range src.Sections {
		b.WriteString(sectionLine(s) + "\n")
	}
	if len(src.Markers) > 0 {
		fmt.Fprintf(&b, "Open markers (%d): each needs a question with line=N\n", len(src.Markers))
		for _, m := range src.Markers {
			fmt.Fprintf(&b, "L%d: %s\n", m.Line, clip(m.Text, 100))
		}
	}
	for _, w := range src.Warnings {
		fmt.Fprintf(&b, "L%d: %s\n", w.Line, clip(w.Text, 100))
	}
	if p := st.SpecPlan; len(p.Parts)+len(p.Questions) > 0 {
		var ids []string
		for _, x := range p.Parts {
			ids = append(ids, x.ID)
		}
		var qs []string
		for _, q := range p.Questions {
			qs = append(qs, q.ID)
		}
		fmt.Fprintf(&b, "Plan so far: parts %s; questions %s; context %s\n", orDash(ids), orDash(qs), orDash(p.Context))
	}
	if t := presetText(presetByName(st.SpecPlan.Preset)); t != "" {
		b.WriteString(t + "\n")
	}
	b.WriteString(gapChecklist(st.SpecPlan) + "\n")
	for _, l := range countGapLines(st.Root, st.Spec, st.SpecPlan) {
		b.WriteString(l + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func orDash(s []string) string {
	if len(s) == 0 {
		return "-"
	}
	return strings.Join(s, " ")
}

// intakeNext is the Lead's instruction while an intake is open (kept short: it is paid
// for in every briefing). The flow: read, record parts with tasks, ask the batch, record
// the answers, record the design, show the summary and get one yes, finish.
func intakeNext(s *State) string {
	if s.SpecSrc == nil {
		return "This intake has no spec outline; start a new one with ship_start(spec=PATH)."
	}
	if len(s.SpecPlan.Parts) == 0 {
		var read string
		if s.SpecSrc.Bytes <= 40<<10 {
			read = fmt.Sprintf("Read the spec whole (%s) in 150-line ranges, all in one message, then the repo.", kb(s.SpecSrc.Bytes))
		} else {
			read = fmt.Sprintf("Read the spec (%s) section by section from the outline, then the repo, recording parts as you go.", kb(s.SpecSrc.Bytes))
		}
		return read + " Write the design (stack, architecture, data model, decisions, non-goals; its ## headings are the names tasks cite in design) to " + designDraftPath + ", with your pick for any open question, and the parts with their tasks: " + planFileCall + ", which records both files. A bad element is refused alone, the rest kept; a later file may hold only what is new or changed. context = the few sections every part needs (<=25% of the spec). A section includes its subsections. Then ask."
	}
	if probs, _ := intakePlanProblems(context.Background(), s, s.SpecPlan); len(probs) > 0 {
		return "The plan can't be finished yet: " + firstWords(probs, 3) + ". Fix the plan: " + planFileCall + "."
	}
	// 0.3.5 fix: the design comes before the questions, so the user sees the proposed
	// design and plan with them, and "just build it" can be the one yes.
	if s.SpecDesign == nil {
		return "Record the design now, taking your recommended answer to any open question: " + designCall + "."
	}
	open := openQuestions(s)
	if specYes(s) == nil {
		if next := s.pickedNext(open); next != "" {
			return next
		}
	}
	if len(open) > 0 {
		return fmt.Sprintf("Write the user one message and end your turn: the proposed design and plan in at most 12 short lines of plain words, without ids or lists of files (stack, what each part gives them, how it is tested), then %s all together, each with your recommended answer, and that \"just build it\" accepts them and starts the build. Record their reply in one call: ship_record(kind=decision, source=user_chat, ref=\"%s yes\", text=<their words>): ref names the questions it answers, and yes when they approve the plan, which finishes it; \"just build it\" does both. If an answer changes the design or plan, leave yes out, record the change, then show the new summary for the one yes.%s%s", strings.Join(open, ", "), strings.Join(open, " "), s.extrasOffer(), setupOffer(s))
	}
	if specYes(s) == nil {
		return "Show the user the plan in at most 12 short lines of plain words, without ids or lists of files (stack, what each part gives them, how it is tested, the decisions), and ask for one yes; end your turn. Then record it: ship_record(kind=decision, source=user_chat, text=<their words>), with no ref. \"just build it\" counts. Any later plan or design change needs a new yes." + s.extrasOffer() + setupOffer(s)
	}
	return "Everything is recorded and the user said yes. Call ship_finish."
}

// FinishPlanned finishes an intake whose last missing thing, the owner's yes, was just
// recorded, so that the Lead needs no call for it. The reply is "" when something is missing.
func (e *Engine) FinishPlanned(ctx context.Context, item string) (string, error) {
	h, err := e.open(item, false, false)
	if err != nil {
		return "", err
	}
	if h.st.SpecRole != "intake" || Terminal(h.st.Status) || len(openQuestions(h.st)) > 0 || len(intakeProblems(ctx, h.st)) > 0 {
		return "", nil
	}
	res, handoff, err := e.Finish(ctx, FinishInput{Item: item, Summary: "planned"})
	if err != nil {
		return "", err
	}
	return RenderFinish(res, handoff), nil
}

// openQuestions are an intake's questions with neither an assumption nor a user answer.
func openQuestions(s *State) []string {
	var out []string
	for _, q := range s.SpecPlan.Questions {
		if strings.TrimSpace(q.Assume) != "" && !isGapQuestion(s.SpecPlan, q.ID) {
			continue
		}
		answered := false
		for _, n := range s.Notes {
			if n.Kind == "decision" && n.Ref == q.ID && n.Source == "user_chat" {
				answered = true
			}
		}
		if !answered {
			out = append(out, q.ID)
		}
	}
	return out
}

// intakeProblems are the reasons an intake can't finish yet, as finish-refusal lines.
func intakeProblems(ctx context.Context, s *State) []string {
	if s.SpecSrc == nil {
		return []string{"This intake has no spec outline. Start a new one with ship_start(spec=PATH)."}
	}
	probs, _ := intakePlanProblems(ctx, s, s.SpecPlan)
	var out []string
	for i, p := range probs {
		if i == 10 {
			out = append(out, fmt.Sprintf("…and %d more", len(probs)-10))
			break
		}
		out = append(out, "Plan: "+p)
	}
	if len(probs) > 0 {
		out = append(out, "Fix these in the plan: "+planFileCall+".")
	}
	for _, l := range countGapLines(s.Root, s.Spec, s.SpecPlan) {
		out = append(out, l)
	}
	if s.SpecDesign == nil {
		out = append(out, "No design is recorded: "+designCall+".")
	}
	if len(probs) == 0 && s.SpecDesign != nil && specYes(s) == nil {
		out = append(out, "The one yes is missing: the user's yes to the summary has not been recorded since the latest plan or design change. Show them the summary, ask once, end your turn, then ship_record(kind=decision, source=user_chat, text=<their words>) with no ref.")
	}
	if len(out) > 0 {
		out = append(out, "Then call ship_finish again.")
	}
	return out
}

// recordSpec merges parts, context and questions into an intake's plan.
func (e *Engine) recordSpec(ctx context.Context, h *handle, in RecordInput) (string, error) {
	st := h.st
	if st.SpecRole != "intake" || st.SpecSrc == nil {
		return "", errors.New("spec: only on a spec intake item (ship_start with spec=PATH)")
	}
	design, err := h.planDesign()
	if err != nil {
		return "", err
	}
	// Valid elements are recorded and only the bad ones refused, all in one reply.
	if len(bytes.TrimSpace(in.Parts))+len(bytes.TrimSpace(in.Questions))+len(bytes.TrimSpace(in.DoneChecks))+len(bytes.TrimSpace(in.Gaps))+len(bytes.TrimSpace(in.App))+len(bytes.TrimSpace(in.Journeys))+len(bytes.TrimSpace(in.Extras))+len(in.Context)+len(in.Constraints) == 0 && in.Manual == nil {
		return "", fmt.Errorf("spec: %s.\nFormat: %s", planFileCall, spec.Format)
	}
	res, err := e.mergeIntake(h, in, false)
	if err != nil {
		return "", fmt.Errorf("spec: %v", err)
	}
	merged := res.merged
	out := design
	if res.accepted > 0 {
		out += fmt.Sprintf("Plan now: %d parts, %d questions, %d context sections.", len(merged.Parts), len(merged.Questions), len(merged.Context))
	}
	for _, s := range []string{res.noteLines(), res.refusal()} {
		if s != "" {
			if out != "" {
				out += "\n"
			}
			out += s
		}
	}
	if res.accepted > 0 {
		probs, unclear := intakePlanProblems(ctx, st, merged)
		if len(probs) > 0 {
			out += "\nStill needed before ship_finish:\n- " + firstWordsLines(probs, 8)
		}
		if len(unclear) > 0 {
			out += "\nLook at these (not refused):\n- " + firstWordsLines(unclear, 4)
		}
	}
	if heavy := heavyChecks(merged); heavy != "" {
		out += "\nHeavy generation belongs in a task's run commands, not inside a criterion's check (a check should finish in seconds): " + heavy + "."
	}
	return out, nil
}

func firstWordsLines(ps []string, n int) string {
	if len(ps) > n {
		return strings.Join(ps[:n], "\n- ") + fmt.Sprintf("\n- …and %d more", len(ps)-n)
	}
	return strings.Join(ps, "\n- ")
}

// notObjects reports whether raw is an array none of whose elements is an object: what a
// client sends when the model's arguments weren't valid JSON.
func notObjects(raw []byte) bool {
	var elems []json.RawMessage
	if json.Unmarshal(raw, &elems) != nil || len(elems) == 0 {
		return false
	}
	for _, e := range elems {
		if t := bytes.TrimSpace(e); len(t) > 0 && t[0] == '{' {
			return false
		}
	}
	return true
}

func decodeStrict(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

// unwrapEncoded turns "[…]" (an array in a string) or ["{…}", "{…}"] (objects in
// strings) into the plain JSON array. ok is false for anything else.
func unwrapEncoded(raw []byte) ([]byte, bool) {
	var whole string
	if json.Unmarshal(raw, &whole) == nil {
		t := strings.TrimSpace(whole)
		return []byte(t), strings.HasPrefix(t, "[")
	}
	var elems []string
	if json.Unmarshal(raw, &elems) != nil || len(elems) == 0 {
		return nil, false
	}
	parts := make([]string, len(elems))
	for i, e := range elems {
		t := strings.TrimSpace(e)
		if !strings.HasPrefix(t, "{") || !json.Valid([]byte(t)) {
			return nil, false
		}
		parts[i] = t
	}
	return []byte("[" + strings.Join(parts, ",") + "]"), true
}

var reQuestionLike = regexp.MustCompile(`^[Qq][0-9]+$`)

// checkQuestionRef validates a decision's ref=Qn. Refs of any other form are not ours.
func (e *Engine) checkQuestionRef(st *State, ref, src string) error {
	if !reQuestionLike.MatchString(ref) {
		return nil
	}
	ref = strings.ToUpper(ref)
	if st.SpecRole == "" {
		return fmt.Errorf("decision: ref=%s answers a question of a spec; this item isn't part of one", ref)
	}
	if src != "user_chat" {
		return fmt.Errorf("decision: ref=%s records the user's answer: source must be user_chat, with their words in text", ref)
	}
	plan := st.SpecPlan
	if st.SpecRole == "part" {
		if _, p, ok := e.specViewOf(st.Project, st.Spec).planFor(st); ok {
			plan = p
		}
	}
	if plan.Question(ref) == nil {
		var ids []string
		for _, q := range plan.Questions {
			ids = append(ids, q.ID)
		}
		return fmt.Errorf("decision: no question %s in the plan (questions: %s); record it first, alone in the plan file's questions: %s", ref, orDash(ids), planFileCall)
	}
	return nil
}

// specGate refuses criteria on a part that an unanswered question blocks.
func (e *Engine) specGate(st *State) string {
	if st.SpecRole != "part" {
		return ""
	}
	v := e.specViewOf(st.Project, st.Spec)
	_, plan, ok := v.planFor(st)
	if !ok {
		return ""
	}
	open := spec.Unanswered(plan, st.SpecPart, v.answered)
	if len(open) == 0 {
		return ""
	}
	q := plan.Question(open[0])
	return fmt.Sprintf("part %s waits on an answer to %s (%s). Ask the user once, in chat, and end your turn; then record their words with ship_record(kind=decision, source=user_chat, ref=%s, text=<their words>). If they say just build it, record that as the answer.", st.SpecPart, q.ID, clip(q.Text, 160), q.ID)
}

// partSection is the "Spec part" block of a part item's briefing.
func (e *Engine) partSection(st *State) string {
	v := e.specViewOf(st.Project, st.Spec)
	src, plan, ok := v.planFor(st)
	if !ok {
		return fmt.Sprintf("Spec part %s of %s: no longer in the plan (it was replanned). Ask the user whether to continue or cancel this item.", st.SpecPart, st.Spec)
	}
	part := plan.Part(st.SpecPart)
	done, review := v.counts(plan)
	var b strings.Builder
	fmt.Fprintf(&b, "Spec part %s of %s (%s): %s\nGoal: %s\n", part.ID, st.Spec, progressFigure(done, review, len(plan.Parts)), part.Title, part.Goal)
	brief := st.oneBuilder() // the rest is in the Builder's task file
	if brief {
		b.WriteString("Its Builder gets the acceptance lines, decisions and design from SHIP: read nothing for it.\n")
	} else if len(part.Accept) > 0 {
		b.WriteString("Acceptance (the spec's words; cover each with a criterion or name it in disclosures):\n")
		for _, a := range part.Accept {
			b.WriteString("- " + a + "\n")
		}
	} else {
		b.WriteString("Acceptance: none quoted in the plan; take it from the sections below.\n")
	}

	// Current line ranges: the file as it is now, matched to the intake's outline by path.
	old := src.outline()
	now, nowErr := readOutline(st.Root, st.Spec)
	var match map[string]spec.Section
	if nowErr == nil {
		match = spec.Match(old, now)
	}
	drift := map[string]string{}
	if nowErr == nil {
		drift = spec.Drift(old, now)
	}
	rng := func(ids []string) string {
		var out []string
		for _, id := range ids {
			s := old.Find(id)
			if s == nil {
				continue
			}
			if nowErr == nil {
				c, ok := match[id]
				if !ok {
					out = append(out, fmt.Sprintf("%s (%s removed)", id, clip(s.Title, 30)))
					continue
				}
				s = &c
			}
			out = append(out, fmt.Sprintf("%s:%d-%d (%s %s)", st.Spec, s.Start, s.End, id, clip(s.Title, 30)))
		}
		return strings.Join(out, " ")
	}
	if !brief {
		fmt.Fprintf(&b, "Read only: %s", rng(part.Sections))
		if len(plan.Context) > 0 {
			fmt.Fprintf(&b, "; shared context: %s", rng(plan.Context))
		}
		b.WriteString("\n")
	}

	// Every decided question of the plan, not only the ones that block this part:
	// the user's answers are the design.
	for _, q := range plan.Questions {
		blocks := false
		for _, x := range q.Blocks {
			blocks = blocks || x == part.ID
		}
		switch n := v.answer(q.ID); {
		case brief && (n != nil || strings.TrimSpace(q.Assume) != ""):
		case n != nil:
			fmt.Fprintf(&b, "%s answered by the user: %s\n", q.ID, clip(n.Text, 160))
		case strings.TrimSpace(q.Assume) != "":
			fmt.Fprintf(&b, "%s (%s): assumed %s\n", q.ID, clip(q.Text, 100), clip(q.Assume, 160))
		case !blocks:
		default:
			fmt.Fprintf(&b, "%s OPEN (%s): ask the user once and end your turn, then ship_record(kind=decision, source=user_chat, ref=%s, text=<their words>). Criteria are refused until then.\n", q.ID, clip(q.Text, 100), q.ID)
		}
	}

	if !brief {
		for _, a := range assumptionLines(plan) {
			fmt.Fprintf(&b, "Assumed by SHIP %s\n", a)
		}
	}
	if f := v.filesFor(st); f != nil && !brief {
		fmt.Fprintf(&b, "Design: %s; plan: %s (read the sections your tasks name).\n", f.Design.Path, f.Plan.Path)
	}

	var changed []string
	for _, id := range append(append([]string{}, part.Sections...), plan.Context...) {
		if d := drift[id]; d != "" {
			changed = append(changed, id+" "+d)
		}
	}
	switch {
	case nowErr != nil:
		fmt.Fprintf(&b, "Spec file: can't be read now (%v); the ranges above are from intake.\n", nowErr)
	case len(changed) > 0:
		fmt.Fprintf(&b, "Spec changed since intake: %s. The ranges above are current; read them again.\n", strings.Join(changed, ", "))
	}
	for _, d := range part.DependsOn {
		if v.status(d).Classify() == spec.Review {
			fmt.Fprintf(&b, "Warning: %s is only ready for review (the owner hasn't accepted it); it may still change.\n", d)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func readOutline(root, path string) (spec.Outline, error) {
	_, abs, err := resolveSpecFile(root, path)
	if err != nil {
		return spec.Outline{}, err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return spec.Outline{}, err
	}
	return spec.Parse(data)
}

// ---------- finish ----------

func partDoneStatus(s string) bool {
	return s == StVerified || s == StChecked || s == StReviewed || s == StException || s == StReadyForReview
}

// specFinish adds spec text to a finish result and returns it ("" for items that aren't
// part of a spec, or an attempt that was refused).
func (e *Engine) specFinish(ctx context.Context, h *handle, res *FinishResult) string {
	st, c := h.st, h.charter
	if st.SpecRole == "" || len(res.Missing) > 0 {
		return ""
	}
	switch st.SpecRole {
	case "intake":
		if res.Status != StAnswered {
			return ""
		}
		res.Spec = e.plannedText(st)
	case "part":
		res.Spec = e.partFinishText(ctx, h, c, res)
	}
	return res.Spec
}

func (e *Engine) plannedText(st *State) string {
	v := e.specViewOf(st.Project, st.Spec)
	plan := st.SpecPlan
	var b strings.Builder
	fmt.Fprintf(&b, "SPEC PLANNED. %s: %d parts, %d questions.\n", st.Spec, len(plan.Parts), len(plan.Questions))
	_, blocked := v.next(plan)
	for _, p := range plan.Parts {
		line := fmt.Sprintf("- %s %s [%s]", p.ID, clip(p.Title, 60), p.Risk)
		if len(p.DependsOn) > 0 {
			line += " after " + strings.Join(p.DependsOn, ",")
		}
		var qs []string
		for _, r := range blocked[p.ID] {
			if strings.HasPrefix(r, "Q") && !strings.Contains(r, " ") {
				qs = append(qs, r)
			}
		}
		if len(qs) > 0 {
			line += "; waits on " + strings.Join(qs, ",")
		}
		if s := v.status(p.ID); s.Item != "" {
			line += "; " + s.Status
		}
		line += "; " + taskCount(p)
		b.WriteString(line + "\n")
	}
	b.WriteString(readyLine(st))
	b.WriteString(removedIntakeFiles(st))
	if n := len(plan.Constraints); n > 0 {
		fmt.Fprintf(&b, "Constraints: %d (every Builder gets them).\n", n)
	}
	if len(plan.DoneChecks) > 0 {
		var ds []string
		for _, d := range plan.DoneChecks {
			ds = append(ds, fmt.Sprintf("%s `%s`", d.Name, clip(d.Command, 60)))
		}
		b.WriteString("Done checks (after the yes they gate every part of this run, once their stack exists; SHIP never edits the charter): " + strings.Join(ds, "; ") + ".\n")
	}
	for _, x := range plan.Parts {
		for _, c := range x.Setup {
			fmt.Fprintf(&b, "Setup %s (runs before the part is built; your yes approves it): `%s`\n", x.ID, clip(c.Command, 100))
		}
		for _, t := range x.Tasks {
			for _, c := range t.Pre {
				fmt.Fprintf(&b, "Pre %s/%s (runs before the task is built; your yes approves it): `%s`\n", x.ID, t.ID, clip(c.Command, 100))
			}
			for _, c := range t.Run {
				fmt.Fprintf(&b, "Run %s/%s (after the task's files are written, before its checks; your yes approves it): `%s`\n", x.ID, t.ID, clip(c.Command, 100))
			}
		}
	}
	if ifs := interfaceOwners(plan); len(ifs) > 0 {
		b.WriteString("Interfaces (owner task): " + strings.Join(ifs, "; ") + ".\n")
	}
	b.WriteString(assetLine(e.runAssets(context.Background(), st.Root, st, plan)))
	if f := floorSummary(plan); f != "" {
		b.WriteString("Floor (preset " + plan.Preset + "): " + f + ".\n")
	}
	if f := st.SpecFiles; f != nil {
		fmt.Fprintf(&b, "Files: %s, %s (to change a part that has no item yet, edit the json block at the end of the plan file).\n", f.Design.Path, f.Plan.Path)
	}
	// A replan that drops a part whose item is already done.
	for _, in := range v.intakes {
		if in.Item == st.Item || in.Status != StAnswered {
			continue
		}
		for _, p := range in.SpecPlan.Parts {
			if plan.Part(p.ID) == nil && v.status(p.ID).Classify() == spec.Done {
				fmt.Fprintf(&b, "Note: %s is done but not in this plan; its item stays as it was.\n", p.ID)
			}
		}
		break
	}
	var open []string
	for _, q := range plan.Questions {
		if strings.TrimSpace(q.Assume) == "" && !v.answered(q.ID) {
			open = append(open, fmt.Sprintf("%s (blocks %s): %s", q.ID, orDash(q.Blocks), clip(q.Text, 120)))
		}
	}
	if len(open) > 0 {
		b.WriteString("Open questions (no assumption, no answer yet):\n- " + strings.Join(open, "\n- ") + "\n")
		b.WriteString("Next: unless you already asked, ask the user these once, in chat, and end your turn. Record an answer on the part it blocks (ship_start(project, spec=" + st.Spec + ", part=Pn), then ship_record(kind=decision, source=user_chat, ref=Qn, text=<their words>)). Then call ship_next(project=" + st.Root + ", spec=" + st.Spec + ").\n")
		return b.String()
	}
	if e.approvedHere(st) {
		fmt.Fprintf(&b, "Next: tell the owner this, and end your turn: \"%s\" ship_next(project=%s, spec=%s) starts the build there, or here if they want to stay.\n", newConversation, st.Root, st.Spec)
		return b.String()
	}
	fmt.Fprintf(&b, "Next: call ship_next(project=%s, spec=%s).\n", st.Root, st.Spec)
	return b.String()
}

func (e *Engine) partFinishText(ctx context.Context, h *handle, c policy.Charter, res *FinishResult) string {
	st := h.st
	v := e.specViewOf(st.Project, st.Spec)
	_, plan, ok := v.planFor(st)
	if !ok {
		return ""
	}
	part := plan.Part(st.SpecPart)
	var b strings.Builder
	if len(part.Accept) > 0 {
		fmt.Fprintf(&b, "Spec part %s acceptance (each must be covered by a criterion or named in disclosures):\n", part.ID)
		for _, a := range part.Accept {
			b.WriteString("- " + clip(a, 300) + "\n")
		}
	}
	done, review := v.counts(plan)
	fmt.Fprintf(&b, "Spec progress: %s.\n", progressFigure(done, review, len(plan.Parts)))
	if partDoneStatus(res.Status) {
		if res.Status == StReadyForReview {
			b.WriteString("This part awaits the owner's review; parts that depend on it may start, with a warning.\n")
		}
		next, blocked := v.next(plan)
		switch {
		case next != "":
			b.WriteString(nextPartBlock(v, plan, next, c))
		case done+review == len(plan.Parts):
			b.WriteString(v.idle(plan, blocked) + "\n")
			b.WriteString(specAudit(v, plan, c, part.ID, res, h.specProblems(ctx, v, plan)))
			b.WriteString(h.writePages(ctx, v, plan) + "\n")
		default:
			b.WriteString(v.idle(plan, blocked) + "\n")
		}
	}
	return b.String()
}

// ---------- project listing and the CLI ----------

// specProgressLines is one line per spec with a plan, for ship_status(project).
func (e *Engine) specProgressLines(pid string) []string {
	paths := map[string]bool{}
	for _, st := range e.projectStates(pid) {
		if st.SpecRole == "intake" && st.Spec != "" {
			paths[st.Spec] = true
		}
	}
	var keys []string
	for p := range paths {
		keys = append(keys, p)
	}
	sort.Strings(keys)
	var out []string
	for _, p := range keys {
		v := e.specViewOf(pid, p)
		open := len(v.intakes) > 0 && !Terminal(v.intakes[0].Status)
		if v.planned == nil {
			if open {
				out = append(out, fmt.Sprintf("spec %s: intake open (%s)", p, v.intakes[0].Item))
			}
			continue
		}
		plan := v.planned.SpecPlan
		done, review := v.counts(plan)
		next, blocked := v.next(plan)
		line := fmt.Sprintf("spec %s: %s", p, progressFigure(done, review, len(plan.Parts)))
		switch {
		case next != "":
			line += "; next " + next
		case done+review == len(plan.Parts):
			line += "; complete"
		}
		if w := waits(plan, blocked); len(w) > 0 {
			line += "; " + firstWords(w, 3)
		}
		if open {
			line += "; replan intake open (" + v.intakes[0].Item + ")"
		}
		out = append(out, line)
	}
	return out
}

// SpecStatus is `ship spec PATH`: the plan's parts with their status.
func (e *Engine) SpecStatus(ctx context.Context, project, path string) (string, error) {
	root, pid, _, err := e.ensureProject(ctx, project, false)
	if err != nil {
		return "", err
	}
	rel, abs, err := resolveSpecFile(root, path)
	if err != nil {
		return "", err
	}
	v := e.specViewOf(pid, rel)
	if v.planned == nil {
		if len(v.intakes) > 0 {
			return fmt.Sprintf("%s: the intake %s is still open; no plan yet.\n", rel, v.intakes[0].Item), nil
		}
		return fmt.Sprintf("%s has no plan yet. In a conversation: /ship build from %s\n", rel, rel), nil
	}
	plan := v.planned.SpecPlan
	done, review := v.counts(plan)
	next, blocked := v.next(plan)
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s (intake %s)\n", rel, progressFigure(done, review, len(plan.Parts)), v.planned.Item)
	for _, p := range plan.Parts {
		s := v.status(p.ID)
		state := "not started"
		if s.Item != "" {
			state = s.Status
		}
		deps := "-"
		if len(p.DependsOn) > 0 {
			deps = strings.Join(p.DependsOn, ",")
		}
		extra := ""
		switch {
		case p.ID == next:
			extra = "  <- next"
		case len(blocked[p.ID]) > 0:
			extra = "  waits: " + strings.Join(blocked[p.ID], ",")
		}
		fmt.Fprintf(&b, "%-4s %-22s %-10s after %-8s %s%s\n", p.ID, state, p.Risk, deps, clip(p.Title, 50), extra)
		if s.Item != "" {
			fmt.Fprintf(&b, "     item %s\n", s.Item)
		}
	}
	for _, q := range plan.Questions {
		state := "OPEN"
		switch n := v.answer(q.ID); {
		case n != nil:
			state = "answered: " + clip(n.Text, 80)
		case strings.TrimSpace(q.Assume) != "":
			state = "assumed: " + clip(q.Assume, 80)
		}
		fmt.Fprintf(&b, "%s %s (blocks %s): %s\n", q.ID, state, orDash(q.Blocks), clip(q.Text, 100))
	}
	if data, err := os.ReadFile(abs); err == nil {
		if now, err := spec.Parse(data); err == nil && now.SHA != v.planned.SpecSrc.SHA {
			var ids []string
			d := spec.Drift(v.planned.SpecSrc.outline(), now)
			for _, s := range v.planned.SpecSrc.Sections {
				if d[s.ID] != "" {
					ids = append(ids, s.ID+" "+d[s.ID])
				}
			}
			fmt.Fprintf(&b, "The file changed since intake: %s. ship_start(spec, replan=true) plans it again.\n", orDash(ids))
		}
	}
	return b.String(), nil
}

var reHeavyCheck = regexp.MustCompile(`(?i)\b(render|generate|export|npm (ci|install)|pnpm install|yarn install|pip install|build:all)\b`)

// heavyChecks names criteria whose check looks like generation or an install.
func heavyChecks(plan spec.Plan) string {
	var ids []string
	for _, p := range plan.Parts {
		for _, t := range p.Tasks {
			for _, c := range t.Criteria {
				if reHeavyCheck.MatchString(c.Check) {
					ids = append(ids, p.ID+"/"+t.ID+"/"+c.ID)
				}
			}
		}
	}
	if len(ids) > 4 {
		ids = ids[:4]
	}
	return strings.Join(ids, ", ")
}
