package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/ids"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/runner"
	"github.com/iD024/ship/internal/secrets"
	"github.com/iD024/ship/internal/snapshot"
	"github.com/iD024/ship/internal/spec"
)

// Modes available (design and review since M2).
var Modes = map[string]bool{"answer": true, "build": true, "debug": true, "design": true, "review": true}

// ---------- start / resume ----------

// StartInput starts a new item or resumes one.
type StartInput struct {
	Project  string      `json:"project"`
	Request  string      `json:"request"`
	Mode     string      `json:"mode"`
	Risk     string      `json:"risk"`
	Reason   string      `json:"reason"`
	Criteria []Criterion `json:"criteria,omitempty"`
	Plan     []Step      `json:"plan,omitempty"`
	Item     string      `json:"item,omitempty"`
	Continue bool        `json:"continue,omitempty"`
	Takeover bool        `json:"takeover,omitempty"`
	Base     string      `json:"base,omitempty"` // review mode: the ref to compare with
	// 0.3.4: build from a spec file. Spec is a path in the project; Part names one part of
	// its plan; Replan opens a new intake for a spec that already has a plan.
	Spec   string `json:"spec,omitempty"`
	Part   string `json:"part,omitempty"`
	Replan bool   `json:"replan,omitempty"`

	meta *specMeta // set by the engine for spec items, never by a client
}

// Start creates or resumes a work item and returns its briefing.
func (e *Engine) Start(ctx context.Context, in StartInput) (string, error) {
	if in.Spec != "" && in.Item == "" && !in.Continue {
		return e.startSpec(ctx, in)
	}
	if in.Part != "" || in.Replan {
		return "", errors.New("part and replan go with spec=PATH")
	}
	mode := strings.ToLower(in.Mode)
	writable := in.Item == "" && !in.Continue && Modes[mode] && !readOnly(mode)
	root, pid, created, err := e.ensureProject(ctx, in.Project, writable)
	if err != nil {
		return "", err
	}
	if in.Item != "" || in.Continue {
		item := in.Item
		if item == "" {
			items, _ := e.ListItems(pid)
			for _, it := range items {
				if !Terminal(it.Status) {
					item = it.Item
					if it.Status == StReadyForReview {
						// A spec part waiting for the owner counts as done for its dependents:
						// start the next ready part instead.
						if out, ok, err := e.continueAfterReview(ctx, in, pid, item); ok || err != nil {
							return out, err
						}
					}
					break
				}
			}
			if item == "" {
				if out, ok, err := e.continueSpec(ctx, in, pid); ok || err != nil {
					return out, err
				}
				return "", errors.New("no open item in this project to continue; start a new one with request, mode, risk and reason")
			}
		}
		return e.resume(ctx, item, in.Takeover)
	}
	return e.create(ctx, in, root, pid, created)
}

// create makes a new item (the part of Start after the project is known) and returns
// its briefing.
func (e *Engine) create(ctx context.Context, in StartInput, root, pid string, created []string) (string, error) {
	var err error
	if strings.TrimSpace(in.Request) == "" {
		return "", errors.New("request is required (the user's words)")
	}
	in.Mode, in.Risk = strings.ToLower(in.Mode), strings.ToLower(in.Risk)
	if !Modes[in.Mode] {
		return "", fmt.Errorf("mode must be answer, build, debug, design or review; got %q", in.Mode)
	}
	if !policy.ValidRisk(in.Risk) {
		return "", fmt.Errorf("risk must be routine, standard or sensitive; got %q", in.Risk)
	}
	if strings.TrimSpace(in.Reason) == "" {
		return "", errors.New("reason is required: one line on why this mode and risk")
	}
	var reviewBase, reviewBaseTree string
	if in.Mode == "review" {
		if reviewBase, reviewBaseTree, err = resolveBase(ctx, root, in.Base); err != nil {
			return "", err
		}
		reviewBase = strings.TrimSpace(in.Base) + " (" + shortID(reviewBase) + ")"
	}
	item := ids.New("it")
	dir := e.itemDir(pid, item)
	if err := fsx.MkdirPrivate(dir); err != nil {
		return "", err
	}
	h := &handle{e: e, pid: pid}
	h.log, err = openLog(dir, item, e)
	if err != nil {
		return "", err
	}
	w, _, err := h.log.Acquire(e.Session, e.Actor, e.PID, e.LeaseTTL, false)
	if err != nil {
		return "", err
	}
	h.w, h.writer = w, true
	var exists bool
	h.charter, exists, err = policy.Load(root)
	if err != nil {
		return "", err
	}
	base := h.charter
	if exists {
		base, err = e.projectBaseline(ctx, pid, root, h.charter, slices.Contains(created, ".ship/charter.json"))
	}
	if err != nil {
		return "", err
	}
	h.policyPending = h.charter.RequiresApproval(base)
	snap, err := snapshot.Compute(ctx, root, h.charter.ExtraInputs, h.charter.Scratch, e.tmpDir())
	if err != nil {
		return "", err
	}
	p := startedPayload{Charter: &base, Request: in.Request, Mode: in.Mode, Risk: in.Risk, Reason: in.Reason, Root: root, Project: pid,
		BaseCommit: snapshot.HeadCommit(ctx, root), BaseTree: snap.Tree, Snapshot: snap.ID, ReviewBase: reviewBase, ReviewBaseTree: reviewBaseTree}
	// M2.7: likely files for a fresh Answer, Build or Debug item (never on resume, where
	// the handoff leads). A map failure is a note, never an error.
	var mapText string
	if m := in.meta; m != nil {
		p.Spec, p.SpecRole, p.SpecPart, p.SpecIntake = m.path, m.role, m.part, m.intake
		p.SpecFresh = m.fresh
	}
	if (in.Mode == "answer" || in.Mode == "build" || in.Mode == "debug") && (in.meta == nil || in.meta.role != "intake") {
		m := likelyFiles(ctx, root, in.Request, h.charter.Scratch)
		p.MapSource, p.Map, mapText = m.Source, candidatePaths(m), m.Render()
	}
	role := ""
	if in.meta != nil {
		role = in.meta.role
	}
	p.Skills = skillsFor(&State{Mode: in.Mode, Criteria: in.Criteria, SpecRole: role}, p.Map)
	if _, err := h.log.Append(w, "item_started", snap.ID, p); err != nil {
		return "", err
	}
	h.guard = e.GuardStatus(root)
	if err := h.reload(); err != nil {
		return "", err
	}
	if m := in.meta; m != nil && m.role != "" {
		if m.src != nil {
			if err := h.append("spec_source", snap.ID, m.src); err != nil {
				return "", err
			}
		}
		if m.run == "" {
			m.run = item
		}
		if err := h.append("spec_run", "", map[string]string{"run": m.run}); err != nil {
			return "", err
		}
		if m.role == "part" && len(m.runChecks) > 0 {
			if err := h.append("run_checks", "", map[string]any{"checks": m.runChecks}); err != nil {
				return "", err
			}
		}
		for _, old := range m.supersede {
			if err := e.cancelItem(old, "superseded by run "+m.run); err != nil {
				return "", err
			}
		}
	}
	if in.Mode == "review" {
		if err := h.riskFloor(ctx, snap); err != nil {
			return "", err
		}
	}
	if len(in.Criteria) > 0 && in.Mode != "answer" && in.Mode != "review" {
		if err := h.recordCriteria(in.Criteria); err != nil {
			return "", err
		}
	}
	if len(in.Plan) > 0 && in.Mode != "answer" && in.Mode != "review" {
		if err := h.recordPlan(in.Plan); err != nil {
			return "", err
		}
	}
	loaded := ""
	if in.meta != nil && in.meta.role == "part" {
		loaded = e.loadPartTasks(ctx, h)
	}
	h.writeHandoff()
	extra := []string{ledgerLine(h.st)}
	if len(created) > 0 {
		extra = append(extra, fmt.Sprintf("Created %s (first SHIP use in this repo). Tell the user; they may want to commit them and edit done_checks.", strings.Join(created, ", ")))
	}
	if line := skillsLine(root, h.st.Skills); line != "" {
		extra = append(extra, line)
	}
	if mapText != "" {
		extra = append(extra, mapText)
	}
	if others := e.recentOpen(pid, item, in.Request); others != "" {
		extra = append(extra, others)
	}
	if line := reviewOffLine(in.Mode, h.charter); line != "" {
		extra = append(extra, line)
	}
	if pin := e.ReviewerPinNote(root); pin != "" && in.Risk != "routine" {
		extra = append(extra, pin)
	}
	switch line := crewLine(root, in.Mode, h.charter); {
	case loaded != "":
	case in.meta != nil && in.meta.role == "part":
		if line = partCrewLine(root, h.charter); line != "" {
			extra = append(extra, line)
		}
	case line != "":
		extra = append(extra, line)
	}
	if in.meta != nil {
		extra = append(extra, in.meta.extra...)
	}
	extra = append(extra, e.specExtras(h.st)...)
	if loaded != "" {
		extra = append(extra, loaded)
	}
	return e.briefing(h.st, h.charter, snap.ID, extra) + h.warning(), nil
}

func openLog(dir, item string, e *Engine) (*recordLog, error) {
	lg, err := recordOpen(dir, item)
	if err != nil {
		return nil, err
	}
	lg.Now = e.Now
	return lg, nil
}

// resume takes the lease, reconciles the tree with the record and returns the briefing.
func (e *Engine) resume(ctx context.Context, item string, takeover bool) (string, error) {
	release, err := e.begin(item, "ship_start")
	if err != nil {
		return "", err
	}
	defer release()
	h, err := e.open(item, true, takeover)
	if err != nil {
		return "", err
	}
	if Terminal(h.st.Status) {
		h.writeHandoff()
		return e.briefing(h.st, h.charter, "", []string{"This item is finished (" + h.st.Status + "). Start a new item for new work."}) + h.warning(), nil
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return "", err
	}
	rec := Reconcile{Snapshot: snap.ID, Tree: snap.Tree, Takeover: h.took, EnvChanged: reviewEnvChanged(h.st, h.charter)}
	// Previous snapshot: the latest evidence's, else the start snapshot.
	prevTree := h.st.StartTree
	rec.PrevSnapshot = h.st.StartSnapshot
	if n := len(h.st.Runs); n > 0 {
		prevTree, rec.PrevSnapshot = h.st.Runs[n-1].Tree, h.st.Runs[n-1].Snapshot
	}
	if rec.PrevSnapshot != snap.ID {
		rec.Changed, err = snapshot.ChangedFiles(ctx, h.st.Root, prevTree, snap.Tree)
		if err != nil {
			return "", fmt.Errorf("cannot reconcile saved tree: %w", err)
		}
	}
	for _, r := range h.st.Runs {
		if evidence.IsPass(r) && r.Snapshot != snap.ID {
			rec.StaleEvidence = append(rec.StaleEvidence, r.ID)
		}
	}
	// Runs started by a session that is gone: stop their process groups.
	for _, o := range h.st.Open {
		if o.Session == e.Session && fsx.Alive(o.PID, o.PIDStart) {
			continue
		}
		if o.PGID > 0 && fsx.Alive(o.PID, o.PIDStart) {
			runner.KillGroup(o.PGID, 2*time.Second)
		}
		rec.KilledOrphans = append(rec.KilledOrphans, o.RunID)
		if err := h.append("run_finished", "", map[string]any{"run_id": o.RunID, "abandoned": true}); err != nil {
			return "", err
		}
	}
	if err := h.riskFloor(ctx, snap); err != nil {
		return "", err
	}
	if err := h.append("reconciled", snap.ID, rec); err != nil {
		return "", err
	}
	var extra []string
	if line := skillsLine(h.st.Root, skillsFor(h.st, h.st.Map)); line != "" {
		extra = append(extra, line)
	}
	extra = append(extra, e.specExtras(h.st)...)
	if loaded := e.loadPartTasks(ctx, h); loaded != "" {
		extra = append(extra, loaded)
	}
	return e.briefing(h.st, h.charter, snap.ID, extra) + h.warning(), nil
}

// ---------- record ----------

// RecordInput records plan, criteria, decisions and notes.
type RecordInput struct {
	Item     string      `json:"item"`
	Kind     string      `json:"kind"`
	Text     string      `json:"text,omitempty"`
	Source   string      `json:"source,omitempty"`
	Criteria []Criterion `json:"criteria,omitempty"`
	Steps    []Step      `json:"steps,omitempty"`
	// M3: a task plan, with the criteria (kind=criteria) or alone (kind=plan).
	Tasks  []Task `json:"tasks,omitempty"`
	StepID string `json:"step_id,omitempty"`
	Status string `json:"status,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Risk   string `json:"risk,omitempty"`
	// M2: for kind=finding, the finding id and the Lead's resolution.
	Ref        string `json:"ref,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	// 0.3.4: kind=spec on an intake item. Parts and Questions are checked by the engine,
	// which names the exact format when they are wrong.
	Parts     json.RawMessage `json:"parts,omitempty"`
	Context   []string        `json:"context,omitempty"`
	Questions json.RawMessage `json:"questions,omitempty"`
	// 0.3.5: global constraints and proposed done checks of a spec plan (kind=spec or
	// kind=plan on an intake). DoneChecks is checked by the engine like Parts.
	Constraints []string        `json:"constraints,omitempty"`
	DoneChecks  json.RawMessage `json:"done_checks,omitempty"`
	// 0.3.6: kind=gap on an intake (Gaps), and the acceptance lines only a person can
	// judge (kind=spec, Manual).
	Gaps   json.RawMessage `json:"gaps,omitempty"`
	Manual []int           `json:"manual,omitempty"`
	// M36: a project-relative JSON file holding the payload fields above (see loadRecordFile).
	File string `json:"file,omitempty"`
}

// recordFileKinds are the kinds whose payload may come from file=.
var recordFileKinds = map[string]string{
	"spec":     `{"parts":[{"id":"P1","title":"Cart","goal":"Add items","sections":["S3"]}],"questions":[]}`,
	"design":   `{"text":"# Design\n..."}`,
	"plan":     `{"tasks":[{"id":"T1","title":"Do it","criteria":["AC1"],"writes":["src/**"]}],"criteria":[{"id":"AC1","expect":"it works","check":"go test ./..."}]}`,
	"criteria": `{"criteria":[{"id":"AC1","expect":"it works","check":"go test ./..."}]}`,
	"gap":      `{"gaps":[{"id":"G1","line":2,"kind":"state","text":"empty cart","recommended":"show a hint","changes_build":false}]}`,
}

const maxRecordFile = 256 * 1024

// loadRecordFile fills the empty payload fields of in from the JSON file in.File, so the
// handlers see exactly what an inline call would give them. Item, kind and any inline
// field win over the file.
func loadRecordFile(root string, in *RecordInput) error {
	example, ok := recordFileKinds[in.Kind]
	if !ok {
		return fmt.Errorf("file=: not supported for kind=%s (use it with spec, design, plan, criteria or gap)", in.Kind)
	}
	const rule = "file=%q: the path must be a file inside the repo (no absolute path, no .., no symlink out), at most 256 KB"
	if filepath.IsAbs(in.File) {
		return fmt.Errorf(rule, in.File)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(filepath.Join(realRoot, in.File))
	if err != nil {
		return fmt.Errorf("file=%q: cannot read it; write it with write_file first", in.File)
	}
	if rel, err := filepath.Rel(realRoot, real); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf(rule, in.File)
	}
	if fi, err := os.Stat(real); err != nil || !fi.Mode().IsRegular() || fi.Size() > maxRecordFile {
		return fmt.Errorf(rule, in.File)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return fmt.Errorf("file=%q: %v", in.File, err)
	}
	var f RecordInput
	if err := json.Unmarshal(data, &f); err != nil {
		off := int64(0)
		var se *json.SyntaxError
		var te *json.UnmarshalTypeError
		switch {
		case errors.As(err, &se):
			off = se.Offset
		case errors.As(err, &te):
			off = te.Offset
		}
		off = min(max(off, 1), int64(len(data)))
		head := string(data[:off])
		line := 1 + strings.Count(head, "\n")
		col := int(off) - strings.LastIndex(head, "\n")
		return fmt.Errorf("file=%q is not valid for kind=%s: %v (line %d, column %d). Example: %s", in.File, in.Kind, err, line, col, example)
	}
	if in.Text == "" {
		in.Text = f.Text
	}
	if len(in.Criteria) == 0 {
		in.Criteria = f.Criteria
	}
	if len(in.Steps) == 0 {
		in.Steps = f.Steps
	}
	if len(in.Tasks) == 0 {
		in.Tasks = f.Tasks
	}
	if len(in.Parts) == 0 {
		in.Parts = f.Parts
	}
	if len(in.Context) == 0 {
		in.Context = f.Context
	}
	if len(in.Questions) == 0 {
		in.Questions = f.Questions
	}
	if len(in.Constraints) == 0 {
		in.Constraints = f.Constraints
	}
	if len(in.DoneChecks) == 0 {
		in.DoneChecks = f.DoneChecks
	}
	if len(in.Gaps) == 0 {
		in.Gaps = f.Gaps
	}
	if len(in.Manual) == 0 {
		in.Manual = f.Manual
	}
	return nil
}

var reCritID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,15}$`)

func (h *handle) recordCriteria(cs []Criterion) error {
	for i := range cs {
		c := &cs[i]
		if c.ID == "" {
			c.ID = fmt.Sprintf("AC%d", len(h.st.Criteria)+i+1)
		}
		if !reCritID.MatchString(c.ID) {
			return fmt.Errorf("criterion id %q: use short ids like AC1", c.ID)
		}
		if strings.TrimSpace(c.Expect) == "" || strings.TrimSpace(c.Check) == "" {
			return fmt.Errorf("criterion %s needs expect (what must be true) and check (the command that proves it)", c.ID)
		}

		if c.Cwd == "" {
			c.Cwd = "."
		}
	}
	return h.append("criteria", "", map[string]any{"criteria": cs})
}

func (h *handle) recordPlan(steps []Step) error {
	for i := range steps {
		if steps[i].ID == "" {
			steps[i].ID = fmt.Sprintf("S%d", i+1)
		}
		if steps[i].Status == "" {
			steps[i].Status = "todo"
		}
	}
	return h.append("plan", "", map[string]any{"steps": steps})
}

// Record appends a plan, criteria, step, decision, blocker, unblock, lesson, dead_end, note, mode or risk event.
func (e *Engine) Record(ctx context.Context, in RecordInput) (string, error) {
	release, err := e.begin(in.Item, "ship_record")
	if err != nil {
		return "", err
	}
	defer release()
	h, err := e.open(in.Item, true, false)
	if err != nil {
		return "", err
	}
	if Terminal(h.st.Status) && !(in.Kind == "lesson" && h.st.SpecRole == "intake") { // 0.3.6: lessons follow the final report
		return "", fmt.Errorf("item is %s; start a new item", h.st.Status)
	}
	if in.File != "" {
		if err := loadRecordFile(h.st.Root, &in); err != nil {
			return "", err
		}
	}
	text := strings.TrimSpace(in.Text)
	planText := ""
	switch in.Kind {
	case "criteria":
		if h.st.Mode == "review" {
			return "", errors.New("review mode has no acceptance criteria; the Reviewer's findings are its result")
		}
		if h.st.SpecRole == "intake" {
			return "", errors.New("a spec intake has no criteria; record the plan with ship_record(kind=spec), then ship_finish")
		}
		if msg := e.specGate(h.st); msg != "" {
			return "", errors.New("criteria: " + msg)
		}
		if len(in.Criteria) == 0 {
			return "", errors.New("criteria: give a list of {id, expect, check, expect_red}")
		}
		if len(in.Tasks) > 0 && len(in.Steps) > 0 {
			return "", errors.New("criteria: give tasks or steps, not both (each task becomes a plan step)")
		}
		var lay *planResult
		if len(in.Tasks) > 0 {
			// Validate the plan against the criteria as they will stand, before anything
			// is recorded, so a refused plan records nothing.
			if lay, err = h.layoutTasks(ctx, in.Tasks, mergeCriteria(h.st.Criteria, in.Criteria)); err != nil {
				return "", err
			}
		}
		first := len(h.st.Criteria) == 0
		if err = h.recordCriteria(in.Criteria); err == nil && len(in.Steps) > 0 {
			err = h.recordPlan(in.Steps)
		}
		if err == nil && lay != nil {
			err = h.recordTasks(lay)
			planText = lay.text
		}
		// 0.3.2: an item built by the Lead alone gets the builder brief once, here, and
		// nowhere else. A crew's Builders get it in their packets instead.
		if err == nil && first && h.charter.BriefOn() && (h.st.Mode == "build" || h.st.Mode == "debug") && (lay == nil || !lay.crew) {
			if planText != "" {
				planText += "\n"
			}
			planText += "Build it yourself with this brief:\n" + strings.TrimRight(string(assets.Brief), "\n")
		}
	case "spec":
		planText, err = e.recordSpec(ctx, h, in)
	case "gap":
		planText, err = e.recordGaps(h, in)
	case "plan":
		if h.st.SpecRole == "intake" {
			// 0.3.5: on an intake kind=plan is the spec handler: parts carry their tasks.
			if len(in.Tasks) > 0 || len(in.Steps) > 0 {
				return "", errors.New("a spec intake plans parts with their tasks inside: ship_record(kind=plan, parts=[{…, tasks:[…]}]), then ship_finish")
			}
			planText, err = e.recordSpec(ctx, h, in)
			break
		}
		switch {
		case len(in.Tasks) > 0 && len(in.Steps) > 0:
			return "", errors.New("plan: give tasks or steps, not both (each task becomes a plan step)")
		case len(in.Tasks) > 0:
			var lay *planResult
			if lay, err = h.layoutTasks(ctx, in.Tasks, h.st.Criteria); err != nil {
				return "", err
			}
			err = h.recordTasks(lay)
			planText = lay.text
		case len(in.Steps) == 0:
			return "", errors.New("plan: give steps [{id, title}] or tasks [{id, title, criteria, writes, depends_on}]")
		default:
			err = h.recordPlan(in.Steps)
		}
	case "step":
		if in.StepID == "" || !map[string]bool{"todo": true, "doing": true, "done": true, "skipped": true}[in.Status] {
			return "", errors.New("step: give step_id and status (todo|doing|done|skipped)")
		}
		err = h.append("step", "", Step{ID: in.StepID, Status: in.Status})
	case "decision":
		src := in.Source
		if src != "user_chat" && src != "lead" {
			return "", errors.New("decision: source must be user_chat (the user's own words, quoted verbatim in text) or lead (your own call)")
		}
		if text == "" {
			return "", errors.New("decision: text is required")
		}
		payload := map[string]string{"text": text, "source": src}
		if ref := strings.TrimSpace(in.Ref); ref != "" {
			if err = e.checkQuestionRef(h.st, ref, src); err != nil {
				return "", err
			}
			if up := strings.ToUpper(ref); spec.ValidQuestionID(up) {
				payload["ref"] = up
			} else if reFloorID.MatchString(ref) && h.st.SpecRole == "intake" && src == "user_chat" {
				payload["ref"] = ref // the owner skips a preset floor item
			}
		}
		err = h.append("decision", "", payload)
	case "blocker", "lesson", "dead_end", "note":
		if text == "" {
			return "", fmt.Errorf("%s: text is required", in.Kind)
		}
		if in.Kind == "lesson" && h.st.SpecRole == "intake" {
			if err = h.keepLesson(text); err != nil {
				return "", err
			}
		}
		err = h.append(in.Kind, "", map[string]string{"text": text, "source": "lead"})
	case "unblock":
		if len(h.st.OpenBlockers()) == 0 {
			return "", errors.New("there is no open blocker")
		}
		if text == "" {
			return "", errors.New("unblock: say what resolved it")
		}
		err = h.append("unblocked", "", map[string]string{"text": text, "source": "lead"})
	case "mode":
		m := strings.ToLower(in.Mode)
		if !Modes[m] || text == "" {
			return "", errors.New("mode: give mode (answer|build|debug|design) and text (why)")
		}
		if h.st.SpecRole == "intake" {
			return "", errors.New("mode: a spec intake stays read-only; finish it, then start the parts")
		}
		if p := h.modeChangeProblem(m); p != "" {
			return "", errors.New("mode: " + p)
		}
		payload := map[string]any{"mode": m, "reason": text}
		if h.st.Mode == "answer" && !readOnly(m) {
			_, pid, created, err := e.ensureProject(ctx, h.st.Root, true)
			if err != nil {
				return "", err
			}
			if pid != h.pid {
				return "", errors.New("project identity changed")
			}
			c, _, err := policy.Load(h.st.Root)
			if err != nil {
				return "", err
			}
			base, err := e.projectBaseline(ctx, pid, h.st.Root, c, slices.Contains(created, ".ship/charter.json"))
			if err != nil {
				return "", err
			}
			h.charter = c
			h.policyPending = c.RequiresApproval(base)
			payload["charter"] = base
		}
		err = h.append("mode", "", payload)
	case "design":
		if h.st.SpecRole == "intake" {
			planText, err = e.recordSpecDesign(h, text)
			break
		}
		err = h.recordDesign(text)
	case "design_approval":
		err = h.recordDesignApproval(ctx, text, in.Source)
	case "finding":
		err = h.recordFinding(strings.TrimSpace(in.Ref), strings.ToLower(in.Resolution), text)
	case "risk":
		r := strings.ToLower(in.Risk)
		if !policy.ValidRisk(r) || text == "" {
			return "", errors.New("risk: give risk and text (why)")
		}
		if !policy.Higher(r, h.st.Risk) {
			return "", errors.New("agents can only raise risk; only the user can lower it (ship decide <item> lower-risk <risk>)")
		}
		err = h.append("risk_raised", "", map[string]any{"risk": r, "reason": text})
	default:
		return "", fmt.Errorf("unknown kind %q (criteria, plan, step, decision, blocker, unblock, lesson, dead_end, note, mode, risk, design, design_approval, finding, spec, gap)", in.Kind)
	}
	if err != nil {
		return "", err
	}
	if planText != "" {
		planText += "\n"
	}
	return "Recorded " + in.Kind + ".\n" + planText + "Next: " + NextAction(h.st, h.charter, "") + h.warning(), nil
}

// ---------- run ----------

// RunInput is one command for the engine to run.
type RunInput struct {
	Item      string `json:"item"`
	Command   string `json:"command"`
	Cwd       string `json:"cwd,omitempty"`
	Purpose   string `json:"purpose,omitempty"` // red | green | check | explore
	Criterion string `json:"criterion,omitempty"`
	TimeoutS  int    `json:"timeout_s,omitempty"`
	IdleS     int    `json:"idle_s,omitempty"`
	Approval  string `json:"approval,omitempty"`
}

// RunOutput is what the agent sees.
type RunOutput struct {
	RunID    string          `json:"run_id"`
	Evidence evidence.Record `json:"evidence"`
	Notes    []string        `json:"notes,omitempty"`
	Tail     string          `json:"tail"`
	Next     string          `json:"next"`
	Refused  string          `json:"refused,omitempty"`
}

var purposes = map[string]bool{"red": true, "green": true, "check": true, "explore": true, "done": true}

var reInstaller = regexp.MustCompile(`(?:^|[;&|]\s*)(?:(?:npm|pnpm|bun)\s+(?:install|i|ci|add)\b|yarn(?:\s+(?:add|install)\b|\s*$)|pip3?\s+install\b|python3?\s+-m\s+pip\s+install\b|go\s+get\b|cargo\s+add\b|uv\s+(?:add|pip\s+install)\b)`)

// usageLine returns the first line of output that starts a usage message, or "".
func usageLine(out string) string {
	for _, l := range strings.Split(out, "\n") {
		t := strings.TrimSpace(l)
		if low := strings.ToLower(t); strings.HasPrefix(low, "usage:") || strings.HasPrefix(low, "error: unknown option") || strings.HasPrefix(low, "unknown flag") {
			return t
		}
	}
	return ""
}

var reUnrecognized = regexp.MustCompile(`(?m)error: unrecognized arguments?: (.+)$`)

// argHint spells out an argparse-style rejection (M2.8): which positional arguments the
// usage line takes and which ones it refused, so the retry covers every path instead of
// silently dropping the extras.
func argHint(usage, out string) string {
	m := reUnrecognized.FindStringSubmatch(out)
	if m == nil {
		return ""
	}
	var pos []string
	f := strings.Fields(usage)
	for i := 2; i < len(f); i++ { // "usage:", program, then arguments
		t := f[i]
		if strings.HasPrefix(t, "[") || strings.HasPrefix(t, "-") || strings.HasSuffix(t, "]") || strings.HasSuffix(t, ")") || t == "..." {
			continue
		}
		pos = append(pos, t)
	}
	if len(pos) == 0 || strings.Contains(usage, "...") {
		return fmt.Sprintf(" It refused: %s.", clip(strings.TrimSpace(m[1]), 120))
	}
	return fmt.Sprintf(" It takes %d positional argument(s) (%s) and refused: %s. Run it once for each of those paths (separate ship_run calls) or give it a directory if it accepts one; don't drop them.",
		len(pos), strings.Join(pos, " "), clip(strings.TrimSpace(m[1]), 120))
}

// Run runs a command under the item's lease and records evidence. onStart (optional)
// receives the run id as soon as the process starts.
func (e *Engine) Run(ctx context.Context, in RunInput, onStart func(runID string)) (*RunOutput, error) {
	release, err := e.begin(in.Item, "a running command")
	if err != nil {
		return nil, err
	}
	defer release()
	h, err := e.open(in.Item, true, false)
	if err != nil {
		return nil, err
	}
	if Terminal(h.st.Status) {
		return nil, fmt.Errorf("item is %s; start a new item", h.st.Status)
	}
	if in.Purpose == "" {
		in.Purpose = "check"
	}
	if !purposes[in.Purpose] {
		return nil, fmt.Errorf("purpose must be red, green, check or explore; got %q", in.Purpose)
	}
	cmd := in.Command
	if strings.TrimSpace(cmd) == "" {
		return nil, errors.New("command is required")
	}
	if strings.EqualFold(in.Criterion, AllCriteria) {
		return nil, errors.New("criterion=all runs every criterion's own check: leave the command out (ship_run(criterion=all)), or name one criterion")
	}
	if (in.Purpose == "red" || in.Purpose == "green") && in.Criterion == "" {
		return nil, errors.New("red and green runs need criterion (e.g. AC1)")
	}
	var crit *Criterion
	if in.Criterion != "" {
		for i := range h.st.Criteria {
			if h.st.Criteria[i].ID == in.Criterion {
				crit = &h.st.Criteria[i]
			}
		}
		if crit == nil {
			return nil, fmt.Errorf("unknown criterion %s; record it first with ship_record(kind=criteria)", in.Criterion)
		}
		if in.Cwd == "" {
			in.Cwd = crit.Cwd
		}
	}
	if in.Cwd == "" {
		in.Cwd = "."
	}
	dir, rel, err := within(h.st.Root, in.Cwd)
	if err != nil {
		return nil, err
	}
	out, err := h.execute(ctx, cmd, dir, rel, in, crit, onStart)
	if out != nil && h.handoffErr != nil {
		out.Notes = append(out.Notes, strings.TrimPrefix(h.warning(), "\n"))
	}
	return out, err
}

func within(root, cwd string) (abs, rel string, err error) {
	abs = cwd
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, cwd)
	}
	abs = filepath.Clean(abs)
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", "", fmt.Errorf("cwd %s: %v", cwd, err)
	}
	rroot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", err
	}
	rel, err = filepath.Rel(rroot, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", "", fmt.Errorf("cwd %s is outside the repository", cwd)
	}
	return real, rel, nil
}

func (h *handle) authorize(cmd, rel, approval string) (string, error) {
	if h.policyPending {
		return policyMessage(h.st.Item), nil
	}
	if strings.TrimSpace(cmd) == "" {
		return "Empty check command.", nil
	}
	class, why := policy.ClassifyCommand(cmd)
	if class == policy.LongRunning || (class != policy.Allowed && strings.TrimSpace(approval) == "") {
		err := h.append("run_refused", "", map[string]string{"command": cmd, "class": class, "why": why})
		if class == policy.LongRunning {
			return fmt.Sprintf("Refused: %s never ends on its own (%s). Run a finite variant.", cmd, why), err
		}
		return fmt.Sprintf("Refused: this command %s (%s). Ask the user. Only if they approve, call ship_run again with approval set to their exact words.", why, class), err
	}
	b := h.charter.Budgets
	if len(h.st.Runs) >= h.st.runLimit(b.MaxRuns) {
		if !hasBudgetRef(h.st, "max_runs") || h.decidedAfter("extend-budget", lastBudgetSeq(h.st, "max_runs")) {
			if err := h.append("budget_hit", "", map[string]string{"text": "run budget exhausted", "ref": "max_runs"}); err != nil {
				return "", err
			}
			if err := h.append("blocker", "", map[string]string{"text": "Run budget used up. Ask the user whether to extend it.", "source": "engine", "ref": "max_runs"}); err != nil {
				return "", err
			}
		}
		return "Refused: the item's run budget is used up. Ask the user whether to continue.", nil
	}
	key := evidence.CommandKey(cmd, rel)
	streak, sig := sameFailureStreak(h.st, key)
	if streak >= b.MaxSameFailure && !h.changedApproachAfter(h.st.RunSeq[h.st.Runs[len(h.st.Runs)-1].ID]) {
		if !hasBudgetRef(h.st, "loop:"+sig) {
			if err := h.append("budget_hit", "", map[string]string{"text": fmt.Sprintf("same failure %d times: %s", streak, cmd), "ref": "loop:" + sig}); err != nil {
				return "", err
			}
		}
		return fmt.Sprintf("Refused: %s failed the same way %d times in a row. Record a dead_end and change approach, or ask the user.", cmd, streak), nil
	}
	if class != policy.Allowed {
		return "", h.append("decision", "", map[string]string{"text": approval, "source": "user_chat", "ref": "approve:" + cmd})
	}
	return "", nil
}

func (s *State) runLimit(base int) int {
	limit := base
	for _, n := range s.Notes {
		if n.Kind == "decision" && n.Actor == "user" && n.Ref == "extend-budget" {
			limit += base
		}
	}
	return limit
}

func lastBudgetSeq(s *State, ref string) int {
	seq := 0
	for _, n := range s.BudgetHits {
		if n.Ref == ref {
			seq = n.Seq
		}
	}
	return seq
}

func hasBudgetRef(s *State, ref string) bool { return lastBudgetSeq(s, ref) > 0 }

func (h *handle) decidedAfter(ref string, seq int) bool {
	for _, n := range h.st.Notes {
		if n.Kind == "decision" && n.Ref == ref && n.Seq > seq {
			return true
		}
	}
	return false
}

func (h *handle) changedApproachAfter(seq int) bool {
	for _, n := range h.st.Notes {
		if (n.Kind == "dead_end" || n.Kind == "decision") && n.Seq > seq {
			return true
		}
	}
	return false
}

// sameFailureStreak counts trailing runs of the same command that failed with one signature.
func sameFailureStreak(s *State, key string) (int, string) {
	streak, sig := 0, ""
	for i := len(s.Runs) - 1; i >= 0; i-- {
		r := s.Runs[i]
		if r.CommandKey != key {
			continue
		}
		if r.Verdict == evidence.Pass || r.Signature == "" {
			break
		}
		if sig == "" {
			sig = r.Signature
		}
		if r.Signature != sig {
			break
		}
		streak++
	}
	return streak, sig
}

// withSession hands this session to a command, so `ship record` and the other CLI
// fallbacks run through ship_run write as the session that holds the lease instead of
// being refused by it (0.3.5). The session id is not part of a run's environment id.
func withSession(env []string, session string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "SHIP_SESSION=") {
			out = append(out, kv)
		}
	}
	if session == "" {
		return out
	}
	return append(out, "SHIP_SESSION="+session)
}

func (h *handle) execute(ctx context.Context, cmd, dir, rel string, in RunInput, crit *Criterion, onStart func(string)) (*RunOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if refused, err := h.authorize(cmd, rel, in.Approval); err != nil {
		return nil, err
	} else if refused != "" {
		return &RunOutput{Refused: refused, Next: refused}, nil
	}
	b := h.charter.Budgets
	timeout := time.Duration(min(b.DefaultTimeoutS, b.MaxTimeoutS)) * time.Second
	if in.TimeoutS > 0 {
		timeout = time.Duration(min(in.TimeoutS, b.MaxTimeoutS)) * time.Second
	}
	idle := time.Duration(b.IdleTimeoutS) * time.Second
	if in.IdleS > 0 {
		idle = time.Duration(in.IdleS) * time.Second
	}
	before, err := h.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	env := os.Environ()
	envID := snapshot.EnvFor(cmd, dir, env, h.charter.EnvKeys)
	env = withSession(env, h.e.Session)
	runID := ids.New("run")
	blobDir := filepath.Join(h.e.projectDir(h.pid), "blobs")
	if err := fsx.MkdirPrivate(blobDir); err != nil {
		return nil, err
	}
	rawPath := filepath.Join(h.e.tmpDir(), runID+".log")
	if err := fsx.MkdirPrivate(h.e.tmpDir()); err != nil {
		return nil, err
	}
	defer os.Remove(rawPath)

	var startErr error
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	res := runner.Run(runCtx, runner.Spec{Command: cmd, Dir: dir, Env: env, OutputPath: rawPath, Timeout: timeout, Idle: idle,
		MaxOutput: int64(b.MaxOutputMB) << 20,
		OnStart: func(pid, pgid int) {
			startErr = h.append("run_started", before.ID, OpenRun{RunID: runID, Command: cmd, PID: pid, PGID: pgid, PIDStart: fsx.ProcStart(pid),
				ServerPID: os.Getpid(), ServerStart: fsx.ProcStart(os.Getpid())})
			if startErr != nil {
				cancel()
				return
			}
			if onStart != nil {
				onStart(runID)
			}
		}})
	if startErr != nil {
		return nil, fmt.Errorf("run aborted: %w", startErr)
	}
	raw, storageErr := os.ReadFile(rawPath)
	text := secrets.Redact(string(raw))
	sum := sha256.Sum256([]byte(text))
	blob := hex.EncodeToString(sum[:])
	if storageErr == nil {
		storageErr = fsx.WriteFileAtomic(filepath.Join(blobDir, blob), []byte(text), 0o600)
	}

	tests := evidence.ParseTests(cmd, text, res.Exit)
	verdict := evidence.Classify(string(res.Outcome), res.Exit, tests)
	after, aerr := h.snapshot(ctx)
	if storageErr != nil {
		verdict = evidence.Error
		blob = ""
	}
	if aerr != nil && (verdict == evidence.Pass || verdict == evidence.Fail) {
		verdict = evidence.Error
	}
	tail := tailOf(text, 4096)
	rec := evidence.Record{Schema: evidence.Schema, ID: ids.New("ev"), Item: h.st.Item, Command: cmd, CommandKey: evidence.CommandKey(cmd, rel), Cwd: rel,
		Snapshot: before.ID, Tree: before.Tree, Env: envID.ID, Purpose: in.Purpose, Criterion: in.Criterion, Exit: res.Exit, Verdict: verdict,
		Tests: tests, Started: h.e.Now().UTC().Add(-res.Duration), DurationMs: res.Duration.Milliseconds(), OutputBlob: blob, OutputBytes: res.OutputBytes,
		Survivors: res.Survivors, Source: "engine"}
	rec.Signature = evidence.Signature(verdict, tests, tail)
	var notes []string
	if aerr == nil && after.ID != before.ID {
		changed := ""
		if files, err := snapshot.ChangedFiles(ctx, h.st.Root, before.Tree, after.Tree); err == nil && len(files) > 0 {
			changed = " (" + listFiles(files, 8) + ")"
		}
		if in.Purpose == "explore" {
			notes = append(notes, "This look-around run changed files"+changed+". Look-around runs are for reading: create, edit and delete files with the file tools, so the user sees each change.")
		} else {
			notes = append(notes, "The command changed the tree while running"+changed+" (e.g. formatting or generated files); this result is already stale for the new tree.")
		}
	}
	if res.Survivors > 0 {
		notes = append(notes, fmt.Sprintf("%d background process(es) were still running after the command ended; SHIP stopped them.", res.Survivors))
	}
	// M2.7: installs change the project, and a helper that printed its usage needs other
	// arguments, not a retry.
	if reInstaller.MatchString(cmd) && in.Purpose == "explore" {
		notes = append(notes, "This is an install: it changes the project (manifests, lockfiles), so it isn't a look-around. Its changes are part of the work and go to review. Don't rerun it to relabel it; next time run installs with purpose=check.")
	}
	if verdict != evidence.Pass {
		if u := usageLine(text); u != "" {
			notes = append(notes, "The command printed its usage ("+clip(u, 160)+"): fix the arguments instead of retrying."+argHint(u, text))
		}
	}
	switch verdict {
	case evidence.Timeout:
		notes = append(notes, fmt.Sprintf("Stopped after hitting a limit (%s). Timeouts give no verdict. Check why it hangs (waiting for input? a server? a stuck test?) before rerunning.", res.Outcome))
	case evidence.NoTests:
		notes = append(notes, noTestsNote(in.Purpose, res.Exit))
	case evidence.Error:
		notes = append(notes, "Setup, build or collection error: this is not a test failure and does not count as RED or GREEN.")
	}
	if crit != nil {
		if rec.CommandKey != evidence.CommandKey(crit.Check, crit.Cwd) {
			notes = append(notes, fmt.Sprintf("This command is not %s's check (`%s` in %s), so it does not count as proof for %s.", crit.ID, crit.Check, crit.Cwd, crit.ID))
		} else if in.Purpose == "red" {
			if evidence.IsValidRed(rec) {
				notes = append(notes, fmt.Sprintf("Valid RED for %s recorded: an intentional failing checkpoint. It is preserved across sessions.", crit.ID))

			} else if !tests.Parsed && verdict == evidence.Fail {
				notes = append(notes, "Unrecognized failure: RED requires a parsed failing test. SHIP reads go test, pytest, jest, vitest, node --test, flutter/dart test, cargo test, gradle/gradlew test tasks, mvn test, xcodebuild test, swift test and dotnet test, chosen by the command; write the check as one of them. Printing a summary line yourself doesn't count.")
			} else if verdict == evidence.Pass {
				notes = append(notes, fmt.Sprintf("Expected RED but it passed: the test does not reproduce %s yet.", crit.ID))
			}
		}
	}
	if err := h.append("run_finished", before.ID, map[string]any{"run_id": runID, "evidence": rec}); err != nil {
		if errors.Is(err, errStale()) {
			return nil, fmt.Errorf("the command ran but its result was NOT recorded: %w", err)
		}
		return nil, err
	}
	if storageErr != nil {
		return nil, fmt.Errorf("could not persist command evidence: %w", storageErr)
	}
	if aerr != nil && ctx.Err() == nil {
		return nil, fmt.Errorf("post-run snapshot failed: %w", aerr)
	}
	if aerr == nil {
		if err := h.riskFloor(ctx, after); err != nil {
			return nil, err
		}
	}
	if streak, _ := sameFailureStreak(h.st, rec.CommandKey); streak >= h.charter.Budgets.MaxSameFailure {
		notes = append(notes, fmt.Sprintf("This is the same failure %d times in a row. The next identical run will be refused until you record a dead_end or change approach.", streak))
	}
	return &RunOutput{RunID: runID, Evidence: rec, Notes: notes, Tail: tail, Next: NextAction(h.st, h.charter, before.ID)}, nil
}

func tailOf(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := s[len(s)-n:]
	if i := strings.IndexByte(cut, '\n'); i >= 0 && i < 200 {
		cut = cut[i+1:]
	}
	return "…(earlier output in the evidence blob)\n" + cut
}

// riskFloor raises risk when changed files match the charter's sensitive globs.
func (h *handle) riskFloor(ctx context.Context, cur snapshot.Snapshot) error {
	if cur.Tree == "" || h.st.BaseTree == "" {
		return errors.New("risk assessment requires both Git trees")
	}
	base := h.st.BaseTree
	if h.st.Mode == "review" {
		base = h.st.ReviewBaseTree
		cur = h.st.frozenReview()
	}
	if h.st.LoweredTree != "" {
		base = h.st.LoweredTree
	}
	if h.st.LoweredSnapshot == cur.ID {
		return nil
	}
	files, err := snapshot.ChangedFiles(ctx, h.st.Root, base, cur.Tree)
	if err != nil {
		return fmt.Errorf("risk assessment failed: %w", err)
	}
	if h.st.Risk == "sensitive" {
		return nil
	}
	globs := append([]string{".ship/**"}, h.charter.Sensitive...)
	if h.st.Approved != nil {
		globs = append(globs, h.st.Approved.Sensitive...)
	}
	if m := policy.SensitiveMatches(files, globs); len(m) > 0 {
		if len(m) > 5 {
			m = m[:5]
		}
		return h.append("risk_raised", cur.ID, map[string]any{"risk": "sensitive", "reason": "changed files match the charter's sensitive paths: " + strings.Join(m, ", "), "files": m})
	}
	return nil
}

// ---------- finish ----------

// FinishInput asks the engine to close an item.
type FinishInput struct {
	Item      string `json:"item"`
	Summary   string `json:"summary"`
	RunChecks *bool  `json:"run_checks,omitempty"` // default true: run missing criteria and fresh done checks
	// Disclosures (M2.7, optional) is the Lead's own account of special cases, skipped
	// checks, stubs and tests changed after RED. Context for the owner; never a gate unless the charter says integrity "strict".
	Disclosures string `json:"disclosures,omitempty"`
}

// Finish applies the completion gate. Only this sets verified/answered.
func (e *Engine) Finish(ctx context.Context, in FinishInput) (*FinishResult, string, error) {
	release, err := e.begin(in.Item, "ship_finish")
	if err != nil {
		return nil, "", err
	}
	defer release()
	h, err := e.open(in.Item, true, false)
	if err != nil {
		return nil, "", err
	}
	return e.finishLocked(ctx, h, in)
}

// finishLocked is Finish for a caller that holds the item (e.begin) and has it open to write.
func (e *Engine) finishLocked(ctx context.Context, h *handle, in FinishInput) (*FinishResult, string, error) {
	if Terminal(h.st.Status) {
		if err := e.ensureSpecFiles(h); err != nil {
			return nil, "", fmt.Errorf("the spec files could not be written: %v (call ship_finish again to retry)", err)
		}
		res := &FinishResult{Status: h.st.Status}
		handoff := RenderHandoff(h.st, h.charter)
		if t := e.specFinish(h.st, h.charter, res); t != "" && h.st.SpecRole == "intake" {
			handoff = ""
		}
		if h.st.SpecRole == "part" {
			handoff = e.partPointer(h, res)
		}
		return res, handoff, nil
	}
	runChecks := in.RunChecks == nil || *in.RunChecks
	if _, err := h.reapCutOff(); err != nil {
		return nil, "", err
	}
	if err := h.recordDisclosures(in.Disclosures); err != nil {
		return nil, "", err
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return h.conclude(FinishResult{Missing: []string{"Snapshot failed: " + err.Error()}}, in.Summary)
	}
	res, handoff, err := h.conclude(h.verify(ctx, snap, runChecks), in.Summary)
	if err == nil && res != nil && len(res.Missing) == 0 && res.Status == StAnswered {
		if werr := e.ensureSpecFiles(h); werr != nil {
			return res, handoff, fmt.Errorf("the intake is finished but its spec files could not be written: %v (call ship_finish again to retry)", werr)
		}
	}
	if err == nil && res != nil {
		if t := e.specFinish(h.st, h.charter, res); t != "" && h.st.SpecRole == "intake" {
			handoff = ""
		}
		if h.st.SpecRole == "part" {
			handoff = e.partPointer(h, res)
		}
	}
	return res, handoff, err
}

func (h *handle) conclude(res FinishResult, summary string) (*FinishResult, string, error) {
	if len(res.Missing) == 0 && res.Status == statusDesignApproved {
		return h.concludeDesign(res, summary)
	}
	if len(res.Missing) > 0 {
		res.Status = StActive
		if len(h.st.OpenBlockers()) > 0 {
			res.Status = StBlocked
		}
	}
	if err := h.append("finish_attempt", res.Snapshot, res); err != nil {
		return nil, "", err
	}
	if len(res.Missing) == 0 {
		if err := h.append("status", res.Snapshot, map[string]string{"status": res.Status, "summary": summary}); err != nil {
			return nil, "", err
		}
	}
	return &res, RenderHandoff(h.st, h.charter) + h.warning(), nil
}

func testCount(t evidence.Tests) string {
	if !t.Parsed {
		return "no test counts"
	}
	if t.Selected < 0 {
		return t.Runner + " packages ok"
	}
	return fmt.Sprintf("%d/%d tests passed", t.Passed, t.Selected)
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return append(s[:n:n], fmt.Sprintf("+%d more", len(s)-n))
	}
	return s
}

func firstNF(s []secrets.Finding, n int) []secrets.Finding {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// failHint picks the most telling lines of a failing run's output: the first
// line that names an assertion or error, plus the final summary line.
func failHint(tail string) string {
	var hint, weak, summary string
	for _, l := range strings.Split(tail, "\n") {
		l = strings.Join(strings.Fields(l), " ")
		if len(l) < 6 || strings.Trim(l, ".FEsx[]%0123456789 ") == "" {
			continue // progress dots like "F.. [100%]", bare "FAIL"
		}
		summary = l
		low := strings.ToLower(l)
		if hint == "" {
			for _, k := range []string{"assert", "error", "expected", "want", "panic", "exception", "!=", "mismatch"} {
				if strings.Contains(low, k) {
					hint = l
					break
				}
			}
		}
		if strings.Contains(low, "fail") {
			weak = l
		}
	}
	if hint == "" {
		hint = weak
	}
	out := summary
	if hint != "" && hint != summary {
		out = hint + " | " + summary
	}
	if len(out) > 240 {
		out = out[:237] + "..."
	}
	return out
}

func lastLines(s string, n int) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return strings.Join(ls, " | ")
}

// ---------- status / handoff ----------

// Status returns the briefing of an item, or a listing of the project's items.
func (e *Engine) Status(ctx context.Context, item, project string) (string, error) {
	if item != "" {
		h, err := e.open(item, false, false)
		if err != nil {
			return "", err
		}
		snap, err := h.snapshot(ctx)
		if err != nil {
			return "", err
		}
		if e.Actor == "lead" {
			if w := waitingForReviewer(h.st, snap.ID, e.Now()); w != "" {
				return w, nil
			}
		}
		return e.briefing(h.st, h.charter, snap.ID, e.specExtras(h.st)), nil
	}
	_, pid, _, err := e.ensureProject(ctx, project, false)
	if err != nil {
		return "", err
	}
	items, err := e.ListItems(pid)
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "No SHIP items in this project yet.", nil
	}
	var b strings.Builder
	b.WriteString("Items (newest first):\n")
	for i, it := range items {
		if i == 15 {
			fmt.Fprintf(&b, "… %d more\n", len(items)-15)
			break
		}
		holder := ""
		if it.Holder != "" {
			holder = " [lease: " + it.Holder + "]"
		}
		if it.Status == StReadyForReview {
			holder += "  ← waiting for you: ship decide " + it.Item + " review-accept (or cancel)"
		}
		fmt.Fprintf(&b, "- %s  %s/%s/%s  %s  (%s)%s\n", it.Item, it.Mode, it.Risk, it.Status, it.Request, it.Updated.Local().Format("02 Jan 15:04"), holder)
	}
	for _, l := range e.specProgressLines(pid) {
		b.WriteString(l + "\n")
	}
	return b.String(), nil
}

// Handoff returns the item's handoff note.
func (e *Engine) Handoff(ctx context.Context, item string) (string, error) {
	h, err := e.open(item, false, false)
	if err != nil {
		return "", err
	}
	if Terminal(h.st.Status) {
		return RenderHandoff(h.st, h.charter), nil
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return "", err
	}
	return renderHandoffAt(h.st, h.charter, snap.ID, snap.Tree), nil
}

// ---------- user decisions (CLI only) ----------

// Decide records a user decision. It is only reachable from the CLI (actor "user").
func (e *Engine) Decide(ctx context.Context, item, action, target, reason string) (string, error) {
	if e.Actor != "user" {
		return "", errors.New("decisions are made by the user from the terminal")
	}
	release, err := e.begin(item, "a decision")
	if err != nil {
		return "", err
	}
	defer release()
	h, err := e.open(item, true, true) // the user can always act; agents' stale writes are fenced
	if err != nil {
		return "", err
	}
	defer h.log.Release(h.w)
	if Terminal(h.st.Status) {
		return "", fmt.Errorf("item is %s", h.st.Status)
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return "", err
	}
	var out string
	if crewDecision(action) {
		out, err = h.crewDecide(ctx, action, target, reason)
	} else {
		out, err = h.decide(snap, action, target, reason)
	}
	if err != nil {
		return "", err
	}
	return out + h.warning(), nil
}

func (h *handle) decide(snap snapshot.Snapshot, action, target, reason string) (string, error) {
	src := map[string]string{"source": "user_cli", "text": reason}
	switch action {
	case "approve-charter":
		if strings.TrimSpace(reason) == "" {
			return "", errors.New("approve-charter needs --reason")
		}
		if _, exists, err := policy.Load(h.st.Root); err != nil || !exists {
			return "", errors.New("restore a valid .ship/charter.json first")
		}
		h.policyPending = false
		if err := h.append("charter_approved", snap.ID, struct {
			policy.Charter
			Reason string `json:"reason"`
		}{h.charter, reason}); err != nil {
			return "", err
		}
		if err := h.e.saveBaseline(h.pid, h.charter); err != nil {
			return "", fmt.Errorf("approved for %s, but the project baseline was not saved (new items will ask again): %w", h.st.Item, err)
		}
		return "Approved the current charter for this item and as the project's baseline for new items.", nil
	case "review-accept":
		if h.st.Status != StReadyForReview {
			return "", fmt.Errorf("item is %s, not ready_for_review", displayedStatus(h.st, h.charter, snap.ID))
		}
		if p := reviewProblem(h.st, h.charter, snap.ID); p != "" {
			return "", fmt.Errorf("cannot accept: %s. The agent must run ship_finish again; then review the new attempt", p)
		}
		f := h.st.LastFinish
		cited := append([]string(nil), f.EvidenceIDs...)
		for _, cr := range h.st.Criteria {
			if st := statusOf(h.st, cr, snap.ID, nil); cr.ExpectRed && st.red != nil && h.st.Waived("red:"+cr.ID, "") == nil {
				cited = append(cited, st.red.ID)
			}
		}
		for _, id := range cited {
			if err := h.checkBlob(runByID(h.st, id)); err != nil {
				return "", fmt.Errorf("cannot accept: evidence %s is unavailable or damaged (%v). The agent must run ship_finish again", id, err)
			}
		}
		if err := h.append("review_accepted", snap.ID, map[string]any{"snapshot": snap.ID, "finish_seq": f.Seq, "evidence_ids": f.EvidenceIDs, "policy_id": f.PolicyID, "text": reason}); err != nil {
			return "", err
		}
		if err := h.append("status", snap.ID, map[string]string{"status": StVerified, "summary": h.st.Summary}); err != nil {
			return "", err
		}
		return fmt.Sprintf("Review accepted for the finish attempt on %s (evidence %s); item verified.", snap.ID, strings.Join(f.EvidenceIDs, ", ")), nil
	case "waive":
		if strings.TrimSpace(reason) == "" || (target != "secrets" && target != "review" && (!strings.HasPrefix(target, "red:") || h.st.CriterionSeq[strings.TrimPrefix(target, "red:")] == 0)) {
			return "", errors.New("waive needs a target (secrets | review | red:AC1) and --reason")
		}
		src["ref"] = target
		return "Waived " + target + ".", h.append("waiver", snap.ID, src)
	case "lower-risk":
		if !policy.ValidRisk(target) || !policy.Higher(h.st.Risk, target) {
			return "", fmt.Errorf("lower-risk needs a risk lower than %s", h.st.Risk)
		}
		if h.st.Mode == "review" {
			snap = h.st.frozenReview()
		}
		return "Risk lowered to " + target + ".", h.append("risk_lowered", snap.ID, map[string]string{"risk": target, "tree": snap.Tree, "reason": "user: " + reason})
	case "extend-budget":
		src["ref"] = "extend-budget"
		if err := h.append("decision", snap.ID, src); err != nil {
			return "", err
		}
		for _, b := range h.st.OpenBlockers() {
			if b.Ref == "max_runs" {
				if err := h.append("unblocked", snap.ID, map[string]string{"text": "budget extended by the user", "source": "user_cli", "ref": "max_runs"}); err != nil {
					return "", err
				}
				break
			}
		}
		return "Budget extended.", nil
	case "unblock":
		return "Unblocked.", h.append("unblocked", snap.ID, map[string]string{"text": "user: " + reason, "source": "user_cli"})
	case "dismiss-finding":
		if f := h.st.reviewFinding(target); f != nil {
			target = f.ID
		} else if h.st.requestByPacket(target) == nil || h.st.reportFor(target) == nil {
			return "", errors.New("use an unambiguous finding or submitted packet id from ship_status")
		}
		if strings.TrimSpace(reason) == "" {
			return "", errors.New("dismiss-finding needs a finding id from ship_status or a review packet id (pk_…), and --reason")
		}
		if err := h.append("finding_dismissed", snap.ID, map[string]string{"ref": target, "text": reason, "source": "user_cli"}); err != nil {
			return "", err
		}
		return "Dismissed " + target + ".", nil
	case "approve-design":
		if h.st.Mode != "design" {
			return "", errors.New("the item is not in design mode")
		}
		if strings.TrimSpace(reason) == "" {
			return "", errors.New("approve-design needs --reason")
		}
		if err := h.append("decision", snap.ID, map[string]string{"text": reason, "source": "user_cli", "ref": "approve-design"}); err != nil {
			return "", err
		}
		return "Design approved for snapshot " + snap.ID + ". The agent finishes the design step with ship_finish; any later edit needs a new approval.", nil
	case "cancel":
		return "Cancelled.", h.append("status", snap.ID, map[string]string{"status": StCancelled, "summary": "cancelled by user: " + reason})
	case "close-with-exception":
		if reason == "" {
			return "", errors.New("close-with-exception needs --reason")
		}
		if err := h.append("waiver", snap.ID, map[string]string{"source": "user_cli", "text": reason, "ref": "close"}); err != nil {
			return "", err
		}
		return "Closed with exception.", h.append("status", snap.ID, map[string]string{"status": StException, "summary": reason})
	}
	return "", fmt.Errorf("unknown action %q (review-accept, approve-charter, approve-design, dismiss-finding, waive, lower-risk, extend-budget, unblock, cancel, close-with-exception)", action)
}

// crewDisclosures: what the Builders' current attempts reported skipping or seeing as risks.
func crewDisclosures(c *Crew) string {
	var lines []string
	if c != nil {
		for _, a := range c.Attempts {
			if r := a.Report; r != nil && c.Current(a.Task) == a {
				if r.Skipped != "" {
					lines = append(lines, a.Task+" skipped: "+r.Skipped)
				}
				if r.Risks != "" {
					lines = append(lines, a.Task+" risks: "+r.Risks)
				}
			}
		}
	}
	return strings.Join(lines, "\n")
}

// recordDisclosures records the Lead's disclosures when given and new.
func (h *handle) recordDisclosures(text string) error {
	text = strings.TrimSpace(text)
	if text == "" || text == h.st.Disclosures {
		return nil
	}
	return h.append("disclosures", "", map[string]string{"text": clip(text, 2000)})
}

// waitingForReviewer is the Lead's whole status answer while its review is pending (M2.8):
// short, so a poll costs little, and it says how to stop polling. "" when no review is
// pending on this snapshot.
func waitingForReviewer(s *State, snap string, now time.Time) string {
	r := reviewAt(s, "code", snap, now)
	if s.Mode == "design" {
		r = reviewAt(s, "design", snap, now)
	}
	if r.Status != "pending" || r.Request == nil {
		return ""
	}
	req := r.Request
	fetched := "the Reviewer hasn't fetched the packet yet"
	if req.Fetched > 0 {
		fetched = fmt.Sprintf("the Reviewer has fetched it and used %d of %d searches", req.Searches, maxSearches)
	}
	return fmt.Sprintf("SHIP item %s: review %s (round %d) is still running; %s. It must report by %s.\n"+
		"Next: end your turn now and don't call ship_status again: the subagent's message will reach you, and then you call ship_finish. "+
		"If the subagent already replied NO PACKET, its tools hadn't loaded (this happens on its first start): invoke ship-reviewer once more with exactly \"Review SHIP packet %s.\"",
		s.Item, req.Packet, req.Round, fetched, req.Deadline.Local().Format("15:04"), req.Packet)
}

// noTestsNote explains a run that selected zero tests. A passing check command that has
// no tests (a lint or build step) is fine; anything else proves nothing.
func noTestsNote(purpose string, exit int) string {
	if purpose == "check" && exit == 0 {
		return "Check passed (no tests in this command)."
	}
	return "Zero tests were selected, so this proves nothing. Check the test name or path."
}

// reapCutOff closes the open runs whose SHIP server is gone (0.3.7): a leftover process
// group is killed, and the run is recorded as abandoned, the way a resume reconciles it.
// It needs the item's lease. It returns the run ids it closed.
func (h *handle) reapCutOff() ([]string, error) {
	var gone []string
	for _, o := range h.st.Open {
		if !o.cutOff(h.e.Session) {
			continue
		}
		if o.PGID > 0 && fsx.Alive(o.PID, o.PIDStart) {
			runner.KillGroup(o.PGID, 2*time.Second)
		}
		if err := h.append("run_finished", "", map[string]any{"run_id": o.RunID, "abandoned": true, "reason": "its SHIP server stopped"}); err != nil {
			return gone, err
		}
		gone = append(gone, o.RunID)
	}
	return gone, nil
}
