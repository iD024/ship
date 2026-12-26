package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
)

// RecordInput records plan, criteria, decisions and notes.
type RecordInput struct {
	Item     string      `json:"item"`
	Kind     string      `json:"kind"`
	Text     string      `json:"text,omitempty"`
	Source   string      `json:"source,omitempty"`
	Criteria []Criterion `json:"criteria,omitempty"`
	Steps    []Step      `json:"steps,omitempty"`
	// A task plan, with the criteria (kind=criteria) or alone (kind=plan).
	Tasks  []Task `json:"tasks,omitempty"`
	StepID string `json:"step_id,omitempty"`
	Status string `json:"status,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Risk   string `json:"risk,omitempty"`
	// For kind=finding, the finding id and the Lead's resolution.
	Ref        string `json:"ref,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	// Kind=spec on an intake item. Parts and Questions are checked by the engine,
	// which names the exact format when they are wrong.
	Parts     json.RawMessage `json:"parts,omitempty"`
	Context   []string        `json:"context,omitempty"`
	Questions json.RawMessage `json:"questions,omitempty"`
	// Global constraints and proposed done checks of a spec plan (kind=spec or
	// kind=plan on an intake). DoneChecks is checked by the engine like Parts.
	Constraints []string        `json:"constraints,omitempty"`
	DoneChecks  json.RawMessage `json:"done_checks,omitempty"`
	// Kind=gap on an intake (Gaps), and the acceptance lines only a person can
	// judge (kind=spec, Manual).
	Gaps   json.RawMessage `json:"gaps,omitempty"`
	Manual []int           `json:"manual,omitempty"`
	// How to open the app, and the journeys through it (kind=spec).
	App      json.RawMessage `json:"app,omitempty"`
	Journeys json.RawMessage `json:"journeys,omitempty"`
	Extras   json.RawMessage `json:"extras,omitempty"`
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

// readRecordFile reads a file of the repository that a record call names.
func readRecordFile(root, file string) ([]byte, error) {
	const rule = "file=%q: the path must be a file inside the repo (no absolute path, no .., no symlink out), at most 256 KB"
	if filepath.IsAbs(file) {
		return nil, fmt.Errorf(rule, file)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(filepath.Join(realRoot, file))
	if err != nil {
		return nil, fmt.Errorf("file=%q: cannot read it; write it with write_file first", file)
	}
	if rel, err := filepath.Rel(realRoot, real); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf(rule, file)
	}
	if fi, err := os.Stat(real); err != nil || !fi.Mode().IsRegular() || fi.Size() > maxRecordFile {
		return nil, fmt.Errorf(rule, file)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return nil, fmt.Errorf("file=%q: %v", file, err)
	}
	return data, nil
}

// loadRecordFile fills the empty payload fields of in from the JSON file in.File, so the
// handlers see exactly what an inline call would give them. Item, kind and any inline
// field win over the file.
func loadRecordFile(root string, in *RecordInput, intake bool) error {
	example, ok := recordFileKinds[in.Kind]
	if intake && in.Kind == "plan" {
		example = recordFileKinds["spec"]
	}
	if !ok {
		return fmt.Errorf("file=: not supported for kind=%s (use it with spec, design, plan, criteria or gap)", in.Kind)
	}
	data, err := readRecordFile(root, in.File)
	if err != nil {
		return err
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
	if in.Manual == nil {
		in.Manual = f.Manual
	}
	if len(in.App) == 0 {
		in.App = f.App
	}
	if len(in.Journeys) == 0 {
		in.Journeys = f.Journeys
	}
	if len(in.Extras) == 0 {
		in.Extras = f.Extras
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

// recordFunc records one kind of ship_record call. text is in.Text without the space around
// it; the reply says more than "Recorded", or a refusal that starts with NOT RECORDED.
type recordFunc func(ctx context.Context, h *handle, in RecordInput, text string) (string, error)

var recordKinds = map[string]recordFunc{
	"criteria":        recordCriteriaCall,
	"plan":            recordPlanCall,
	"step":            recordStep,
	"decision":        recordDecision,
	"blocker":         recordNote,
	"unblock":         recordUnblock,
	"lesson":          recordNote,
	"dead_end":        recordNote,
	"note":            recordNote,
	"mode":            recordMode,
	"risk":            recordRisk,
	"design":          recordDesignCall,
	"design_approval": recordApprovalCall,
	"finding":         recordFindingCall,
	"spec":            recordSpecCall,
	"gap":             recordGapCall,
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
	if Terminal(h.st.Status) && !recordsAfterEnd(h.st, in) {
		if f := h.st.SpecFiles; h.st.SpecRole == "intake" && h.st.Status == StAnswered && f != nil {
			return "", fmt.Errorf("nothing was recorded: the owner's yes finished this plan. To change a part that has no item yet, ask the owner, then edit the json block at the end of %s. Next: %s", f.Plan.Path, NextAction(h.st, h.charter, ""))
		}
		return "", fmt.Errorf("item is %s; start a new item", h.st.Status)
	}
	if err := h.loadFile(&in); err != nil {
		return "", err
	}
	record := recordKinds[in.Kind]
	if record == nil {
		return "", fmt.Errorf("unknown kind %q (criteria, plan, step, decision, blocker, unblock, lesson, dead_end, note, mode, risk, design, design_approval, finding, spec, gap)", in.Kind)
	}
	reply, err := record(ctx, h, in, strings.TrimSpace(in.Text))
	if err != nil {
		return "", err
	}
	if reply != "" {
		reply += "\n"
	}
	if strings.HasPrefix(reply, "NOT RECORDED") {
		return reply, nil // an intake refusal is a plain reply naming every bad element
	}
	return "Recorded " + in.Kind + ".\n" + reply + "Next: " + NextAction(h.st, h.charter, "") + h.warning(), nil
}

// recordsAfterEnd: lessons follow the final report, and a cancelled part can start again,
// and the owner may say in the chat how a finished spec looks and to take it into their
// branch.
func recordsAfterEnd(st *State, in RecordInput) bool {
	if in.Kind == "lesson" && st.SpecRole == "intake" {
		return true
	}
	d, ok := parseDecision(in.Ref)
	return ok && in.Kind == "decision" && (d.action == "restart" || (d.action == "commit" || d.action == "looks-good") && st.SpecRole == "part")
}

// loadFile fills in from the file the call names, if it names one.
func (h *handle) loadFile(in *RecordInput) error {
	if draft := h.designDraft(*in); draft != "" {
		data, err := readRecordFile(h.st.Root, draft)
		if err != nil {
			return err
		}
		in.Text = string(data)
		return h.keepIntakeFile(draft)
	}
	if in.File == "" {
		return nil
	}
	if err := loadRecordFile(h.st.Root, in, h.st.SpecRole == "intake"); err != nil {
		return err
	}
	return h.keepIntakeFile(in.File)
}

func recordCriteriaCall(ctx context.Context, h *handle, in RecordInput, _ string) (string, error) {
	if h.st.Mode == "review" {
		return "", errors.New("review mode has no acceptance criteria; the Reviewer's findings are its result")
	}
	if h.st.SpecRole == "intake" {
		return "", errors.New("a spec intake has no criteria; record the plan with ship_record(kind=plan, file=\"docs/ship/plan.json\"), then ship_finish")
	}
	if msg := h.e.specGate(h.st); msg != "" {
		return "", errors.New("criteria: " + msg)
	}
	if len(in.Criteria) == 0 {
		return "", errors.New("criteria: give a list of {id, expect, check, expect_red}")
	}
	if err := h.approvedCheck(in.Criteria); err != nil {
		return "", err
	}
	if len(in.Tasks) > 0 && len(in.Steps) > 0 {
		return "", errors.New("criteria: give tasks or steps, not both (each task becomes a plan step)")
	}
	var tasks []Task
	if len(in.Tasks) > 0 {
		// Validate the plan against the criteria as they will stand, before anything
		// is recorded, so a refused plan records nothing.
		var err error
		if tasks, err = h.checkPlan(in.Tasks, mergeCriteria(h.st.Criteria, in.Criteria)); err != nil {
			return "", err
		}
	}
	first := len(h.st.Criteria) == 0
	if err := h.recordCriteria(in.Criteria); err != nil {
		return "", err
	}
	if len(in.Steps) > 0 {
		if err := h.recordPlan(in.Steps); err != nil {
			return "", err
		}
	}
	var reply []string
	if len(tasks) > 0 {
		if err := h.recordTasks(tasks); err != nil {
			return "", err
		}
		reply = append(reply, planText(tasks, h.st.Criteria))
	}
	// The builder brief comes once, here; a spec part has it in its task file.
	if first && h.charter.BriefOn() && (h.st.Mode == "build" || h.st.Mode == "debug") && h.st.SpecRole != "part" {
		reply = append(reply, "Build it yourself with this brief:\n"+strings.TrimRight(string(assets.Brief), "\n"))
	}
	return strings.Join(reply, "\n"), nil
}

func recordPlanCall(ctx context.Context, h *handle, in RecordInput, text string) (string, error) {
	if h.st.SpecRole == "intake" {
		// On an intake kind=plan is the spec handler: parts carry their tasks.
		if len(in.Tasks) > 0 || len(in.Steps) > 0 {
			return "", errors.New("a spec intake plans parts with their tasks inside: " + planFileCall + ", then ship_finish")
		}
		return recordSpecCall(ctx, h, in, text)
	}
	switch {
	case len(in.Tasks) > 0 && len(in.Steps) > 0:
		return "", errors.New("plan: give tasks or steps, not both (each task becomes a plan step)")
	case len(in.Tasks) > 0:
		tasks, err := h.checkPlan(in.Tasks, h.st.Criteria)
		if err != nil {
			return "", err
		}
		return planText(tasks, h.st.Criteria), h.recordTasks(tasks)
	case len(in.Steps) == 0:
		return "", errors.New("plan: give steps [{id, title}] or tasks [{id, title, criteria, writes, depends_on}]")
	}
	return "", h.recordPlan(in.Steps)
}

func recordStep(_ context.Context, h *handle, in RecordInput, _ string) (string, error) {
	if in.StepID == "" || !map[string]bool{"todo": true, "doing": true, "done": true, "skipped": true}[in.Status] {
		return "", errors.New("step: give step_id and status (todo|doing|done|skipped)")
	}
	return "", h.append("step", "", Step{ID: in.StepID, Status: in.Status})
}

func recordDecision(ctx context.Context, h *handle, in RecordInput, text string) (string, error) {
	src := in.Source
	if src != "user_chat" && src != "lead" {
		return "", errors.New("decision: source must be user_chat (the user's own words, quoted verbatim in text) or lead (your own call)")
	}
	if text == "" {
		return "", errors.New("decision: text is required")
	}
	if owned, ok := parseDecision(in.Ref); ok { // performed, not only noted
		return h.e.decideInChat(ctx, h, owned, src, text)
	}
	refs := strings.FieldsFunc(in.Ref, func(r rune) bool { return r == ' ' || r == ',' })
	isRef := func(r string) bool { return reAnswerRef.MatchString(r) || strings.EqualFold(r, "yes") }
	if h.st.SpecRole == "intake" && len(refs) > 0 && !slices.ContainsFunc(refs, func(r string) bool { return !isRef(r) }) {
		return "", h.recordAnswers(refs, src, text)
	}
	payload := map[string]string{"text": text, "source": src}
	if len(refs) == 0 && h.st.SpecRole == "intake" && src == "user_chat" {
		if err := h.st.extrasProblem(nil); err != nil {
			return "", err
		}
	}
	if ref := strings.TrimSpace(in.Ref); ref != "" {
		if err := h.e.checkQuestionRef(h.st, ref, src); err != nil {
			return "", err
		}
		if up := strings.ToUpper(ref); spec.ValidQuestionID(up) {
			payload["ref"] = up
		} else if reFloorID.MatchString(ref) && h.st.SpecRole == "intake" && src == "user_chat" {
			payload["ref"] = ref // the owner skips a preset floor item
		}
	}
	return "", h.append("decision", "", payload)
}

// recordAnswers records the owner's one reply to the plan: refs are the questions it answers
// and the extras it picks, and "yes" when it approves the plan as well.
func (h *handle) recordAnswers(refs []string, src, text string) error {
	yes := slices.ContainsFunc(refs, func(r string) bool { return strings.EqualFold(r, "yes") })
	for _, r := range refs {
		if err := h.e.checkQuestionRef(h.st, r, src); err != nil {
			return err
		}
		if err := h.st.checkExtraRef(r, src); err != nil {
			return err
		}
	}
	if yes {
		if err := h.st.extrasProblem(refs); err != nil {
			return err
		}
	}
	for _, r := range refs {
		if strings.EqualFold(r, "yes") {
			continue
		}
		if err := h.append("decision", "", map[string]string{"text": text, "source": src, "ref": strings.ToUpper(r)}); err != nil {
			return err
		}
	}
	if !yes {
		return nil
	}
	return h.append("decision", "", map[string]string{"text": text, "source": src}) // last: it approves what the answers settled
}

func recordNote(_ context.Context, h *handle, in RecordInput, text string) (string, error) {
	if text == "" {
		return "", fmt.Errorf("%s: text is required", in.Kind)
	}
	if in.Kind == "lesson" && h.st.SpecRole == "intake" {
		if err := h.keepLesson(text); err != nil {
			return "", err
		}
	}
	return "", h.append(in.Kind, "", map[string]string{"text": text, "source": "lead"})
}

func recordUnblock(_ context.Context, h *handle, _ RecordInput, text string) (string, error) {
	if len(h.st.OpenBlockers()) == 0 {
		return "", errors.New("there is no open blocker")
	}
	if text == "" {
		return "", errors.New("unblock: say what resolved it")
	}
	return "", h.append("unblocked", "", map[string]string{"text": text, "source": "lead"})
}

func recordMode(ctx context.Context, h *handle, in RecordInput, text string) (string, error) {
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
		base, err := h.adoptProject(ctx)
		if err != nil {
			return "", err
		}
		payload["charter"] = base
	}
	if err := h.append("mode", "", payload); err != nil {
		return "", err
	}
	return buildSteps(h.st), nil
}

// adoptProject sets the project up for an answer that turns into work, and returns the
// charter the item goes by.
func (h *handle) adoptProject(ctx context.Context) (policy.Charter, error) {
	_, pid, created, err := h.e.ensureProject(ctx, h.st.Root, true)
	if err != nil {
		return policy.Charter{}, err
	}
	if pid != h.pid {
		return policy.Charter{}, errors.New("project identity changed")
	}
	c, _, err := policy.Load(h.st.Root)
	if err != nil {
		return policy.Charter{}, err
	}
	base, err := h.e.projectBaseline(ctx, pid, h.st.Root, c, slices.Contains(created, ".ship/charter.json"))
	if err != nil {
		return policy.Charter{}, err
	}
	h.charter = c
	h.policyPending = c.RequiresApproval(base)
	return base, nil
}

func recordRisk(_ context.Context, h *handle, in RecordInput, text string) (string, error) {
	r := strings.ToLower(in.Risk)
	if !policy.ValidRisk(r) || text == "" {
		return "", errors.New("risk: give risk and text (why)")
	}
	if r == h.st.Risk {
		return "", fmt.Errorf("the risk is already %s", r)
	}
	if !policy.Higher(r, h.st.Risk) {
		return "", fmt.Errorf("agents can only raise risk; only the owner can lower it (%s)", offer(h.st, h.charter, "", "lower-risk", r))
	}
	return "", h.append("risk_raised", "", map[string]any{"risk": r, "reason": text})
}

func recordDesignCall(_ context.Context, h *handle, _ RecordInput, text string) (string, error) {
	if h.st.SpecRole == "intake" {
		return h.e.recordSpecDesign(h, text)
	}
	return "", h.recordDesign(text)
}

func recordApprovalCall(ctx context.Context, h *handle, in RecordInput, text string) (string, error) {
	return "", h.recordDesignApproval(ctx, text, in.Source)
}

func recordFindingCall(_ context.Context, h *handle, in RecordInput, text string) (string, error) {
	return "", h.recordFinding(strings.TrimSpace(in.Ref), strings.ToLower(in.Resolution), text)
}

func recordSpecCall(ctx context.Context, h *handle, in RecordInput, _ string) (string, error) {
	return h.e.recordSpec(ctx, h, in)
}

func recordGapCall(_ context.Context, h *handle, in RecordInput, _ string) (string, error) {
	return h.e.recordGaps(h, in)
}
