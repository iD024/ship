package engine

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/snapshot"
)

func latest(s *State) (snap, tree string) {
	// The newest observation of the tree wins: start, a resume, a run, or a finish attempt.
	snap, tree = s.StartSnapshot, s.StartTree
	seq := -1
	if s.LastReconcile != nil && s.LastReconcile.Tree != "" {
		snap, tree, seq = s.LastReconcile.Snapshot, s.LastReconcile.Tree, s.LastReconcile.Seq
	}
	if n := len(s.Runs); n > 0 {
		last := s.Runs[n-1]
		if s.RunSeq[last.ID] > seq {
			snap, tree, seq = last.Snapshot, last.Tree, s.RunSeq[last.ID]
		}
	}
	if f := s.LastFinish; f != nil && f.Tree != "" && f.Seq > seq {
		snap, tree = f.Snapshot, f.Tree
	}
	return
}

// NextAction is the one recommended next step.
func NextAction(s *State, c policy.Charter, snap string) string {
	if snap == "" {
		snap, _ = latest(s)
	}
	next := nextAction(s, c, snap)
	if s.Status == StReadyForReview && !s.PolicyPending {
		if p := reviewProblem(s, c, snap); p != "" {
			next = "The pending review no longer stands (" + p + "); call ship_finish again after this. " + next
		}
	}
	return next
}

func nextAction(s *State, c policy.Charter, snap string) string {
	switch {
	case Terminal(s.Status) && s.SpecRole == "intake" && s.Status == StAnswered:
		return "The spec is planned. Call ship_next(project=" + s.Root + ", spec=" + s.Spec + ")."
	case Terminal(s.Status) && s.SpecRole == "part" && (s.Status == StVerified || s.Status == StChecked):
		return partTerminalNext(s, c)
	case s.restarted():
		return "The owner asked to start " + s.SpecPart + " again: call ship_next(project=" + s.Root + ", spec=" + s.Spec + ")."
	case s.SpecRole == "part" && s.Status == StCancelled:
		return s.SpecPart + " was cancelled. When the owner wants it built again: " + chatCall(s.Item, "restart") + ", then call ship_next."
	case Terminal(s.Status):
		next := "Nothing: the item is " + s.Status + ". Start a new item for new work."
		if (s.Status == StVerified || s.Status == StChecked) && (s.Mode == "build" || s.Mode == "debug") {
			next += fmt.Sprintf(" To commit its files, the user runs `ship commit %s` (`--dry-run` previews; `--message \"…\"` sets the message). You never commit.", s.Item)
		}
		return next
	case s.PolicyPending && !readOnly(s.Mode):
		return policyMessage(s)
	case allCutOff(s, ""):
		return "A command was cut off when its SHIP server stopped. SHIP cleans it up on the next ship_finish or ship_next; rerun the command if you still need its result."
	case len(s.Open) > 0:
		return "A command is unresolved. Wait for it or resume after interruption."
	case reviewCurrent(s, c, snap):
		return acceptNext(s, c, snap)
	}
	if b := s.OpenBlockers(); len(b) > 0 {
		return "Blocked: " + b[len(b)-1].Text + " Resolve it (or ask the user), then ship_record(kind=unblock)."
	}
	if s.SpecRole == "intake" {
		return intakeNext(s)
	}
	if s.Mode == "answer" {
		return "Answer the question with sources (read-only; no file changes), then ship_finish with a short summary."
	}
	if s.Mode == "review" {
		return reviewModeNext(s, snap)
	}
	if s.Mode == "design" {
		return designNext(s, snap)
	}
	if len(s.Criteria) == 0 {
		record := "Record acceptance criteria with ship_record(kind=criteria): [{id:\"AC1\", expect:\"…\", check:\"<test command>\", expect_red:true}]."
		if s.Mode != "build" {
			return record + " Debug: AC1 is the reproduction."
		}
		// One design ask, then criteria. The test runs showed the design question
		// asked twice around a status lookup; the next action now matches the skill.
		if s.SpecRole == "part" {
			return record + " Take them from the part's acceptance lines and tasks (Spec part section above). The spec, the design and the user's answers are the design: don't ask again; ask only about a question marked OPEN."
		}
		if d := latestUserDecision(s); d != nil {
			return "The user's agreement is recorded (\"" + clip(d.Text, 120) + "\"). Don't ask again: " + record
		}
		return "If a design choice is open, show one short proposal in chat and end your turn; don't call ship_status while you wait. When the user agrees, record their exact words with ship_record(kind=decision, source=user_chat, text=…), then the criteria. If the request is already specific (or the user said \"just build it\"), state your assumptions and " + strings.ToLower(record[:1]) + record[1:]
	}
	// A part the Conductor drives (it has conduct steps) moves on only through
	// ship_next, never a hand-made finish: after an ask the owner's words go there too.
	if s.SpecRole == "part" && s.LastStep != nil {
		n := "Call ship_next(project=" + s.Root + ", spec=" + s.Spec + "): the engine runs the part's checks, fixes and commit."
		if s.LastStep.Action == "ask" {
			n += " It last asked the owner: pass their answer (after a failed fix, their \"fix it\" goes in ship_next(fix=…)). Don't edit product files yourself."
		}
		return n
	}
	if n := crewNext(s, c, snap); n != "" {
		return n
	}
	step := ""
	for _, p := range s.Plan {
		if s.PlanTracked && (p.Status == "doing" || p.Status == "todo") {
			step = fmt.Sprintf(" (plan step %s: %s)", p.ID, p.Title)
			break
		}
	}
	for _, cr := range s.Criteria {
		st := statusOf(s, cr, snap, c.EnvKeys)
		if st.err != nil {
			return fmt.Sprintf("Resolve the working directory for %s: %v", cr.ID, st.err)
		}
		if st.needsRed(s, cr) {
			return fmt.Sprintf("Write a failing test for %s (%s) and run `%s` with ship_run(purpose=red, criterion=%s).%s", cr.ID, cr.Expect, cr.Check, cr.ID, step)
		}
		if st.current != nil {
			continue
		}
		switch {
		case st.last != nil && !evidence.IsPass(*st.last) && st.last.Snapshot == snap && st.stale != nil && s.RunSeq[st.stale.ID] < s.RunSeq[st.last.ID]:
			return fmt.Sprintf("%s passed earlier (%s) but fails on the current tree (%s): a later change broke it. Look at what changed since the pass, fix it, then rerun `%s` (purpose=green, criterion=%s).%s", cr.ID, st.stale.ID, st.last.ID, cr.Check, cr.ID, step)
		case st.lastRed && st.last.Snapshot == snap:
			return fmt.Sprintf("RED checkpoint for %s is in place (intentional failing test). Implement the fix, then run `%s` with ship_run(purpose=green, criterion=%s).%s", cr.ID, cr.Check, cr.ID, step)
		case st.lastRed:
			return fmt.Sprintf("RED checkpoint for %s is preserved, but files changed since it ran. If the fix is in progress, continue and run `%s` (purpose=green); if not, rerun it as purpose=red first to confirm the reproduction still fails.%s", cr.ID, cr.Check, step)
		case st.stale != nil:
			return fmt.Sprintf("%s passed earlier but %s, so that proof is stale. Rerun `%s` (purpose=green, criterion=%s).%s", cr.ID, staleWhy(*st.stale, snap), cr.Check, cr.ID, step)
		default:
			return fmt.Sprintf("Make %s pass (%s), then run `%s` with ship_run(purpose=green, criterion=%s).%s", cr.ID, cr.Expect, cr.Check, cr.ID, step)
		}
	}
	return reviewNext(s, c, snap, "All criteria have current proof. ")
}

// reviewNext completes the next action once every criterion is proven.
func reviewNext(s *State, c policy.Charter, snap, prefix string) string {
	finish := "Call ship_finish with a summary (it also runs the charter's done checks and the secrets scan)."
	if s.Risk == "routine" {
		return prefix + finish
	}
	r := reviewAt(s, "code", snap, s.Now)
	if s.Risk == "standard" && !c.ReviewOn() && r.Status == "none" {
		return prefix + finish + " The Reviewer is off for this repository: don't call ship_review_request; the item ends CHECKED, NOT REVIEWED."
	}
	switch r.Status {
	case "pass":
		return prefix + capitalize(r.describe()) + ". " + finish + " Don't fix P2/P3 caveats in this item: any code edit voids the review. They are listed in the handoff for a later item."
	case "pending":
		return prefix + capitalize(r.describe()) + ". Wait for the Reviewer's message without polling or editing files, then call ship_finish: it reports the review result."
	case "owner_question":
		return prefix + capitalize(r.describe()) + ". Don't start a fix round: call ship_finish, which hands these questions to the owner (READY FOR REVIEW)."
	case "fail", "disputed":
		return prefix + capitalize(r.describe()) + fmt.Sprintf(". Fix the blocking findings, then call ship_review_request again: it reruns stale checks and the next Reviewer sees only what changed. To contest or escalate a finding, ship_record(kind=finding). Only the owner can dismiss one: %s.", dismissOffer(s, r))
	case "timed_out":
		return prefix + capitalize(r.describe()) + ". Request it again once (ship_review_request); if it times out again, finish and let the owner review."
	}
	if s.Risk == "sensitive" {
		return prefix + "Sensitive work needs an independent review of this snapshot: ship_review_request, invoke the ship-reviewer subagent with the packet id, then ship_finish."
	}
	if r.Status == "stale" && r.Report != nil {
		return prefix + "Files changed after the last review. Request a review of the changes (ship_review_request; the Reviewer sees only what changed), or call ship_finish and let the owner review."
	}
	return prefix + "Request an independent review (ship_review_request, then invoke the ship-reviewer subagent with the packet id) so ship_finish can verify; without it the item waits for the owner's review."
}

func reviewModeNext(s *State, snap string) string {
	r := reviewAt(s, "code", snap, s.Now)
	switch r.Status {
	case "pass", "fail", "disputed":
		return "The review is recorded (" + r.describe() + "). Call ship_finish with a short summary of the verdict and findings for the user."
	case "pending":
		return capitalize(r.describe()) + ". Wait for the Reviewer; don't edit files."
	case "timed_out":
		return capitalize(r.describe()) + ". Request it again (ship_review_request)."
	}
	return "Call ship_review_request, then invoke the ship-reviewer subagent with the packet id. Review mode never edits files."
}

func designNext(s *State, snap string) string {
	switch {
	case s.Design == "":
		return "Write the design document (problem, approach, interfaces, data, risks, test strategy), save it, and record it: ship_record(kind=design, text=<repository path>). Use superpowers:brainstorming and writing-plans."
	case len(s.Criteria) == 0:
		return "Record acceptance criteria with the commands that will prove them: ship_record(kind=criteria)."
	case len(s.Plan) == 0:
		return "Record the task plan: ship_record(kind=plan, steps=[…])."
	case s.Risk == "routine":
		return "Call ship_finish to close the design step; the item then continues in build mode."
	}
	r := reviewAt(s, "design", snap, s.Now)
	switch r.Status {
	case "none", "stale", "timed_out":
		return "Request an independent design review: ship_review_request(target=design), then invoke the ship-reviewer subagent with the packet id. (" + r.describe() + ")"
	case "pending":
		return capitalize(r.describe()) + ". Don't edit the design meanwhile."
	case "fail", "disputed":
		return capitalize(r.describe()) + ". Revise the design, then request a new design review."
	}
	if designApproval(s, snap) == "" {
		if s.Risk == "sensitive" {
			return fmt.Sprintf("Design review passed. Ask the owner to approve in a terminal: %s, then call ship_finish.", offer(s, policy.Charter{}, snap, "approve-design", ""))
		}
		return "Design review passed. Show the owner the design and the review result and ask for approval; record their exact words with ship_record(kind=design_approval, source=user_chat), then call ship_finish."
	}
	return "Design reviewed and approved. Call ship_finish; the item then continues in build mode with the same criteria."
}

func critLine(s *State, c policy.Charter, cr Criterion, snap string) string {
	st := statusOf(s, cr, snap, c.EnvKeys)
	red := "RED –"
	if st.red != nil {
		red = "RED ✓"
		if st.red.Derived != "" {
			red = "RED derived"
		}
	} else if strings.HasPrefix(proofNote(s, cr, st), "weak proof") {
		red = "RED weak"
	} else if !cr.ExpectRed {
		red = "RED n/a"
	} else if s.Waived("red:"+cr.ID, "") != nil {
		red = "RED waived"
	}
	green := "GREEN none"
	switch {
	case reviewCurrent(s, c, snap):
		// A pending review is bound to its attempt's evidence, whichever environment reads it.
		for i, x := range s.Criteria {
			if x.ID == cr.ID {
				green = "GREEN ✓ in the attempt under review (" + s.LastFinish.EvidenceIDs[i] + ")"
			}
		}
	case st.current != nil:
		green = "GREEN ✓ current (" + st.current.ID + ")"
	case st.stale != nil && st.last != nil && st.last.Snapshot == snap && !evidence.IsPass(*st.last):
		green = "GREEN lost: " + st.last.Verdict + " on the current tree (" + st.last.ID + ")"
	case st.stale != nil:
		green = "GREEN stale (" + st.stale.ID + " " + staleWhy(*st.stale, snap) + ")"
	case st.last != nil:
		green = "last run: " + st.last.Verdict
	}
	return fmt.Sprintf("- %s [%s | %s] %s — check `%s`", cr.ID, red, green, cr.Expect, cr.Check)
}

// staleWhy says which identity no longer matches: the code or the environment.
func staleWhy(r evidence.Record, snap string) string {
	if r.Snapshot == snap {
		return "ran in a different environment: the resolved tool or env_keys changed"
	}
	return "ran on an older tree"
}

func adapters() string {
	var parts []string
	if _, err := exec.LookPath("gitleaks"); err != nil {
		parts = append(parts, "gitleaks not installed (built-in secrets scan in use)")
	}
	if len(parts) == 0 {
		return "all optional adapters present"
	}
	return strings.Join(parts, "; ")
}

// RenderBriefing is what ship_start and ship_status return (kept under ~1,500 tokens).
func RenderBriefing(s *State, c policy.Charter, snap string, extra []string) string {
	if snap == "" {
		snap, _ = latest(s)
	}
	var b strings.Builder
	// Stable lines first (repo, guard, charter, skills), then the item's state.
	fmt.Fprintf(&b, "SHIP item %s — %s / %s — %s\n", s.Item, s.Mode, s.Risk, displayedStatus(s, c, snap))
	fmt.Fprintf(&b, "Repo: %s\n", s.Root)
	b.WriteString(guardText(s) + "\n")
	fmt.Fprintf(&b, "Adapters: %s\n", adapters())
	if !readOnly(s.Mode) {
		if len(c.DoneChecks) > 0 {
			var names []string
			for _, d := range c.DoneChecks {
				names = append(names, "`"+d.Command+"`")
			}
			fmt.Fprintf(&b, "Done checks (run fresh by ship_finish): %s\n", strings.Join(names, ", "))
		} else {
			b.WriteString("Done checks: none in .ship/charter.json (only criteria will be checked).\n")
		}
	}
	var volatile []string
	for _, x := range extra {
		if strings.HasPrefix(x, "Ledger:") || strings.HasPrefix(x, "Skills for this step:") {
			b.WriteString(x + "\n")
		} else {
			volatile = append(volatile, x)
		}
	}
	extra = volatile
	fmt.Fprintf(&b, "Request: %s\n", clip(s.Request, 400))
	fmt.Fprintf(&b, "Why this mode and risk: %s\n", clip(s.Reason, 200))
	for _, r := range s.RiskRaises {
		fmt.Fprintf(&b, "Risk change: %s\n", clip(r, 200))
	}
	fmt.Fprintf(&b, "Snapshot now: %s\n", snap)
	if line := reviewLine(s, snap); line != "" {
		b.WriteString(line + "\n")
	}
	if r := s.LastReconcile; r != nil && r.Seq == s.lastReconcileSeq() {
		if r.Takeover {
			b.WriteString("Resume: took over the lease from another session (the user asked).\n")
		}
		if len(r.Changed) > 0 {
			fmt.Fprintf(&b, "Resume: files changed since the last recorded run: %s\n", strings.Join(firstN(r.Changed, 8), ", "))
		}
		if len(r.StaleEvidence) > 0 {
			fmt.Fprintf(&b, "Resume: %d earlier passing result(s) are stale for the current tree and will not count.\n", len(r.StaleEvidence))
		}
		if r.EnvChanged {
			b.WriteString("Resume: this session would run the checks in a different environment (tool path or env_keys) from the one the pending review was verified in, so the review no longer stands.\n")
		}
		if len(r.KilledOrphans) > 0 {
			fmt.Fprintf(&b, "Resume: stopped %d command(s) left running by a previous session.\n", len(r.KilledOrphans))
		}
	}
	if !readOnly(s.Mode) {
		if len(s.Criteria) > 0 {
			b.WriteString("Criteria:\n")
			for _, cr := range s.Criteria {
				b.WriteString(critLine(s, c, cr, snap) + "\n")
			}
		}
	}
	if len(s.Plan) > 0 {
		var ps []string
		for _, p := range s.Plan {
			if s.PlanTracked {
				ps = append(ps, fmt.Sprintf("%s %s (%s)", p.ID, clip(p.Title, 50), p.Status))
			} else {
				ps = append(ps, fmt.Sprintf("%s %s", p.ID, clip(p.Title, 50)))
			}
		}
		fmt.Fprintf(&b, "Plan: %s\n", strings.Join(firstN(ps, 8), "; "))
	}
	if n := len(s.Runs); n > 0 {
		r := s.Runs[n-1]
		fmt.Fprintf(&b, "Last run: %s %s `%s` → %s (%s, %s ago)\n", r.ID, r.Purpose, clip(r.Command, 80), r.Verdict, testCount(r.Tests), s.Now.Sub(r.Started).Round(time.Minute))
	}
	fmt.Fprintf(&b, "Runs used: %d of %d\n", s.ran(), s.runLimit(c.Budgets.MaxRuns))
	if d := latestUserDecision(s); d != nil && !readOnly(s.Mode) {
		fmt.Fprintf(&b, "Latest user decision: %s\n", clip(d.Text, 200))
	}
	for _, n := range lastN(s.NotesOf("dead_end"), 3) {
		fmt.Fprintf(&b, "Dead end (don't repeat): %s\n", clip(n.Text, 200))
	}
	if f := s.LastFinish; f != nil && len(f.Missing) > 0 && !Terminal(s.Status) {
		fmt.Fprintf(&b, "Last finish attempt was refused: %s\n", clip(strings.Join(f.Missing, " / "), 500))
	}
	for _, x := range extra {
		b.WriteString(x + "\n")
	}
	fmt.Fprintf(&b, "Next: %s\n", NextAction(s, c, snap))
	return b.String()
}

func (s *State) lastReconcileSeq() int {
	if s.LastReconcile == nil {
		return 0
	}
	return s.LastReconcile.Seq
}

func lastN(n []Note, k int) []Note {
	if len(n) > k {
		return n[len(n)-k:]
	}
	return n
}

// RenderHandoff is the nine-field handoff note (Keel product.md §5.6).
func RenderHandoff(s *State, c policy.Charter) string {
	snap, tree := latest(s)
	return renderHandoffAt(s, c, snap, tree)
}

func renderHandoffAt(s *State, c policy.Charter, snap, tree string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Handoff: %s\n\n", s.Item)
	fmt.Fprintf(&b, "Updated %s. Repo `%s`. Status **%s**. Resume in a new conversation with `/ship continue` (ship_start continue=true).\n\n", s.Updated.Local().Format("02 Jan 2006 15:04 MST"), s.Root, displayedStatus(s, c, snap))

	b.WriteString("## 1. Goal and what done looks like\n")
	fmt.Fprintf(&b, "%s\n", clip(s.Request, 800))
	for _, cr := range s.Criteria {
		fmt.Fprintf(&b, "- %s: %s (proved by `%s`)\n", cr.ID, cr.Expect, cr.Check)
	}
	if !readOnly(s.Mode) {
		for _, d := range c.DoneChecks {
			fmt.Fprintf(&b, "- Done check `%s` must pass on the final snapshot\n", d.Command)
		}
	}
	b.WriteString("\n## 2. Mode and checkpoints passed\n")
	fmt.Fprintf(&b, "Mode %s, risk %s (%s).\n", s.Mode, s.Risk, clip(s.Reason, 200))
	var cps []string
	for _, r := range s.Runs {
		if r.Purpose == "red" && evidence.IsValidRed(r) {
			cps = append(cps, fmt.Sprintf("RED %s (%s)", r.Criterion, r.ID))
		}
		if r.Purpose == "green" && evidence.IsPass(r) {
			for _, id := range provenWith(s, r) {
				cps = append(cps, fmt.Sprintf("GREEN %s (%s)", id, r.ID))
			}
		}
	}
	if len(cps) == 0 {
		cps = []string{"none yet"}
	}
	fmt.Fprintf(&b, "Checkpoints: %s.\n", strings.Join(firstN(cps, 12), ", "))
	if !readOnly(s.Mode) && (s.Summary != "" || s.LastFinish != nil || s.Disclosures != "") {
		if s.Disclosures != "" {
			fmt.Fprintf(&b, "Disclosures (the Lead's own account; not checked by the engine): %s\n", clip(s.Disclosures, 600))
		} else {
			b.WriteString("Disclosures: not given.\n")
		}
	}
	if s.Summary != "" {
		fmt.Fprintf(&b, "Summary: %s\n", clip(s.Summary, 600))
	}

	b.WriteString("\n## 3. Plan and the step reached\n")
	if len(s.Plan) == 0 {
		b.WriteString("No written plan.\n")
	}
	if len(s.Plan) > 0 && !s.PlanTracked {
		b.WriteString("Step progress isn't tracked; the criteria's proof shows how far the work got.\n")
	}
	for _, p := range s.Plan {
		if s.PlanTracked {
			fmt.Fprintf(&b, "- [%s] %s %s\n", p.Status, p.ID, p.Title)
		} else {
			fmt.Fprintf(&b, "- %s %s\n", p.ID, p.Title)
		}
	}
	b.WriteString(soloNote(s))
	if who := s.builtBy(); who != "" {
		fmt.Fprintf(&b, "Built by: %s.\n", who)
	}
	b.WriteString(crewBlock(s))

	b.WriteString("\n## 4. What changed, and what is not saved\n")
	if s.SpecReady != nil && s.SpecReady.Git { // planned before the folder had git
		b.WriteString("No file changes: this item planned the build.\n")
	} else if files, err := snapshot.ChangedFiles(context.Background(), s.Root, s.BaseTree, tree); err != nil {
		fmt.Fprintf(&b, "Could not read changed files: %v\n", err)
	} else if len(files) > 0 {
		fmt.Fprintf(&b, "Changed since the item started: %s\n", strings.Join(firstN(files, 20), ", "))
	} else {
		b.WriteString("No file changes recorded since the item started.\n")
	}
	fmt.Fprintf(&b, "Base commit %s. Only saved files are tracked: unsaved editor buffers are not included.\n", shortID(s.BaseCommit))

	b.WriteString("\n## 5. What has been proven, and what has not\n")
	for _, cr := range s.Criteria {
		b.WriteString(critLine(s, c, cr, snap) + "\n")
	}
	if s.Accepted != nil && finished(s) {
		b.WriteString("The owner's review: " + s.Accepted.String() + ".\n")
	}
	if f := s.LastFinish; f != nil {
		fmt.Fprintf(&b, "Last finish attempt on %s (historical):\n", f.Snapshot)
		for _, p := range f.Proof {
			fmt.Fprintf(&b, "- %s\n", clipText(p, 300))
		}
		for _, m := range f.Missing {
			fmt.Fprintf(&b, "- NOT PROVEN: %s\n", clipText(m, 300))
		}
	}
	if len(s.Criteria) == 0 && s.LastFinish == nil {
		b.WriteString("Nothing proven yet.\n")
	}
	if line := reviewLine(s, snap); line != "" {
		b.WriteString(line + "\n")
	}

	b.WriteString("\n## 6. Open questions waiting on a human\n")
	q := 0
	for _, n := range s.OpenBlockers() {
		fmt.Fprintf(&b, "- %s\n", n.Text)
		q++
	}
	if reviewCurrent(s, c, snap) {
		fmt.Fprintf(&b, "- Review needed: %s\n", offer(s, c, snap, "review-accept", ""))
		q++
	}
	for _, target := range []string{"code", "design"} {
		if r := reviewAt(s, target, snap, s.Now); r.Status == "fail" || r.Status == "disputed" {
			for _, f := range r.Blocking {
				fmt.Fprintf(&b, "- Blocking finding %s %s: %s (%s:%d, citation %s). Fix it, or the owner dismisses it.\n", f.ID, f.Severity, clip(f.Title, 160), f.File, f.Line, f.Citation)
				q++
			}
		} else if r.Status == "owner_question" {
			for _, f := range r.Blocking {
				fmt.Fprintf(&b, "- Question for the owner (low-confidence %s) %s: %s (%s:%d). Dismiss it (%s) or ask for a fix.\n", f.Severity, f.ID, clip(f.Title, 160), f.File, f.Line, cmpOr(offer(s, c, snap, "dismiss-finding", f.ID), "in a terminal"))
				q++
			}
		}
	}
	if q == 0 {
		b.WriteString("None.\n")
	}

	b.WriteString("\n## 7. Lessons learned\n")
	writeNotes(&b, s.NotesOf("lesson"))
	b.WriteString("\n## 8. Dead ends already tried\n")
	writeNotes(&b, s.NotesOf("dead_end"))
	fmt.Fprintf(&b, "\n## 9. Recommended next step\n%s\n", NextAction(s, c, snap))
	return b.String()
}

func writeNotes(b *strings.Builder, ns []Note) {
	if len(ns) == 0 {
		b.WriteString("None recorded.\n")
		return
	}
	for _, n := range lastN(ns, 8) {
		fmt.Fprintf(b, "- %s\n", clip(n.Text, 300))
	}
}

func shortID(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	if s == "" {
		return "(none)"
	}
	return s
}

// reviewLine summarizes the independent review for briefings and handoffs.
func reviewLine(s *State, snap string) string {
	if len(s.Reviews) == 0 && (s.Risk == "routine" || s.Mode == "answer") {
		return ""
	}
	target := "code"
	if s.Mode == "design" {
		target = "design"
	}
	r := reviewAt(s, target, snap, s.Now)
	line := "Review: " + r.describe()
	if used, rounds, _ := s.roundsUsed(target); rounds > 0 {
		line += "; " + roundFigure(used, s.reviewLimit()) + " review rounds used"
	}
	if r.Status == "pending" && r.Request.Fetched == 0 {
		line += " (packet not fetched yet)"
	}
	if n := len(s.Rejected); n > 0 {
		line += fmt.Sprintf("; %d report(s) rejected, last: %s", n, clip(s.Rejected[n-1].Text, 120))
	}
	return line + "."
}

func guardText(s *State) string {
	if s.Guard != "" {
		return s.Guard
	}
	return "Guard: OFF (checked mode: the engine enforces its gates through ship_* tools). Run every build/test command with ship_run, never in the terminal."
}

// crewNext is the next action while a crew's work isn't in the checkout yet, or right after
// it landed; "" when the ordinary rules apply (no crew, solo, or proven).
func crewNext(s *State, c policy.Charter, snap string) string {
	cr := s.Crew
	if s.oldCrewOut() {
		return "The Builders' work isn't in your checkout yet: " + takeOverCall(s) + "."
	}
	if s.leadBuilds() || cr != nil && cr.Solo != "" || s.SpecRole != "part" && cr == nil || !s.CrewPlanned {
		return ""
	}
	held := cr != nil && cr.Apply != nil && !cr.Apply.Applied
	if s.mixed() && !held {
		if n, _ := s.turn(); n > 0 {
			return "Call ship_next(project): the engine hands out each wave, to Builders or to you, and runs the checks and the commit itself."
		}
	}
	if held {
		return fmt.Sprintf("The crew's work is held on branch %s (%s). Tell the user: they merge it themselves, or put those files back and run %s.", cr.Apply.Branch, cr.Apply.Reason, offer(s, c, snap, "apply-integration", ""))
	}
	if cr != nil && cr.Apply != nil {
		for _, k := range s.Criteria {
			if st := statusOf(s, k, snap, c.EnvKeys); st.current == nil && !st.needsRed(s, k) {
				return "The crew's work is applied to your checkout: prove it there with ship_run(criterion=all, purpose=green), then fix anything that fails in your checkout."
			}
		}
		return ""
	}
	own := map[string]bool{}
	for _, t := range s.Tasks {
		for _, id := range t.Criteria {
			own[id] = !t.LeadFirst // the Lead proves a lead-first task's in the checkout
		}
	}
	for _, k := range s.Criteria {
		if own[k.ID] {
			continue
		}
		if st := statusOf(s, k, snap, c.EnvKeys); st.needsRed(s, k) {
			return fmt.Sprintf("Before the crew starts, write the failing test for %s (%s) in your checkout and run `%s` with ship_run(purpose=red, criterion=%s).", k.ID, k.Expect, k.Check, k.ID)
		}
	}
	return "Call ship_next(project): the engine runs setup, the Builders' waves, the checks and the commit itself."
}

// crewBlock is the handoff's view of a crew: where it stands and each task's state.
func crewBlock(s *State) string {
	if len(s.Tasks) == 0 {
		return ""
	}
	var b strings.Builder
	c := s.Crew
	switch {
	case (s.leadBuilds() || s.SpecRole != "part") && (c == nil || len(c.Waves) == 0):
		return "" // the Lead builds it: a part's "Built by" line says so
	case s.mixed():
		if n, by := s.turn(); n > 0 && (c == nil || c.Apply == nil || c.Apply.Applied) {
			fmt.Fprintf(&b, "Waves: %d of %d is next or running, by %s.\n", n, len(s.PartBuilder.Waves), map[string]string{byLead: "the Lead", byBuilders: "Builders"}[by])
			break
		}
		if c != nil && c.Apply != nil && !c.Apply.Applied {
			fmt.Fprintf(&b, "Crew: work held on branch %s (%s).\n", c.Apply.Branch, c.Apply.Reason)
			break
		}
		b.WriteString("Waves: all built; their work is in the checkout.\n")
	case !s.CrewPlanned:
		fmt.Fprintf(&b, "Crew: not used (%s); the Lead builds the tasks in order.\n", orUnknown(s.CrewWhy))
		return b.String()
	case c == nil || len(c.Waves) == 0:
		b.WriteString("Crew: planned, not started.\n")
		return b.String()
	case c.Solo != "":
		fmt.Fprintf(&b, "Crew: stopped (%s); the Lead builds what's left.\n", c.Solo)
	case c.Apply != nil && c.Apply.Applied:
		fmt.Fprintf(&b, "Crew: done; work applied to the checkout from %s (branches kept until `ship clean %s`).\n", shortID(c.Apply.Commit), s.Item)
	case c.Apply != nil:
		fmt.Fprintf(&b, "Crew: work held on branch %s (%s).\n", c.Apply.Branch, c.Apply.Reason)
	default:
		plan := len(c.wavePlan())
		fmt.Fprintf(&b, "Crew: wave %d of %d running.\n", len(c.Waves), plan)
	}
	for _, t := range s.Tasks {
		var a *TaskAttempt
		if c != nil {
			a = c.Latest(t.ID)
		}
		state := "not started"
		switch {
		case s.leadTask(t.ID) && (a == nil || a.Wave == 0):
			state = "the Lead's"
			if s.Issued["done:"+t.ID] {
				state += ", done"
			}
		case t.LeadFirst:
			state = "lead-first (the Lead's)"
		case a == nil:
		case a.Report != nil:
			state = fmt.Sprintf("reported, attempt %d (%s)", a.Attempt, listFiles(a.Report.Files, 6))
		case a.Superseded != "":
			state = fmt.Sprintf("attempt %d stopped (%s)", a.Attempt, a.Superseded)
		case a.HandIn != nil:
			state = fmt.Sprintf("attempt %d is built, but SHIP couldn't take its files: %s", a.Attempt, clip(a.HandIn.Error, 300))
		case a.Claimed.IsZero():
			state = fmt.Sprintf("attempt %d open (%s, not started yet)", a.Attempt, a.Packet)
		default:
			state = fmt.Sprintf("attempt %d open (%s, due %s)", a.Attempt, a.Packet, a.Deadline.Local().Format("15:04"))
		}
		fmt.Fprintf(&b, "- %s %s: %s\n", t.ID, t.Title, state)
	}
	return b.String()
}
