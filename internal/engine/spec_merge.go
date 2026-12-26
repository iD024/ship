package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/journey"
	"github.com/iD024/ship/internal/spec"
)

// An intake's ship_record keeps what is valid and refuses only the elements
// that are not, naming every problem at once with a corrected example of that element.

// An intake's plan, gaps and design come from a file: the schema of ship_record doesn't
// describe their fields, and a long argument may arrive broken.
const (
	planFileCall = `write docs/ship/plan.json with write_file, then ship_record(kind=plan, file="docs/ship/plan.json")`
	gapFileCall  = `write docs/ship/gaps.json with write_file, then ship_record(kind=gap, file="docs/ship/gaps.json")`
)

const (
	exPart     = `{"id":"P1","title":"Cart","goal":"Add items to a cart","sections":["S3"],"accept":["Items can be added"],"tasks":[{"id":"T1","title":"Cart model","writes":["src/cart.ts"],"criteria":[{"id":"AC1","expect":"items can be added","check":"npm test -- cart","covers":[1]}]}]}`
	exQuestion = `{"id":"Q1","text":"Max items?","line":8,"assume":"10","blocks":["P1"]}`
	exGap      = `{"id":"G1","line":3,"kind":"data","text":"what happens to saved items","recommended":"keep them","changes_build":false}`
	exApp      = `{"start":"npm start","url":"http://localhost:$PORT"}`
	exJourney  = `{"id":"J1","title":"Fill a basket","after":"P1","covers":["P1:1"],"steps":["open /","in \"Aloe Vera\" click \"Add\"","see \"1 item\""]}`
	exExtra    = `{"id":"E1","text":"what it adds, and what for"}`
	exDone     = `{"name":"test","command":"npm test"}`
)

// elementsOf splits a JSON array field into its elements. Some clients send each element,
// or the whole array, as a JSON string: those are accepted too.
func elementsOf(raw json.RawMessage) ([]json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(raw, &elems); err != nil {
		alt, ok := unwrapEncoded(raw)
		if !ok {
			return nil, err
		}
		if err := json.Unmarshal(alt, &elems); err != nil {
			return nil, err
		}
	}
	for i, e := range elems {
		var s string
		if json.Unmarshal(e, &s) == nil {
			if t := strings.TrimSpace(s); strings.HasPrefix(t, "{") && json.Valid([]byte(t)) {
				elems[i] = json.RawMessage(t)
			}
		}
	}
	return elems, nil
}

func elementID(raw json.RawMessage, field string, i int) string {
	var h struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	_ = json.Unmarshal(raw, &h)
	switch {
	case h.ID != "":
		return h.ID
	case h.Name != "":
		return h.Name
	}
	return fmt.Sprintf("%s[%d]", field, i)
}

// gapKindFor maps a kind the engine doesn't know to the nearest allowed one. note says
// what was done; kind is "other" when nothing is near.
func gapKindFor(k string) (kind, note string, mapped bool) {
	norm := strings.ToLower(strings.TrimSpace(k))
	norm = strings.NewReplacer(" ", "_", "-", "_").Replace(norm)
	if slices.Contains(spec.GapKinds, norm) {
		return norm, "", norm != k
	}
	for _, a := range spec.GapKinds {
		if a != "other" && norm != "" && (strings.HasPrefix(norm, a) || strings.HasPrefix(a, norm)) {
			return a, fmt.Sprintf("kind %q is not allowed; recorded as %q", k, a), true
		}
	}
	return "other", fmt.Sprintf("kind %q is not allowed; recorded as \"other\" with the original word kept in the text", k), true
}

// intakeOutcome is what one intake record call did.
type intakeOutcome struct {
	merged   spec.Plan
	accepted int
	notes    []string
	rejected []string
}

// refusal is the one reply that lists every rejected element.
func (o intakeOutcome) refusal() string {
	if len(o.rejected) == 0 {
		return ""
	}
	head := "NOT RECORDED"
	if o.accepted > 0 {
		head = fmt.Sprintf("Recorded %d element(s); the %d below were NOT RECORDED", o.accepted, len(o.rejected))
	}
	return fmt.Sprintf("%s. Fix only these and send them again (the file may hold only them, or the whole plan): %s\n- %s", head, planFileCall+":", strings.Join(o.rejected, "\n- "))
}

func (o intakeOutcome) noteLines() string {
	if len(o.notes) == 0 {
		return ""
	}
	return "Adjusted:\n- " + strings.Join(o.notes, "\n- ")
}

// mergeIntake validates the call's elements one by one against the plan as it stands and
// appends a single spec event holding the merged plan. It returns an error only for
// failures that are not about the elements themselves.
func (e *Engine) mergeIntake(h *handle, in RecordInput, gapsOnly bool) (intakeOutcome, error) {
	st := h.st
	out := intakeOutcome{merged: st.SpecPlan}
	o := st.SpecSrc.outline()
	cur := st.SpecPlan
	base := map[string]bool{}
	for _, p := range spec.Validate(cur, o, false) {
		base[p] = true
	}
	reject := func(label, ex string, probs []string) {
		out.rejected = append(out.rejected, fmt.Sprintf("%s: %s. Example: %s", label, strings.Join(probs, "; "), ex))
	}
	try := func(piece spec.Plan, label, ex string, after func(*spec.Plan)) {
		m := spec.Merge(cur, piece)
		if after != nil {
			after(&m)
		}
		var fresh []string
		for _, p := range spec.Validate(m, o, false) {
			if !base[p] {
				fresh = append(fresh, p)
			}
		}
		if len(fresh) > 0 {
			reject(label, ex, fresh)
			return
		}
		cur = m
		out.accepted++
	}
	decode := func(field string, raw json.RawMessage, ex string, each func(i int, el json.RawMessage, label string)) {
		elems, err := elementsOf(raw)
		if err != nil {
			out.rejected = append(out.rejected, fmt.Sprintf("%s: not a JSON array of objects (%v). Example: [%s]. Send it as a file: %s", field, err, ex, planFileCall))
			return
		}
		if notObjects(raw) {
			out.rejected = append(out.rejected, fmt.Sprintf("%s: the elements arrived as %s, not JSON objects: the call's arguments weren't valid JSON (keys must be quoted, every key needs a value). Send real objects, e.g. [%s], as a file: %s", field, clip(string(raw), 80), ex, planFileCall))
			return
		}
		for i, el := range elems {
			label := fmt.Sprintf("%s %s", strings.TrimSuffix(field, "s"), elementID(el, field, i))
			if notObjects([]byte("[" + string(el) + "]")) {
				reject(label, ex, []string{fmt.Sprintf("this element arrived as %s, not a JSON object", clip(string(el), 60))})
				continue
			}
			each(i, el, label)
		}
	}
	if !gapsOnly {
		before := len(out.rejected)
		decode("parts", in.Parts, exPart, func(_ int, el json.RawMessage, label string) {
			var p spec.Part
			if err := decodeStrict(el, &p); err != nil {
				reject(label, exPart, []string{err.Error()})
				return
			}
			try(spec.Plan{Parts: []spec.Part{p}}, label, exPart, nil)
		})
		partRefused := len(out.rejected) > before
		decode("questions", in.Questions, exQuestion, func(_ int, el json.RawMessage, label string) {
			var q spec.Question
			if err := decodeStrict(el, &q); err != nil {
				reject(label, exQuestion, []string{err.Error()})
				return
			}
			try(spec.Plan{Questions: []spec.Question{q}}, label, exQuestion, nil)
		})
		if elems, err := elementsOf(in.DoneChecks); err != nil || len(elems) > 0 {
			var dcs []spec.DoneCheck
			if err == nil && notObjects(in.DoneChecks) {
				out.rejected = append(out.rejected, fmt.Sprintf("done_checks: the elements arrived as %s, not JSON objects: the call's arguments weren't valid JSON. Send real objects, e.g. [%s], as a file: %s", clip(string(in.DoneChecks), 80), exDone, planFileCall))
				elems = nil
			}
			if err != nil {
				out.rejected = append(out.rejected, fmt.Sprintf("done_checks: not a JSON array of objects (%v). Example: [%s]", err, exDone))
			}
			for i, el := range elems {
				var d spec.DoneCheck
				if derr := decodeStrict(el, &d); derr != nil {
					reject("done check "+elementID(el, "done_checks", i), exDone, []string{derr.Error()})
					continue
				}
				dcs = append(dcs, d)
			}
			if len(dcs) > 0 {
				try(spec.Plan{DoneChecks: dcs}, "done_checks", `[`+exDone+`]`, nil)
			}
		}
		if len(in.Context) > 0 {
			try(spec.Plan{Context: in.Context}, "context", `["S2","S5"]`, nil)
		}
		if len(in.Constraints) > 0 {
			try(spec.Plan{Constraints: in.Constraints}, "constraints", `["Stack: TypeScript, Vitest"]`, nil)
		}
		switch {
		case len(in.Manual) > 0 && partRefused: // its numbers count the refused part's lines too
			out.rejected = append(out.rejected, "manual: not recorded, because its numbers count the lines of a part that was refused. Send it again with that part. "+lineCount(cur))
		case in.Manual != nil: // an empty list takes every mark back
			try(spec.Plan{Manual: in.Manual}, "manual", `[3,7]`, nil)
		}
		if len(bytes.TrimSpace(in.App)) > 0 {
			var a journey.App
			if err := decodeStrict(in.App, &a); err != nil {
				reject("app", exApp, []string{err.Error()})
			} else {
				try(spec.Plan{App: &a}, "app", exApp, nil)
			}
		}
		decode("journeys", in.Journeys, exJourney, func(_ int, el json.RawMessage, label string) {
			var j journey.Journey
			if err := decodeStrict(el, &j); err != nil {
				reject(label, exJourney, []string{err.Error()})
				return
			}
			try(spec.Plan{Journeys: []journey.Journey{j}}, label, exJourney, nil)
		})
		decode("extras", in.Extras, exExtra, func(_ int, el json.RawMessage, label string) {
			var x spec.Extra
			if err := decodeStrict(el, &x); err != nil {
				reject(label, exExtra, []string{err.Error()})
				return
			}
			if why := st.offeredFirst(&x); why != "" {
				reject(label, exExtra, []string{why})
				return
			}
			try(spec.Plan{Extras: []spec.Extra{x}}, label, exExtra, nil)
		})
	}
	decode("gaps", in.Gaps, exGap, func(_ int, el json.RawMessage, label string) {
		var g spec.Gap
		if err := decodeStrict(el, &g); err != nil {
			reject(label, exGap, []string{err.Error()})
			return
		}
		if kind, note, mapped := gapKindFor(g.Kind); mapped {
			if note != "" {
				out.notes = append(out.notes, fmt.Sprintf("gap %s: %s", g.ID, note))
			}
			if kind == "other" && g.Kind != "other" && strings.TrimSpace(g.Kind) != "" {
				g.Text = clip(fmt.Sprintf("[%s] %s", strings.TrimSpace(g.Kind), g.Text), 300)
			}
			g.Kind = kind
		}
		if note := st.keepAgreed(&g); note != "" {
			out.notes = append(out.notes, note)
		}
		try(spec.Plan{Gaps: []spec.Gap{g}}, label, exGap, func(m *spec.Plan) { applyGapQuestions(m, []spec.Gap{g}) })
	})
	if out.accepted > 0 {
		if err := applyPreset(st.Root, h.charter.Preset, &cur); err != nil {
			return out, err
		}
		if !gapsOnly {
			cur.Assets = planAssets(context.Background(), st.Root, readSpecText(st.Root, st.SpecSrc.Path), cur, h.charter.Team.Shared())
		}
		if err := h.append("spec", "", cur); err != nil {
			return out, err
		}
		if err := h.checkBrowser(cur); err != nil {
			return out, err
		}
	}
	out.merged = cur
	return out, nil
}

// intakeWritablePath reports whether rel (repo-relative) is a plan file an intake may
// write: docs/ship/<name>.json, one level deep, or the design draft.
func intakeWritablePath(root, path string) bool {
	if path == "" {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	rel, err := filepath.Rel(canonical(root), canonical(path))
	if err != nil {
		return false
	}
	if filepath.ToSlash(rel) == designDraftPath {
		return true
	}
	dir, name := filepath.Split(rel)
	return filepath.ToSlash(dir) == "docs/ship/" && strings.HasSuffix(name, ".json") && len(name) > len(".json")
}

// lineCount says how manual numbers the accept lines of plan p. A part keeps the place of its
// first sighting, so one that was refused and sent again comes last.
func lineCount(p spec.Plan) string {
	var ps []string
	n := 0
	for _, x := range p.Parts {
		if len(x.Accept) > 0 {
			ps = append(ps, fmt.Sprintf("%s %d-%d", x.ID, n+1, n+len(x.Accept)))
			n += len(x.Accept)
		}
	}
	if len(ps) == 0 {
		return "Lines count from 1 in the order the parts are recorded."
	}
	return fmt.Sprintf("Lines now count %s; a part you add starts at %d.", strings.Join(ps, ", "), n+1)
}
