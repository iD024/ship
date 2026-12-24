package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/spec"
)

// A floor under the spec. A line check (a hint for the Lead and a
// number for the owner), gaps the Lead finds (asked or assumed), and stack presets.

// The line check's word lists: an acceptance line is testable when it names a trigger
// and an observable result, and a criterion with a command covers it.
var reFloorID = regexp.MustCompile(`^[A-Z]-[a-z]+$`)

var (
	lineTrigger = regexp.MustCompile(`(?i)\b(when|if|after|before|given|on|once|while)\b`)
	resultVerbs = []string{"shows", "displays", "returns", "saves", "stores", "creates", "sends", "opens", "exits", "prints", "writes", "rejects", "navigates", "contains", "is", "are", "has"}
	lineResult  = regexp.MustCompile(`(?i)\b(` + strings.Join(resultVerbs, "|") + `)\b`)
)

// acceptLine is one acceptance line of the plan, numbered 1.. across the parts in plan
// order (the numbers Plan.Manual and Gap.Line use).
type acceptLine struct {
	N        int
	Part     string
	Text     string
	Testable bool
}

func acceptLines(p spec.Plan) []acceptLine {
	var out []acceptLine
	for _, x := range p.Parts {
		for i, a := range x.Accept {
			covered := false
			for _, t := range x.Tasks {
				for _, c := range t.Criteria {
					covered = covered || (slices.Contains(c.Covers, i+1) && strings.TrimSpace(c.Check) != "")
				}
			}
			out = append(out, acceptLine{len(out) + 1, x.ID, a, lineTrigger.MatchString(a) && lineResult.MatchString(a) && covered})
		}
	}
	return out
}

// Words for how something looks or feels. Without one a line counts as measurable: a line
// that is missed is better than a real check that is waved through.
var reEyes = regexp.MustCompile(`(?i)\b(looks?|feels?) (\w+ly |very |and |quite |really )*(tidy|neat|clean|good|nice|great|fine|right|modern|professional|polished|pretty|beautiful|friendly|simple|balanced|elegant|attractive|natural|consistent|inviting|calm|pleasant|smooth|fast|responsive|clear)\b` +
	`|\b(is|are|stays?) (\w+ly |very |and )*(tidy|good-looking|well[- ]designed)\b` +
	`|\b(pleasant|pleasing|appealing|attractive|beautiful|elegant|intuitive|aesthetic(ally|s)?|user[- ]friendly|visually (balanced|clear|consistent))\b` +
	`|\beasy (to (read|use|understand)|on the eyes?)\b`)

// Text the line quotes says nothing about the line itself.
var reQuotedText = regexp.MustCompile("\"[^\"]*\"|“[^”]*”|`[^`]*`|(^|\\s)'[^']*'")

// needsEyes reports whether an acceptance line is about how something looks or feels. A
// test that passes doesn't prove such a line: it can only read the text of the files.
func needsEyes(line string) bool {
	return reEyes.MatchString(reQuotedText.ReplaceAllString(line, " "))
}

// eyeLines are, per part, the 1-based accept lines a person must judge: the ones the plan
// marks as manual and the ones needsEyes finds.
func eyeLines(p spec.Plan) map[string]map[int]bool {
	out := map[string]map[int]bool{}
	n := 0
	for _, x := range p.Parts {
		out[x.ID] = map[int]bool{}
		for i, a := range x.Accept {
			if n++; slices.Contains(p.Manual, n) || needsEyes(a) {
				out[x.ID][i+1] = true
			}
		}
	}
	return out
}

// manualLines are the lines only a person can judge, for the final report ("needs your eyes").
func manualLines(p spec.Plan) []string {
	var out []string
	eyes := eyeLines(p)
	for _, x := range p.Parts {
		for i, a := range x.Accept {
			if eyes[x.ID][i+1] {
				out = append(out, fmt.Sprintf("%s #%d: %s", x.ID, i+1, clip(a, 200)))
			}
		}
	}
	return out
}

// ---------- gaps ----------

// gapQuestionID is the id of the question a changes_build gap becomes: G1 -> Q901.
func gapQuestionID(g spec.Gap) string {
	n, _ := strconv.Atoi(strings.TrimPrefix(g.ID, "G"))
	return fmt.Sprintf("Q9%02d", n)
}

func isGapQuestion(p spec.Plan, qid string) bool {
	return slices.ContainsFunc(p.Gaps, func(g spec.Gap) bool { return g.ChangesBuild && gapQuestionID(g) == qid })
}

// recordGaps merges gaps into an intake's plan: a gap that changes the build becomes a
// question whose assumption is its recommendation, the others stay assumptions.
func (e *Engine) recordGaps(h *handle, in RecordInput) (string, error) {
	st := h.st
	if st.SpecRole != "intake" || st.SpecSrc == nil {
		return "", fmt.Errorf("gap: only on a spec intake item (ship_start with spec=PATH)")
	}
	if len(in.Gaps) == 0 {
		return "", fmt.Errorf("gap: %s. It holds {\"gaps\":[%s]} (kind: %s)", gapFileCall, exGap, strings.Join(spec.GapKinds, "|"))
	}
	res, err := e.mergeIntake(h, in, true)
	if err != nil {
		return "", err
	}
	asked, assumed := gapCounts(res.merged)
	out := fmt.Sprintf("Gaps now: %d (%d asked, %d assumed).", len(res.merged.Gaps), asked, assumed)
	for _, s := range []string{res.noteLines(), res.refusal()} {
		if s != "" {
			out += "\n" + s
		}
	}
	return out, nil
}

// applyGapQuestions makes a question of every gap that changes the build (and drops the
// question of a gap that no longer does).
func applyGapQuestions(merged *spec.Plan, gs []spec.Gap) {
	for _, g := range gs {
		qid := gapQuestionID(g)
		merged.Questions = slices.DeleteFunc(merged.Questions, func(q spec.Question) bool { return q.ID == qid })
		if g.ChangesBuild {
			text := g.Text
			if g.Line > 0 {
				text = clip(fmt.Sprintf("L%d: %s", g.Line, g.Text), 300)
			}
			merged.Questions = append(merged.Questions, spec.Question{ID: qid, Text: text, Assume: g.Recommended})
		}
	}
}

func gapCounts(p spec.Plan) (asked, assumed int) {
	for _, g := range p.Gaps {
		if g.ChangesBuild {
			asked++
		} else {
			assumed++
		}
	}
	return
}

// assumptionLines are the gaps SHIP assumes (they don't change the build): the design
// file, the part briefing and the task packet all carry them.
func assumptionLines(p spec.Plan) []string {
	var out []string
	for _, g := range p.Gaps {
		if !g.ChangesBuild {
			line := fmt.Sprintf("%s: %s", g.ID, clip(g.Text, 160))
			if g.Line > 0 {
				line = fmt.Sprintf("%s (line %d): %s", g.ID, g.Line, clip(g.Text, 160))
			}
			out = append(out, line+" -> "+clip(g.Recommended, 160))
		}
	}
	return out
}

// rewriteLines show a gap's recommended rewrite next to an untestable acceptance line.
func rewriteLines(p spec.Plan) []string {
	var out []string
	lines := acceptLines(p)
	for _, g := range p.Gaps {
		if g.Kind == "other" && g.Line >= 1 && g.Line <= len(lines) && !lines[g.Line-1].Testable && g.Recommended != "" {
			out = append(out, fmt.Sprintf("L%d %q: not testable as written; suggested rewrite: %s", g.Line, clip(lines[g.Line-1].Text, 80), clip(g.Recommended, 200)))
		}
	}
	return out
}

// healthLine is the owner's number in the SPEC PLANNED summary.
func healthLine(p spec.Plan) string {
	lines := acceptLines(p)
	n := 0
	for _, l := range lines {
		if l.Testable {
			n++
		}
	}
	asked, assumed := gapCounts(p)
	preset := "none"
	if pr := presetByName(p.Preset); len(pr.Floor) > 0 {
		preset = fmt.Sprintf("%s (%d floor checks)", pr.Name, len(pr.Floor))
	}
	return fmt.Sprintf("Spec health: %d of %d lines testable · %d gaps (%d asked, %d assumed) · preset %s", n, len(lines), len(p.Gaps), asked, assumed, preset)
}

// gapChecklist is the fixed list of what to look for, at most 6 lines. The last names the
// preset's floor ids no criterion covers yet.
func gapChecklist(p spec.Plan) string {
	last := "preset floor items not covered: none"
	if u := uncoveredFloor(p); len(u) > 0 {
		last = "preset floor items not covered (cover with a criterion's floor:[id], or the owner skips): " + strings.Join(u, "; ")
	}
	return "Gaps to look for (put them in the plan file's gaps, or a later one alone in docs/ship/gaps.json: ship_record(kind=gap, file=\"docs/ship/gaps.json\"); changes_build true = asked in the batch, false = assumed):\n" +
		"1. error paths per user story: empty, invalid, offline, slow, permission denied\n" +
		"2. screen states: empty, loading, error\n" +
		"3. data and storage\n" +
		"4. platform and versions\n" +
		"5. contradictions in the spec\n" +
		"6. " + last
}

// ---------- presets ----------

type presetCheck struct {
	Name    string `json:"name"`
	Command string `json:"command,omitempty"`
	Script  string `json:"script,omitempty"` // an npm script, used when package.json has it
	When    string `json:"when,omitempty"`   // a file that must exist
}

// Preset is a stack preset from assets/presets/presets.json.
type Preset struct {
	Name   string `json:"name"`
	Detect struct {
		Files []string `json:"files"`
		Match string   `json:"match"`
	} `json:"detect"`
	DoneChecks []presetCheck `json:"done_checks"`
	Floor      []struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	} `json:"floor"`
	SpecialistChecks []string `json:"specialist_checks"`
}

var allPresets = sync.OnceValue(func() []Preset {
	var ps []Preset
	if err := json.Unmarshal(assets.Presets, &ps); err != nil {
		panic("presets.json: " + err.Error())
	}
	return ps
})

func presetByName(name string) Preset {
	for _, p := range allPresets() {
		if p.Name == name {
			return p
		}
	}
	return Preset{Name: "none"}
}

// DetectPreset picks the first preset whose detect files exist (and contain its match).
// With none, it is the generic preset.
func DetectPreset(root string) Preset {
	for _, p := range allPresets() {
		if len(p.Detect.Files) == 0 {
			return p
		}
		re := regexp.MustCompile(".")
		if p.Detect.Match != "" {
			re = regexp.MustCompile(p.Detect.Match)
		}
		for _, f := range p.Detect.Files {
			if b, err := os.ReadFile(filepath.Join(root, f)); err == nil && re.Match(b) {
				return p
			}
		}
	}
	return Preset{Name: "none"}
}

// resolvePreset applies the charter's preset key: "" or "auto" detects, "none" turns the
// preset off, anything else must be a preset name.
func resolvePreset(root, key string) (Preset, error) {
	switch key {
	case "", "auto":
		return DetectPreset(root), nil
	case "none":
		return Preset{Name: "none"}, nil
	}
	if p := presetByName(key); p.Name == key {
		return p, nil
	}
	var names []string
	for _, p := range allPresets() {
		names = append(names, p.Name)
	}
	return Preset{}, fmt.Errorf(`charter "preset" is %q; use "auto", "none" or one of %s`, key, strings.Join(names, ", "))
}

// presetText is the preset's briefing: its floor and done checks, at most 800 bytes.
func presetText(p Preset) string {
	if len(p.Floor) == 0 {
		return ""
	}
	var fl []string
	for _, f := range p.Floor {
		fl = append(fl, f.ID+": "+f.Text)
	}
	return fmt.Sprintf("Preset %s. Floor, each covered by a criterion with floor:[id] or skipped by the owner: %s.", p.Name, strings.Join(fl, "; "))
}

// presetChecks are the preset's done checks that apply to the repo at root.
func presetChecks(root string, p Preset) []spec.DoneCheck {
	var scripts map[string]string
	if b, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		var pj struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(b, &pj) == nil {
			scripts = pj.Scripts
		}
	}
	var out []spec.DoneCheck
	for _, c := range p.DoneChecks {
		if c.When != "" {
			if _, err := os.Stat(filepath.Join(root, c.When)); err != nil {
				continue
			}
		}
		cmd := c.Command
		if c.Script != "" {
			if _, ok := scripts[c.Script]; !ok {
				continue
			}
			cmd = "npm run " + c.Script
		}
		if cmd != "" && !slices.ContainsFunc(out, func(d spec.DoneCheck) bool { return d.Command == cmd }) && len(out) < spec.MaxDoneChecks {
			out = append(out, spec.DoneCheck{Name: c.Name, Command: cmd})
		}
	}
	return out
}

// applyPreset records the preset on the plan and proposes its done checks when the plan
// has none. It runs on every spec record, so a stack created later is still seen.
func applyPreset(root, key string, p *spec.Plan) error {
	pr, err := resolvePreset(root, key)
	if err != nil {
		return err
	}
	p.Preset = pr.Name
	if len(p.DoneChecks) == 0 {
		p.DoneChecks = presetChecks(root, pr)
	}
	return nil
}

// uncoveredFloor lists "id: text" of the preset's floor items no criterion covers.
func uncoveredFloor(p spec.Plan) []string {
	var out []string
	for _, f := range presetByName(p.Preset).Floor {
		covered := false
		for _, x := range p.Parts {
			for _, t := range x.Tasks {
				for _, c := range t.Criteria {
					covered = covered || slices.Contains(c.Floor, f.ID)
				}
			}
		}
		if !covered {
			out = append(out, f.ID+": "+f.Text)
		}
	}
	return out
}

// floorProblems refuses a plan whose preset floor id is neither covered nor skipped by
// the owner (a user_chat decision with ref=<id> and text starting "skip").
func floorProblems(p spec.Plan, notes []Note) []string {
	var out []string
	for _, u := range uncoveredFloor(p) {
		id, text, _ := strings.Cut(u, ": ")
		skipped := slices.ContainsFunc(notes, func(n Note) bool {
			return n.Kind == "decision" && n.Source == "user_chat" && n.Ref == id && strings.HasPrefix(strings.ToLower(strings.TrimSpace(n.Text)), "skip")
		})
		if !skipped {
			out = append(out, fmt.Sprintf("preset %s floor %s (%s) is covered by no criterion: add floor:[%q] to the criterion that proves it, or ask the owner and record their \"skip\" with ship_record(kind=decision, source=user_chat, ref=%s)", p.Preset, id, text, id, id))
		}
	}
	return out
}

func prefixAll(pre string, ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = pre + s
	}
	return out
}

// interfaceOwners lists each produced interface with its owner task, "Cart (P1/T1)".
func interfaceOwners(p spec.Plan) []string {
	var out []string
	for _, x := range p.Parts {
		for _, t := range x.Tasks {
			for _, n := range t.Produces {
				out = append(out, fmt.Sprintf("%s (%s/%s)", n, x.ID, t.ID))
			}
		}
	}
	return out
}

// floorSummary lists each preset floor id with the task covering it, or "skipped by owner".
func floorSummary(p spec.Plan) string {
	var out []string
	for _, f := range presetByName(p.Preset).Floor {
		who := ""
		for _, x := range p.Parts {
			for _, t := range x.Tasks {
				for _, c := range t.Criteria {
					if who == "" && slices.Contains(c.Floor, f.ID) {
						who = x.ID + "/" + t.ID
					}
				}
			}
		}
		if who == "" {
			who = "skipped by owner"
		}
		out = append(out, f.ID+" ("+f.Text+"): "+who)
	}
	return strings.Join(out, "; ")
}
