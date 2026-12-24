package engine

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/spec"
)

// 0.3.5 sections B, C and D: a part starts with the tasks its plan holds, a Builder's
// packet carries the plan's constraints and the design ranges its task names, an earlier
// part's checks rerun at a later part's finish, and the last part audits the whole spec.

// loadPartTasks records, in a spec part item that has no criteria yet, the plan part's
// criteria (each expecting a RED run) and its task plan. It returns the layout text for
// the briefing, with the builder brief when the Lead builds the tasks itself, or "" when
// nothing was loaded: not a part, already loaded, no tasks in the plan, or a question
// still blocks the part (the load is tried again on the next start). It never fails the
// start: a part that can't be laid out here is told to the Lead in a line.
func (e *Engine) loadPartTasks(ctx context.Context, h *handle) string {
	st := h.st
	if st.SpecRole != "part" || st.Mode != "build" || Terminal(st.Status) || len(st.Criteria) > 0 || len(st.Tasks) > 0 {
		return ""
	}
	if e.specGate(st) != "" {
		return ""
	}
	v := e.specViewOf(st.Project, st.Spec)
	_, plan, ok := v.planFor(st)
	if !ok {
		return ""
	}
	part := plan.Part(st.SpecPart)
	if part == nil || len(part.Tasks) == 0 {
		return ""
	}
	tasks, crit := partTasks(*part)
	lay, err := h.layoutTasks(ctx, tasks, crit)
	if err != nil {
		return "The plan's tasks for this part could not be loaded (" + err.Error() + "). Record the criteria and tasks yourself."
	}
	if err := h.recordCriteria(crit); err != nil {
		return "The plan's criteria for this part could not be recorded (" + err.Error() + "). Record them yourself."
	}
	if err := h.recordTasks(lay); err != nil {
		return "The plan's tasks for this part could not be recorded (" + err.Error() + "). Record them yourself."
	}
	text := lay.text
	if !lay.crew && h.charter.BriefOn() {
		text += "\nBuild it yourself with this brief:\n" + strings.TrimRight(string(assets.Brief), "\n")
	}
	return text
}

// partCrewLine is the crew line of a spec part that has no tasks loaded (yet): whether
// Builders can work here, and what it costs.
func partCrewLine(root string, c policy.Charter) string {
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
	return fmt.Sprintf("Crew: the tasks come from the plan; 2+ independent ones writing %d+ files (up to %d Builders at once, each a separate model run).", CrewMinFiles, c.Team.Builders())
}

// ---------- the Builder packet ----------

// packetSpecContext returns the spec-derived parts of a task packet: global constraints,
// design-doc line ranges and the spec accept lines the task's criteria cover. Items that
// aren't spec parts return nothing.
func (h *handle) packetSpecContext(t Task) (constraints, ranges, specLines []string) {
	st := h.st
	if st.SpecRole != "part" {
		return nil, nil, nil
	}
	v := h.e.specViewOf(st.Project, st.Spec)
	_, plan, ok := v.planFor(st)
	if !ok {
		return nil, nil, nil
	}
	constraints = append(slices.Clone(plan.Constraints), prefixAll("Assumed by SHIP: ", assumptionLines(plan))...)
	if f := v.filesFor(st); f != nil && len(t.Design) > 0 {
		if data, err := os.ReadFile(filepath.Join(st.Root, filepath.FromSlash(f.Design.Path))); err == nil {
			ranges = designRanges(f.Design.Path, string(data), t.Design)
		}
	}
	part := plan.Part(st.SpecPart)
	if part == nil {
		return constraints, ranges, nil
	}
	covered := map[int]bool{}
	for _, pt := range part.Tasks {
		if pt.ID != t.ID {
			continue
		}
		for _, tc := range pt.Criteria {
			if slices.Contains(t.Criteria, tc.ID) {
				for _, n := range tc.Covers {
					covered[n] = true
				}
			}
		}
	}
	for i, a := range part.Accept {
		if covered[i+1] {
			specLines = append(specLines, a)
		}
	}
	return constraints, ranges, specLines
}

// designRanges gives, for each section name that is a `## ` heading of the design file,
// "path:first-last (Name)": from the heading to the line before the next `## ` heading,
// without trailing blank lines. Names that aren't headings are skipped.
func designRanges(path, text string, names []string) []string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []string
	for _, name := range names {
		want := strings.ToLower(strings.TrimSpace(name))
		for i, l := range lines {
			if !strings.HasPrefix(l, "## ") || strings.ToLower(strings.TrimSpace(l[3:])) != want {
				continue
			}
			end := len(lines)
			for j := i + 1; j < len(lines); j++ {
				if strings.HasPrefix(lines[j], "## ") {
					end = j
					break
				}
			}
			for end > i+1 && strings.TrimSpace(lines[end-1]) == "" {
				end--
			}
			out = append(out, fmt.Sprintf("%s:%d-%d (%s)", path, i+1, end, strings.TrimSpace(l[3:])))
			break
		}
	}
	return out
}

// ---------- regression guard ----------

// regressionGuard reruns, on the current tree, the distinct checks of every criterion of
// every earlier finished part of the same run, unless the charter's done checks ran green
// in this finish (they cover earlier parts). A failure is reported as missing. Runs are
// recorded like done checks and never count as this item's own evidence. A command this
// finish already ran (ran) is not run again: a second run would replace the cited one.
func (h *handle) regressionGuard(ctx context.Context, res *FinishResult, ran map[string]*RunOutput) {
	st := h.st
	if st.SpecRole != "part" {
		return
	}
	if len(h.charter.DoneChecks) > 0 && !slices.ContainsFunc(res.Missing, func(m string) bool { return strings.HasPrefix(m, "done check ") }) {
		return
	}
	v := h.e.specViewOf(st.Project, st.Spec)
	var earlier []*State
	for _, p := range v.parts {
		if p.Item == st.Item || !p.Created.Before(st.Created) {
			continue
		}
		if p.run() != st.run() { // another run: its code may be gone
			continue
		}
		if p.Status == StVerified || p.Status == StChecked || p.Status == StReadyForReview {
			earlier = append(earlier, p)
		}
	}
	sort.SliceStable(earlier, func(i, j int) bool { return earlier[i].Created.Before(earlier[j].Created) })
	seen := map[string]bool{}
	for _, c := range st.Criteria {
		if _, rel, err := within(st.Root, c.Cwd); err == nil {
			seen[evidence.CommandKey(c.Check, rel)] = true
		}
	}
	for _, p := range earlier {
		for _, c := range p.Criteria {
			dir, rel, err := within(st.Root, c.Cwd)
			if err != nil {
				continue
			}
			key := evidence.CommandKey(c.Check, rel)
			if seen[key] {
				continue
			}
			seen[key] = true
			if h.passedNow(c, dir, key, res.Snapshot) != nil {
				continue // it passed on exactly these files
			}
			label := fmt.Sprintf("Earlier part %s (%s) %s", p.SpecPart, p.Item, c.ID)
			out := ran[key]
			if out == nil {
				in := RunInput{Item: st.Item, Command: c.Check, Cwd: c.Cwd, Purpose: "done"}
				out, err = h.execute(ctx, c.Check, dir, rel, in, nil, nil)
			}
			switch {
			case err != nil:
				res.Missing = append(res.Missing, label+": could not rerun `"+c.Check+"`: "+err.Error())
				return
			case out.Refused != "":
				res.Missing = append(res.Missing, label+": "+out.Refused)
			case !evidence.IsPass(out.Evidence):
				line := fmt.Sprintf("%s fails now: `%s` – this part broke it. Fix it, then finish again. %s", label, c.Check, failHint(out.Tail))
				res.Missing = append(res.Missing, line)
				res.Regressions = append(res.Regressions, Regression{Line: line, Part: p.SpecPart, Item: p.Item, Command: c.Check, Tail: out.Tail})
			}
		}
	}
}

// ---------- finish text ----------

// nextPartBlock is the keep-going block of a finished part: the next part and whether to
// start it now or stop.
func nextPartBlock(v *specView, plan spec.Plan, next string, c policy.Charter) string {
	p := plan.Part(next)
	s := fmt.Sprintf("Next part: %s %s.\n", next, clip(p.Title, 60))
	if c.Spec.PauseBetweenParts {
		return s + "Stop here: tell the user one line; they continue with /ship continue.\n"
	}
	return s + fmt.Sprintf("Call ship_next(project=%s, spec=%s). Don't wait for the user.\n", v.root, v.path)
}

// specAudit is the end-of-spec block: how far the parts got, each accept line mapped to
// the run that proves it, the done checks and the commit command.
// res is the finish of last, the part that was finished last: its done checks ran on
// everything that was built. problems (0.3.10, see specProblems) are what keeps a built spec from being verified.
func specAudit(v *specView, plan spec.Plan, c policy.Charter, last string, res *FinishResult, problems []string) string {
	var checked, review, other []string
	for _, p := range plan.Parts {
		switch v.status(p.ID).Status {
		case StVerified:
		case StChecked:
			checked = append(checked, p.ID)
		case StReadyForReview:
			review = append(review, p.ID)
		default:
			other = append(other, p.ID)
		}
	}
	var b strings.Builder
	switch {
	case len(problems) > 0:
		b.WriteString("SPEC NOT VERIFIED YET. " + strings.Join(problems, " ") + "\n")
	case len(checked) > 0:
		b.WriteString("SPEC CHECKED, NOT REVIEWED. Every part's checks passed, but " + strings.Join(checked, ", ") + " had no independent review. " + capitalize(notReviewedWhy(c)) + ". Don't call the spec verified.\n")
	case len(review) > 0 || len(other) > 0:
		b.WriteString("SPEC FINISHED, NOT FULLY VERIFIED.\n")
	default:
		b.WriteString("SPEC VERIFIED. Every part is verified.\n")
	}
	if len(review) > 0 {
		b.WriteString("Awaiting the owner's review: " + v.reviewAsks(review) + ".\n")
	}
	eyes := eyeLines(plan)
	for _, p := range plan.Parts {
		pi := v.parts[p.ID]
		covers := map[int][]string{}
		for _, t := range p.Tasks {
			for _, c := range t.Criteria {
				for _, n := range c.Covers {
					covers[n] = append(covers[n], c.ID)
				}
			}
		}
		for i := range p.Accept {
			eye := eyes[p.ID][i+1]
			var proofs []string
			proven := false
			for _, id := range covers[i+1] {
				r := (*evidence.Record)(nil)
				if pi != nil {
					r = provenBy(pi, id)
				}
				switch {
				case r == nil:
					proofs = append(proofs, id+" NOT PROVEN")
				case eye:
					proofs = append(proofs, fmt.Sprintf("%s passed (run %s%s)", id, r.ID, auditNote(pi, id)))
				default:
					proven = true
					proofs = append(proofs, fmt.Sprintf("%s (run %s%s)", id, r.ID, auditNote(pi, id)))
				}
			}
			line := strings.Join(proofs, ", ")
			switch {
			case eye && line != "":
				line = "needs your eyes; " + line
			case eye:
				line = "needs your eyes"
			case !proven:
				line = "NOT PROVEN"
			}
			fmt.Fprintf(&b, "%s #%d ← %s\n", p.ID, i+1, line)
		}
	}
	if m := manualLines(plan); len(m) > 0 {
		b.WriteString("Needs your eyes (a test can't judge these):\n- " + strings.Join(m, "\n- ") + "\n")
	}
	for _, p := range plan.Parts {
		if pi := v.parts[p.ID]; pi != nil {
			for _, l := range weakLines(pi, nil) {
				b.WriteString("Weak proof: " + p.ID + " " + strings.TrimSuffix(l, ": weak proof, it can't show that this part works.") + ".\n")
			}
		}
	}
	for _, l := range res.Proof {
		if strings.HasPrefix(l, "done check ") {
			b.WriteString(strings.Replace(l, "on current snapshot", "on the files of "+last+", the part finished last", 1) + "\n")
		}
	}
	if v.planned != nil {
		b.WriteString(firstPassLines(v.firstPasses(plan, v.planned.run())))
		if l := v.chatDecisions(v.planned.run()); len(l) > 0 {
			b.WriteString("Decided by the owner in chat: " + strings.Join(l, "; ") + ".\n")
		}
	}
	when := ""
	if len(review) > 0 {
		when = " (once no part waits for the review)"
	}
	b.WriteString("Commit" + when + ": ship commit --spec " + v.path + "\n")
	return b.String()
}

// partPointer is what a part's ship_finish prints instead of the full handoff.
func (e *Engine) partPointer(h *handle, res *FinishResult) string {
	st := h.st
	next := NextAction(st, h.charter, "")
	if partDoneStatus(res.Status) {
		v := e.specViewOf(st.Project, st.Spec)
		if _, plan, ok := v.planFor(st); ok {
			switch n, _ := v.next(plan); {
			case n != "" && h.charter.Spec.PauseBetweenParts:
				next = "Stop here: tell the user one line; they continue with /ship continue."
			case n != "":
				next = fmt.Sprintf("call ship_next(project=%s, spec=%s) for %s. Don't wait for the user.", st.Root, st.Spec, n)
			case res.Status == StReadyForReview:
				next = NextAction(st, h.charter, "")
			default:
				next = fmt.Sprintf("the spec has no part left to start. The user commits with `ship commit --spec %s`.", st.Spec)
			}
		}
	}
	out := fmt.Sprintf("Item %s (part %s of %s): %s.\nNext: %s\nFull handoff: ship_status(item, full=true) (CLI: `ship handoff %s`)\n",
		st.Item, st.SpecPart, st.Spec, res.Status, next, st.Item)
	if l := h.commitLine(); l != "" {
		out = l + "\n" + out
	}
	if len(st.RunChecks) > 0 {
		v := e.specViewOf(st.Project, st.Spec)
		if _, plan, ok := v.planFor(st); ok {
			out += firstPassLines(v.firstPasses(plan, st.run()))
		}
	}
	return out
}

// partTerminalNext is the next action of a finished part item: the spec's next step.
func partTerminalNext(s *State, c policy.Charter) string {
	step := fmt.Sprintf("Part %s is %s. ", s.SpecPart, s.Status)
	if c.Spec.PauseBetweenParts {
		step += "Stop here: tell the user one line; they continue with /ship continue."
	} else {
		step += fmt.Sprintf("Call ship_next(project=%s, spec=%s) now; don't wait for the user. When it says done, the user commits with `ship commit --spec %s`.", s.Root, s.Spec, s.Spec)
	}
	if (s.Status == StVerified || s.Status == StChecked) && c.SpecCommit() != "branch" {
		step += fmt.Sprintf(" This part alone: the user runs `ship commit %s`. You never commit.", s.Item)
	}
	return step
}

func counted(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", n, word)
}

// partSummaryText is a finished part's deterministic summary, at most 1 KB.
func partSummaryText(st *State, plan spec.Plan, files []string) string {
	var b strings.Builder
	list := strings.Join(files, ", ")
	if len(files) > 15 {
		n := map[string]int{}
		for _, f := range files {
			n[path.Dir(f)+"/"]++
		}
		dirs := slices.Sorted(maps.Keys(n))
		for i, d := range dirs {
			dirs[i] = fmt.Sprintf("%s (%d)", d, n[d])
		}
		list = strings.Join(dirs, ", ")
	}
	fmt.Fprintf(&b, "%s: %s: %s.\n", st.SpecPart, counted(len(files), "file"), list)
	add := func(label string, items []string, n int) {
		if len(items) > 0 {
			b.WriteString(label + ": " + clip(strings.Join(items, "; "), n) + "\n")
		}
	}
	var produces, proved, setup, risks []string
	for _, t := range st.Tasks {
		produces = append(produces, t.Produces...)
	}
	for _, c := range st.Criteria {
		proved = append(proved, c.ID+" "+clip(c.Expect, 50))
	}
	for _, r := range st.SetupRuns {
		if r.OK && r.Task == "" {
			setup = append(setup, r.Command)
		}
	}
	if st.Crew != nil {
		for _, a := range st.Crew.Attempts {
			if a.Report != nil && a.Report.Risks != "" && st.Crew.Current(a.Task) == a {
				risks = append(risks, a.Task+": "+a.Report.Risks)
			}
		}
	}
	add("Produces", produces, 160)
	add("Proved", proved, 220)
	add("Setup ran", setup, 100)
	add("Assumed", assumptionLines(plan), 200)
	add("Risks", risks, 200)
	return clip(b.String(), 1021)
}

// recordPartSummary stores the part_summary event.
func (h *handle) recordPartSummary(ctx context.Context) (string, error) {
	files, err := ownFiles(ctx, h, h.st)
	if err != nil {
		return "", err
	}
	_, plan, _ := h.e.specViewOf(h.st.Project, h.st.Spec).planFor(h.st)
	text := partSummaryText(h.st, plan, files)
	return text, h.append("part_summary", "", map[string]string{"text": text})
}

// earlierParts: summaries of the parts this one depends on (transitively), newest first, <= 2 KB.
func (h *handle) earlierParts() string {
	st := h.st
	v := h.e.specViewOf(st.Project, st.Spec)
	_, plan, ok := v.planFor(st)
	if st.SpecRole != "part" || !ok {
		return ""
	}
	seen := map[string]bool{}
	for todo := []string{st.SpecPart}; len(todo) > 0; todo = todo[1:] {
		if p := plan.Part(todo[0]); p != nil {
			for _, d := range p.DependsOn {
				if !seen[d] {
					seen[d] = true
					todo = append(todo, d)
				}
			}
		}
	}
	var deps []*State
	for id := range seen {
		if d := v.parts[id]; d != nil && d.PartSummary != "" && d.run() == st.run() {
			deps = append(deps, d)
		}
	}
	slices.SortFunc(deps, func(a, b *State) int { return b.Created.Compare(a.Created) })
	var out []string
	for _, d := range deps {
		out = append(out, d.PartSummary)
	}
	return clip(strings.Join(out, "\n"), 2040)
}

// partSay: "P2 verified: 9 files, 6 checks, committed to ship/spec (abc1234)".
func (h *handle) partSay(ctx context.Context) string {
	st := h.st
	files, _ := ownFiles(ctx, h, st)
	checks := 0
	if st.LastFinish != nil {
		checks = len(st.LastFinish.EvidenceIDs)
		for _, id := range st.LastFinish.EvidenceIDs {
			if id == "" {
				checks-- // an advisory check cites nothing
			}
		}
	}
	out := fmt.Sprintf("%s %s: %s, %s", st.SpecPart, st.Status, counted(len(files), "file"), counted(checks, "check"))
	if bc := st.BranchCommit; bc != nil {
		out += ", " + bc.line()
	}
	return out
}

// line: "committed to ship/spec (abc1234)", with the files the owner should know about.
func (bc *BranchCommit) line() string {
	out := "no changes to commit: " + bc.Branch + " already has its files"
	if !bc.None {
		out = fmt.Sprintf("committed to %s (%s)", bc.Branch, bc.Commit[:min(7, len(bc.Commit))])
	}
	if len(bc.Extra) > 0 {
		out += "; that includes files outside its tasks: " + listFiles(bc.Extra, 6)
	}
	if len(bc.Left) > 0 {
		out += "; NOT committed, no task of it writes them: " + listFiles(bc.Left, 6)
	}
	return out
}
