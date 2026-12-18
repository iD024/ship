package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iD024/ship/internal/spec"
)

// 0.3.5 section A. An intake brainstorms, records a design and a plan whose parts carry
// tasks, and asks the user for one yes. The ledger events are
//
//	spec         the merged plan (now with constraints, done_checks and parts[].tasks)
//	spec_design  {text, sha}: the design, 1 B - 24 KiB
//	spec_files   {design:{path,sha}, plan:{path,sha}}: the files the engine wrote when
//	             the intake finished, or after a hand edit of the plan file was adopted
//
// The files are views of the ledger; the json block at the end of the plan file is the
// one part a person may edit (it is re-validated on the next ship_start).

const maxDesignBytes = 24 << 10

// specOverrideLine is the SHIP override shown with the brainstorming skills.
const specOverrideLine = `SHIP override: the spec is the request. Read it and the repo before asking. Ask only what changes what gets built, all at once (most important first), each with your recommended answer; "just build it" accepts them all. At most 2 rounds.`

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// partTasks converts a spec part's tasks to the engine's tasks and criteria (every
// criterion expects a RED run first).
func partTasks(p spec.Part) ([]Task, []Criterion) {
	var tasks []Task
	var crit []Criterion
	for _, t := range p.Tasks {
		et := Task{ID: t.ID, Title: t.Title, Writes: t.Writes, DependsOn: t.DependsOn, Consumes: t.Consumes, Produces: t.Produces, Design: t.Design, Pre: t.Pre}
		for _, c := range t.Criteria {
			crit = append(crit, Criterion{ID: c.ID, Expect: c.Expect, Check: c.Check, Cwd: c.Cwd, ExpectRed: true})
			et.Criteria = append(et.Criteria, c.ID)
		}
		tasks = append(tasks, et)
	}
	return tasks, crit
}

// planProblems is spec.Validate(final) plus, for every part whose tasks are well formed,
// the error the engine's own layout (the one the part will run) reports.
func planProblems(ctx context.Context, root string, p spec.Plan, o spec.Outline, notes []Note) []string {
	probs := spec.Validate(p, o, true)
	probs = append(probs, setupPlanProblems(root, p)...)
	probs = append(probs, floorProblems(p, notes)...)
	var files []string
	loaded := false
	for _, x := range p.Parts {
		if len(x.Tasks) == 0 || len(p.PartProblems(x)) > 0 {
			continue
		}
		if !loaded {
			files, _ = repoFiles(ctx, root)
			loaded = true
		}
		tasks, crit := partTasks(x)
		if _, _, err := LayoutPlan(tasks, crit, files, DefaultMaxBuilders); err != nil {
			probs = append(probs, fmt.Sprintf("part %s: %v", x.ID, err))
		}
	}
	return probs
}

// specYes is the user's one yes: a user_chat decision with no ref, recorded after the
// newest plan or design change.
func specYes(s *State) *Note {
	for i := len(s.Notes) - 1; i >= 0; i-- {
		n := &s.Notes[i]
		if n.Seq <= s.SpecEditSeq {
			break
		}
		if n.Kind == "decision" && n.Source == "user_chat" && n.Ref == "" {
			return n
		}
	}
	return nil
}

// recordSpecDesign records the design text of an intake.
func (e *Engine) recordSpecDesign(h *handle, text string) (string, error) {
	st := h.st
	if st.SpecSrc == nil {
		return "", errors.New("design: this intake has no spec outline; start a new one with ship_start(spec=PATH)")
	}
	if text == "" {
		return "", errors.New("design: text is required: the design in Markdown (stack, architecture, data model, decisions with the user's answers, non-goals); its ## headings are the names tasks cite in design:[…]")
	}
	if len(text) > maxDesignBytes {
		return "", fmt.Errorf("design: %d bytes; at most 24 KiB. Keep decisions and interfaces, not prose", len(text))
	}
	if err := h.append("spec_design", "", SpecDesign{Text: text, SHA: shaHex([]byte(text))}); err != nil {
		return "", err
	}
	var heads []string
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "## ") {
			heads = append(heads, strings.TrimSpace(l[3:]))
		}
	}
	return fmt.Sprintf("Design: %d bytes, %d sections (%s).", len(text), len(heads), clip(strings.Join(heads, ", "), 100)), nil
}

// ---------- the files ----------

func specBase(path string) string {
	b := filepath.Base(path)
	return strings.TrimSuffix(b, filepath.Ext(b))
}

func specFilePaths(specPath string) (design, plan string) {
	b := specBase(specPath)
	return "docs/ship/" + b + "-design.md", "docs/ship/" + b + "-plan.md"
}

func renderDesignFile(st *State) []byte {
	out := fmt.Sprintf("<!-- Written by SHIP from the ledger of intake %s for %s. -->\n\n%s\n", st.Item, st.Spec, strings.TrimSpace(st.SpecDesign.Text))
	if as := assumptionLines(st.SpecPlan); len(as) > 0 {
		out += "\n## Assumed by SHIP\n- " + strings.Join(as, "\n- ") + "\n"
	}
	return []byte(out)
}

type planFileJSON struct {
	Constraints []string         `json:"constraints,omitempty"`
	DoneChecks  []spec.DoneCheck `json:"done_checks,omitempty"`
	Parts       []spec.Part      `json:"parts"`
}

func renderPlanFile(st *State, designPath string) []byte {
	p := st.SpecPlan
	var b strings.Builder
	fmt.Fprintf(&b, "<!-- Written by SHIP from the ledger of intake %s. To change a part that has no item yet, edit the json block at the end: SHIP re-checks it on the next start. -->\n", st.Item)
	fmt.Fprintf(&b, "# Plan: %s\n\nDesign: %s\n\n## Global Constraints\n", st.Spec, designPath)
	if len(p.Constraints) == 0 {
		b.WriteString("- (none)\n")
	}
	for _, c := range p.Constraints {
		b.WriteString("- " + c + "\n")
	}
	b.WriteString("\n## Done checks (proposed; add them to .ship/charter.json done_checks)\n")
	if len(p.DoneChecks) == 0 {
		b.WriteString("- (none)\n")
	}
	for _, d := range p.DoneChecks {
		fmt.Fprintf(&b, "- %s: `%s`", d.Name, d.Command)
		if d.Cwd != "" {
			b.WriteString(" (cwd " + d.Cwd + ")")
		}
		b.WriteString("\n")
	}
	b.WriteString("\n## Parts\n")
	for _, x := range p.Parts {
		fmt.Fprintf(&b, "\n### %s %s [%s]\nGoal: %s\nSpec sections: %s", x.ID, x.Title, x.Risk, x.Goal, strings.Join(x.Sections, ", "))
		if len(x.DependsOn) > 0 {
			b.WriteString("; after " + strings.Join(x.DependsOn, ", "))
		}
		b.WriteString("\n")
		if len(x.Accept) > 0 {
			b.WriteString("Accept:\n")
			for i, a := range x.Accept {
				fmt.Fprintf(&b, "%d. %s\n", i+1, a)
			}
		}
		for _, t := range x.Tasks {
			fmt.Fprintf(&b, "\n#### %s %s\n- Writes: %s\n", t.ID, t.Title, strings.Join(t.Writes, ", "))
			for _, kv := range []struct {
				k string
				v []string
			}{{"Consumes", t.Consumes}, {"Produces", t.Produces}, {"Depends on", t.DependsOn}, {"Design", t.Design}} {
				if len(kv.v) > 0 {
					fmt.Fprintf(&b, "- %s: %s\n", kv.k, strings.Join(kv.v, ", "))
				}
			}
			b.WriteString("- Criteria:\n")
			for _, c := range t.Criteria {
				fmt.Fprintf(&b, "  - %s", c.ID)
				if len(c.Covers) > 0 {
					fmt.Fprintf(&b, " (covers %s)", joinInts(c.Covers))
				}
				fmt.Fprintf(&b, ": %s: `%s`", c.Expect, c.Check)
				if c.Cwd != "" {
					b.WriteString(" (cwd " + c.Cwd + ")")
				}
				b.WriteString("\n")
			}
		}
	}
	js, _ := json.MarshalIndent(planFileJSON{Constraints: p.Constraints, DoneChecks: p.DoneChecks, Parts: p.Parts}, "", "  ")
	b.WriteString("\n## Machine-readable plan\n\n```json\n" + string(js) + "\n```\n")
	return []byte(b.String())
}

func joinInts(ns []int) string {
	var s []string
	for _, n := range ns {
		s = append(s, fmt.Sprint(n))
	}
	return strings.Join(s, ",")
}

// parsePlanFile reads the json block at the end of a plan file.
func parsePlanFile(data []byte) (planFileJSON, error) {
	var out planFileJSON
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	i := strings.LastIndex(text, "```json\n")
	if i < 0 {
		return out, errors.New("the fenced ```json block at the end of the file is missing")
	}
	body := text[i+len("```json\n"):]
	j := strings.Index(body, "\n```")
	if j < 0 {
		return out, errors.New("the ```json block is not closed")
	}
	d := json.NewDecoder(strings.NewReader(body[:j]))
	d.DisallowUnknownFields()
	if err := d.Decode(&out); err != nil {
		return out, fmt.Errorf("the json block is not valid: %v", err)
	}
	return out, nil
}

// writeProjectFile writes rel (slash-separated, relative to root) without following a
// symlink out of the project, replacing an existing file.
func writeProjectFile(root, rel string, data []byte) error {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	dir := filepath.Join(realRoot, filepath.FromSlash(filepath.ToSlash(filepath.Dir(rel))))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	if r, err := filepath.Rel(realRoot, realDir); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s is outside the project", filepath.Dir(rel))
	}
	target := filepath.Join(realDir, filepath.Base(rel))
	if fi, err := os.Lstat(target); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", rel)
	}
	tmp, err := os.CreateTemp(realDir, ".ship-write-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), target)
}

// ensureSpecFiles writes the design and plan files of a finished intake and records
// spec_files, once. Called when the intake finishes and again on a repeated finish, so
// an interrupted write is repaired.
func (e *Engine) ensureSpecFiles(h *handle) error {
	st := h.st
	if st.SpecRole != "intake" || st.Status != StAnswered || st.SpecSrc == nil || st.SpecDesign == nil || st.SpecFiles != nil {
		return nil
	}
	dp, pp := specFilePaths(st.Spec)
	design, plan := renderDesignFile(st), renderPlanFile(st, dp)
	if err := writeProjectFile(st.Root, dp, design); err != nil {
		return err
	}
	if err := writeProjectFile(st.Root, pp, plan); err != nil {
		return err
	}
	return h.append("spec_files", "", SpecFiles{Design: SpecFileRef{Path: dp, SHA: shaHex(design)}, Plan: SpecFileRef{Path: pp, SHA: shaHex(plan)}})
}

// ---------- hand edits ----------

// syncPlanFile compares the plan file with the hash the engine recorded. A different
// hash means someone edited it: the json block is validated and, when it only touches
// parts that have no item yet, adopted by appending a new spec and spec_files to the
// planned intake. A missing file is not an edit; it is written again from the ledger.
// It returns the view to continue with.
func (e *Engine) syncPlanFile(ctx context.Context, pid string, v *specView) (*specView, error) {
	in := v.planned
	if in == nil || in.SpecFiles == nil || in.SpecSrc == nil {
		return v, nil
	}
	sf := in.SpecFiles
	abs := filepath.Join(in.Root, filepath.FromSlash(sf.Plan.Path))
	data, err := os.ReadFile(abs)
	if errors.Is(err, os.ErrNotExist) {
		return e.restorePlanFile(pid, v)
	}
	if err != nil || shaHex(data) == sf.Plan.SHA {
		return v, nil
	}
	refuse := func(reasons ...string) (*specView, error) {
		return v, fmt.Errorf("the plan file %s was edited and can't be used:\n- %s\nFix the file (the json block at the end is what counts), or undo it with `git checkout %s`, then continue.", sf.Plan.Path, strings.Join(reasons, "\n- "), sf.Plan.Path)
	}
	edited, err := parsePlanFile(data)
	if err != nil {
		return refuse(err.Error())
	}
	old := in.SpecPlan
	np := spec.Plan{Parts: edited.Parts, Context: old.Context, Questions: old.Questions, Constraints: edited.Constraints, DoneChecks: edited.DoneChecks, Gaps: old.Gaps, Manual: old.Manual, Preset: old.Preset}
	np.Normalize()
	if probs := planProblems(ctx, in.Root, np, in.SpecSrc.outline(), in.Notes); len(probs) > 0 {
		if len(probs) > 8 {
			probs = append(probs[:8], fmt.Sprintf("…and %d more", len(probs)-8))
		}
		return refuse(probs...)
	}
	for _, op := range old.Parts {
		st := v.parts[op.ID]
		if st == nil {
			continue
		}
		np1 := np.Part(op.ID)
		if np1 == nil || !sameJSON(op, *np1) {
			return refuse(fmt.Sprintf("part %s already has an item (%s); the edit changes or removes it. Undo that change, or replan: ship_start(project, spec=%s, replan=true)", op.ID, st.Item, v.path))
		}
	}
	release, err := e.begin(in.Item, "ship_start")
	if err != nil {
		return v, err
	}
	defer release()
	h, err := e.open(in.Item, true, false)
	if err != nil {
		return v, fmt.Errorf("the plan file %s changed but SHIP can't record it: %v", sf.Plan.Path, err)
	}
	if !sameJSON(old, np) {
		if err := h.append("spec", "", np); err != nil {
			return v, err
		}
	}
	nf := SpecFiles{Design: sf.Design, Plan: SpecFileRef{Path: sf.Plan.Path, SHA: shaHex(data)}}
	if err := h.append("spec_files", "", nf); err != nil {
		return v, err
	}
	return e.specViewOf(pid, v.path), nil
}

// restorePlanFile writes a missing plan file again from the ledger.
func (e *Engine) restorePlanFile(pid string, v *specView) (*specView, error) {
	in := v.planned
	dp, pp := in.SpecFiles.Design.Path, in.SpecFiles.Plan.Path
	data := renderPlanFile(in, dp)
	if err := writeProjectFile(in.Root, pp, data); err != nil {
		return v, nil // best effort: a file that can't be written is not a reason to refuse
	}
	if shaHex(data) == in.SpecFiles.Plan.SHA {
		return v, nil
	}
	release, err := e.begin(in.Item, "ship_start")
	if err != nil {
		return v, nil
	}
	defer release()
	h, err := e.open(in.Item, true, false)
	if err != nil {
		return v, nil
	}
	if err := h.append("spec_files", "", SpecFiles{Design: in.SpecFiles.Design, Plan: SpecFileRef{Path: pp, SHA: shaHex(data)}}); err != nil {
		return v, err
	}
	return e.specViewOf(pid, v.path), nil
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// filesFor are the design and plan files of the intake a part item was planned from.
func (v *specView) filesFor(st *State) *SpecFiles {
	if v.planned != nil && v.planned.SpecPlan.Part(st.SpecPart) != nil {
		return v.planned.SpecFiles
	}
	for _, in := range v.all {
		if in.Item == st.SpecIntake && in.SpecSrc != nil {
			return in.SpecFiles
		}
	}
	return nil
}

func taskCount(p spec.Part) string {
	switch len(p.Tasks) {
	case 0:
		return "no tasks"
	case 1:
		return "1 task"
	}
	return fmt.Sprintf("%d tasks", len(p.Tasks))
}
