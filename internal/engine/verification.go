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
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/secrets"
	"github.com/iD024/ship/internal/snapshot"
	"github.com/iD024/ship/internal/spec"
)

func policyMessage(s *State) string {
	msg := "The charter changed in a way that weakens the approved rules, or its approved baseline is unavailable. "
	cmd := offer(s, policy.Charter{}, "", "approve-charter", "")
	if cmd == "" {
		return msg + "Restore a valid .ship/charter.json first; the owner can approve a change to it only once it can be read."
	}
	return msg + "Restore .ship/charter.json, or ask the owner to inspect it and run " + cmd + "."
}

// policyID identifies the effective charter (defaults applied) that a finish attempt used.
func policyID(c policy.Charter) string {
	data, _ := json.Marshal(c)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// requiredCheck is one command a finish must prove: a criterion's check or a charter
// done check. Both use the same selection, authorization and execution rules.
type requiredCheck struct {
	criterion Criterion
	label     string
	timeout   int
	plan      bool // a plan done check (ratchet)
	advisory  bool // not gating yet: it hasn't passed in this run
	seen      bool // an earlier part's run already showed this check's output
}

func checks(s *State, c policy.Charter) []requiredCheck {
	var all []requiredCheck
	for _, cr := range s.Criteria {
		all = append(all, requiredCheck{criterion: cr, label: cr.ID})
	}
	for _, dc := range c.DoneChecks {
		all = append(all, requiredCheck{criterion: Criterion{Check: dc.Command, Cwd: dc.Cwd}, label: "done check " + dc.Name, timeout: dc.TimeoutS})
	}
	// The approved plan's done checks gate every part of the run, once the stack
	// they need exists. The charter's checks come first and win on the same command.
	for _, rc := range s.RunChecks {
		if slices.ContainsFunc(c.DoneChecks, func(d policy.Check) bool { return d.Command == rc.Command }) || !runCheckApplies(s.Root, rc) {
			continue
		}
		all = append(all, requiredCheck{criterion: Criterion{Check: rc.Command, Cwd: rc.Cwd}, label: "done check " + rc.Name, plan: true})
	}
	return all
}

// runCheckApplies reports whether the file a check's tool needs exists yet (pubspec.yaml
// for flutter or dart, package.json for npm and friends, go.mod, Cargo.toml, a ./script);
// a check whose tool needs no marker always applies.
func runCheckApplies(root string, dc spec.DoneCheck) bool {
	dir := filepath.Join(root, dc.Cwd)
	tool := snapshot.FirstWord(dc.Command)
	if !runCheckNeedsMet(dir, dc.Command) {
		return false
	}
	var markers []string
	switch tool {
	case "flutter", "dart":
		markers = []string{"pubspec.yaml"}
	case "npm", "npx", "yarn", "pnpm", "bun", "node":
		markers = []string{"package.json"}
	case "go":
		markers = []string{"go.mod"}
	case "cargo":
		markers = []string{"Cargo.toml"}
	case "mvn":
		markers = []string{"pom.xml"}
	default:
		if strings.HasPrefix(tool, "./") {
			markers = []string{tool}
		}
	}
	if len(markers) == 0 {
		return true
	}
	for _, m := range markers {
		if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
			return true
		}
	}
	return false
}

type critStatus struct {
	dir, rel, key             string
	err                       error
	red, current, stale, last *evidence.Record
	lastRed                   bool
	derived                   *evidence.Record // the engine's run without the part's code
	base, weak                *evidence.Record // the engine's pre-work run of a check criterion, and whether it passed
}

// statusOf is the single evidence-selection rule used by finish, status, handoff and
// next-action. Only runs of the criterion's command recorded after its current
// definition count. The newest run on the current snapshot and environment decides
// currency: a later failure (or a run without a verdict) supersedes an earlier pass.
// A RED must be an intentional, parsed test failure recorded for this criterion.
func statusOf(s *State, c Criterion, snap string, keys []string) critStatus {
	var st critStatus
	st.dir, st.rel, st.err = within(s.Root, c.Cwd)
	if st.err != nil {
		return st
	}
	st.key = evidence.CommandKey(c.Check, st.rel)
	env := snapshot.EnvFor(c.Check, st.dir, os.Environ(), keys).ID
	for i := range s.Runs {
		r := &s.Runs[i]
		if r.Purpose == "setup" { // generation and install steps never count as proof
			continue
		}
		if r.CommandKey != st.key || s.RunSeq[r.ID] <= s.CriterionSeq[c.ID] {
			continue
		}
		if r.Derived != "" { // about the code before the part: it says nothing on the current tree
			if r.Criterion == c.ID {
				st.derived = r
				if r.Derived == derivedRed && st.red == nil {
					st.red = r
				}
			}
			continue
		}
		st.last = r
		if r.Criterion == c.ID && (evidence.IsValidRed(*r) || c.Class == "check" && evidence.IsCheckRed(*r)) {
			st.red = r
		}
		if r.Criterion == c.ID && c.Class == "check" && r.Purpose == "red" && r.Source == "engine" {
			st.base = r
			if evidence.IsPass(*r) {
				st.weak = r
			}
		}
		if evidence.IsPass(*r) {
			st.stale = r
		}
		if evidence.IsCurrent(*r, snap, env) {
			st.current = nil
			if evidence.IsPass(*r) {
				st.current = r
			}
		}
	}
	if st.current != nil {
		st.stale = nil
	}
	st.lastRed = st.red != nil && st.red == st.last
	return st
}

func (st critStatus) needsRed(s *State, c Criterion) bool {
	if st.derived != nil || c.Class == "check" && st.base != nil {
		return false // the engine ran it before the work; nothing a Builder could add
	}
	return c.ExpectRed && st.red == nil && s.Waived("red:"+c.ID, "") == nil
}

func runByID(s *State, id string) *evidence.Record {
	for i := range s.Runs {
		if s.Runs[i].ID == id {
			return &s.Runs[i]
		}
	}
	return nil
}

// reviewProblem says why the last successful finish attempt no longer stands, or ""
// if it does. Review is bound to that attempt: its snapshot, its effective charter and
// the exact evidence it cited. It does not re-resolve tools in the caller's own
// environment, so the owner can accept from any terminal; a resumed agent session in a
// different environment invalidates the review durably (see resume).
func reviewProblem(s *State, c policy.Charter, snap string) string {
	f := s.LastFinish
	switch {
	case s.Status != StReadyForReview || f == nil || f.Status != StReadyForReview || len(f.Missing) > 0:
		return "the item is not waiting for review"
	case f.PolicyID == "" && len(f.EvidenceIDs) == 0:
		return "the successful finish was recorded by an older SHIP version without evidence binding"
	case f.Snapshot != snap:
		return "files or declared inputs changed since the successful finish"
	case s.PolicyPending || f.PolicyID != policyID(c):
		return "the charter changed since the successful finish"
	case len(s.Open) > 0:
		return "a command is still unresolved"
	case len(s.OpenBlockers()) > 0:
		return "there is an open blocker"
	}
	if p := reviewBindingProblem(s, f, snap); p != "" {
		return p
	}
	all := checks(s, c)
	if len(s.Criteria) == 0 || len(f.EvidenceIDs) != len(all) {
		return "the required checks changed since the successful finish"
	}
	for i, ch := range all {
		cr := ch.criterion
		_, rel, err := within(s.Root, cr.Cwd)
		if err != nil {
			return ch.label + ": " + err.Error()
		}
		key := evidence.CommandKey(cr.Check, rel)
		if f.EvidenceIDs[i] == "" && ch.plan {
			continue // advisory when it finished: nothing was cited
		}
		r := runByID(s, f.EvidenceIDs[i])
		if r == nil || r.CommandKey != key || s.RunSeq[r.ID] <= s.CriterionSeq[cr.ID] || !evidence.IsPass(*r) || r.Purpose == "setup" || r.Snapshot != snap {
			return ch.label + ": the cited evidence no longer proves the current definition"
		}
		for _, later := range s.Runs {
			// Running a check once more and passing again takes nothing away.
			if later.CommandKey == key && later.Snapshot == snap && !evidence.IsPass(later) && s.RunSeq[later.ID] > s.RunSeq[r.ID] {
				return ch.label + ": a later run superseded the cited evidence"
			}
		}
		if statusOf(s, cr, snap, nil).needsRed(s, cr) {
			return ch.label + ": no valid RED"
		}
	}
	return ""
}

func reviewCurrent(s *State, c policy.Charter, snap string) bool {
	return reviewProblem(s, c, snap) == ""
}

func displayedStatus(s *State, c policy.Charter, snap string) string {
	if s.Status == StReadyForReview && !reviewCurrent(s, c, snap) {
		return StActive
	}
	return s.Status
}

// reviewEnvChanged reports whether this process would run the reviewed checks in a
// different environment from the one that produced the cited evidence.
func reviewEnvChanged(s *State, c policy.Charter) bool {
	f := s.LastFinish
	if s.Status != StReadyForReview || f == nil {
		return false
	}
	for i, ch := range checks(s, c) {
		if i >= len(f.EvidenceIDs) {
			break
		}
		r := runByID(s, f.EvidenceIDs[i])
		dir, _, err := within(s.Root, ch.criterion.Cwd)
		if r == nil || err != nil {
			continue
		}
		if snapshot.EnvFor(ch.criterion.Check, dir, os.Environ(), c.EnvKeys).ID != r.Env {
			return true
		}
	}
	return false
}

// runChecks executes, through the same authorization and budget path as ship_run, every
// criterion check and done check without current proof: one that passed on exactly these
// files isn't run again, one that failed is. Shared commands run once per attempt:
// ran keeps each result by command key. It returns the labels it already reported as missing.
func (h *handle) runChecks(ctx context.Context, snap string, all []requiredCheck, res *FinishResult, ran map[string]*RunOutput) map[string]bool {
	reported := map[string]bool{}
	attempted := map[string]bool{}
	for _, check := range all {
		c := check.criterion
		st := statusOf(h.st, c, snap, h.charter.EnvKeys)
		if st.err != nil || attempted[st.key] || st.needsRed(h.st, c) && !derives(h.st, h.charter, c) {
			continue
		}
		in := RunInput{Item: h.st.Item, Command: c.Check, Cwd: c.Cwd, Criterion: c.ID, TimeoutS: check.timeout, Purpose: "done"}
		if c.ID != "" {
			if st.current != nil {
				continue
			}
			in.Purpose = "green"
		} else if h.passedNow(c, st.dir, st.key, snap) != nil {
			continue
		}
		attempted[st.key] = true
		out, err := h.execute(ctx, c.Check, st.dir, st.rel, in, nil, nil)
		if err != nil {
			res.Missing = append(res.Missing, check.label+": could not run check: "+err.Error())
			reported[check.label] = true
			return reported
		}
		ran[st.key] = out
		if out.Refused != "" {
			res.Missing = append(res.Missing, check.label+": "+out.Refused)
			reported[check.label] = true
			continue
		}
		if !evidence.IsPass(out.Evidence) && check.advisory {
			res.Proof = append(res.Proof, h.advisoryLine(check, out.Evidence))
			continue
		}
		if !evidence.IsPass(out.Evidence) {
			res.Missing = append(res.Missing, fmt.Sprintf("%s: `%s` is %s on the current snapshot (%s). %s", check.label, c.Check, out.Evidence.Verdict, out.Evidence.ID, failHint(out.Tail)))
			reported[check.label] = true
		}
	}
	return reported
}

// checkBlob verifies that a cited evidence record's stored output still matches its digest.
func (h *handle) checkBlob(r *evidence.Record) error {
	if r == nil {
		return errors.New("evidence record not found")
	}
	if len(r.OutputBlob) != sha256.Size*2 || filepath.Base(r.OutputBlob) != r.OutputBlob {
		return errors.New("missing output digest")
	}
	data, err := os.ReadFile(filepath.Join(h.e.projectDir(h.pid), "blobs", r.OutputBlob))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != r.OutputBlob {
		return errors.New("output digest mismatch")
	}
	return nil
}

// verify is the completion gate. With run it first executes missing checks. It then
// re-evaluates every requirement from the recorded state, because a later check may have
// superseded earlier evidence. Every mandatory step fails closed.
func (h *handle) verify(ctx context.Context, snap snapshot.Snapshot, run bool) FinishResult {
	res := FinishResult{Snapshot: snap.ID, Tree: snap.Tree, PolicyID: policyID(h.charter)}
	if h.policyPending && !readOnly(h.st.Mode) {
		res.Missing = append(res.Missing, policyMessage(h.st))
		return res
	}
	if len(h.st.Open) > 0 {
		res.Missing = append(res.Missing, "Unfinished command. Wait for it, or resume to reconcile an interrupted run.")
		return res
	}
	if h.st.SpecRole == "intake" {
		if probs := intakeProblems(ctx, h.st); len(probs) > 0 {
			res.Missing = append(res.Missing, probs...)
			return res
		}
	}
	if err := h.riskFloor(ctx, snap); err != nil {
		res.Missing = append(res.Missing, err.Error())
		return res
	}
	if err := h.carryReviews(ctx, snap); err != nil {
		res.Missing = append(res.Missing, "Cannot record the review carry-over: "+err.Error())
		return res
	}
	if readOnly(h.st.Mode) {
		files, err := snapshot.ChangedFiles(ctx, h.st.Root, h.st.StartTree, snap.Tree)
		if err != nil {
			res.Missing = append(res.Missing, "Cannot check for workspace drift: "+err.Error())
			return res
		}
		if snap.ID != h.st.StartSnapshot {
			res.Proof = append(res.Proof, fmt.Sprintf("Workspace changed since start (author unknown). Starting snapshot %s, current %s. Changes: %s", h.st.StartSnapshot, snap.ID, strings.Join(files, ", ")))
		}
		if h.st.Mode == "review" {
			h.reviewModeGate(&res)
		} else {
			res.Status = StAnswered
		}
		return res
	}
	if h.st.Mode == "design" {
		h.designGate(ctx, snap, &res)
		return res
	}

	if h.charter.Strict() && strings.TrimSpace(h.st.Disclosures) == "" && h.st.SpecRole != "intake" {
		res.Missing = append(res.Missing, "Integrity is strict: ship_finish needs your disclosures (special cases, skipped checks, stubs, tests changed after RED; \"none\" if none).")
		return res
	}
	if len(h.st.Criteria) == 0 {
		res.Missing = append(res.Missing, "No acceptance criteria. Record them with ship_record(kind=criteria).")
	}
	if m := crewMissing(h.st); m != "" {
		// The checks would only fail on the checkout without the crew's work, and count
		// toward the repeated-failure stop: don't run them.
		res.Missing = append(res.Missing, m)
		return res
	}
	all := checks(h.st, h.charter)
	h.markAdvisory(all)
	reported, ran := map[string]bool{}, map[string]*RunOutput{}
	if run {
		reported = h.runChecks(ctx, snap.ID, all, &res, ran)
		if err := h.deriveReds(ctx, snap.ID, snap.Tree); err != nil && ctx.Err() == nil {
			res.Missing = append(res.Missing, err.Error())
		}
	}
	if ctx.Err() != nil {
		res.Missing = append(res.Missing, "Finish was cancelled before verification completed.")
		return res
	}
	for _, check := range all {
		c := check.criterion
		st := statusOf(h.st, c, snap.ID, h.charter.EnvKeys)
		switch {
		case check.advisory && st.current == nil:
			res.EvidenceIDs = append(res.EvidenceIDs, "") // not gating yet; keeps the positions
			continue
		case st.err != nil:
			res.Missing = append(res.Missing, check.label+": "+st.err.Error())
		case st.needsRed(h.st, c) && derives(h.st, h.charter, c):
			if !reported[check.label] {
				res.Missing = append(res.Missing, fmt.Sprintf("%s: `%s` hasn't been run without this part's code. Call ship_finish with its checks on: SHIP does it.", c.ID, c.Check))
			}
		case st.needsRed(h.st, c):
			res.Missing = append(res.Missing, fmt.Sprintf("%s has no valid RED: write a failing test, then ship_run purpose=red criterion=%s with `%s`. Only the owner can waive it: %s.", c.ID, c.ID, c.Check, chatCall(h.st.Item, "waive red:"+c.ID)))
		case st.current == nil:
			if reported[check.label] {
				continue
			}
			why := "no passing run"
			if st.stale != nil {
				why = "a previous pass was superseded or its inputs changed; stale proof does not count"
			}
			res.Missing = append(res.Missing, fmt.Sprintf("%s: no current proof (%s). Run `%s`.", check.label, why, c.Check))
		default:
			proof := []*evidence.Record{st.current}
			if c.ExpectRed && st.red != nil && h.st.Waived("red:"+c.ID, "") == nil {
				proof = append(proof, st.red)
			}
			valid := true
			for _, r := range proof {
				if err := h.checkBlob(r); err != nil {
					valid = false
					res.Missing = append(res.Missing, fmt.Sprintf("%s: evidence %s is unavailable (%v); rerun the check.", check.label, r.ID, err))
				}
			}
			if !valid {
				continue
			}
			res.EvidenceIDs = append(res.EvidenceIDs, st.current.ID)
			line := fmt.Sprintf("%s: pass on current snapshot (%s, %s).", check.label, st.current.ID, testCount(st.current.Tests))
			if n := proofNote(h.st, c, st); n != "" && c.ID != "" && h.st.SpecRole == "part" {
				line += " " + capitalize(n) + "."
			}
			res.Proof = append(res.Proof, line)
		}
	}
	if run && (len(res.Missing) == 0 || len(h.charter.DoneChecks) > 0) {
		h.regressionGuard(ctx, &res, ran)
	}
	if len(h.charter.DoneChecks) == 0 {
		res.Proof = append(res.Proof, "Charter has no done_checks (only criteria were checked).")
	}
	for _, l := range chatLines(h.st) {
		res.Proof = append(res.Proof, "Decided by the owner in chat: "+l+".")
	}
	h.scanSecrets(ctx, snap, &res)
	if h.st.Mode == "build" || h.st.Mode == "debug" {
		if deps := newDependencies(ctx, h.repo(), h.st.BaseTree, snap.Tree); len(deps) > 0 {
			res.Proof = append(res.Proof, "New dependency: "+strings.Join(deps, ", ")+". Check it is needed (a note, not a block).")
		}
	}
	for _, b := range h.st.OpenBlockers() {
		res.Missing = append(res.Missing, "Open blocker: "+b.Text)
	}
	after, err := h.snapshot(ctx)
	if err != nil {
		res.Missing = append(res.Missing, "Final snapshot failed: "+err.Error())
	} else if after.ID != snap.ID {
		res.Missing = append(res.Missing, "Running the checks changed the tree or declared inputs. Make the checks read-only and finish again.")
	}
	if current, exists, err := policy.Load(h.st.Root); err != nil || !exists || !reflect.DeepEqual(current, h.charter) {
		res.Missing = append(res.Missing, "The charter changed during verification. Finish again.")
	}
	res.Status = StVerified
	if len(res.Missing) == 0 {
		h.reviewGate(snap.ID, &res)
	}
	return res
}

func (h *handle) scanSecrets(ctx context.Context, snap snapshot.Snapshot, res *FinishResult) {
	if w := h.st.Waived("secrets", snap.ID); w != nil {
		res.Proof = append(res.Proof, "Secrets scan waived by the user for this snapshot: "+w.Text)
		return
	}
	lines, err := snapshot.AddedLines(ctx, h.st.Root, h.st.BaseTree, snap.Tree)
	if err != nil {
		res.Missing = append(res.Missing, "Secrets scan could not read the diff: "+err.Error())
		return
	}
	findings := secrets.ScanLines(lines, h.charter.SecretsAllow)
	if len(findings) > 0 {
		for _, x := range firstNF(findings, 5) {
			res.Missing = append(res.Missing, fmt.Sprintf("Possible secret (%s) at %s: %s", x.Rule, x.Location, x.Preview))
		}
		res.Missing = append(res.Missing, "Remove secrets or ask the owner to waive a false positive for this snapshot.")
		return
	}
	scanners := "built-in scanner"
	if used, err := secrets.Gitleaks(ctx, h.st.Root, lines, h.charter.SecretsAllow); err != nil {
		res.Missing = append(res.Missing, "Secrets scan: "+err.Error())
		return
	} else if used {
		scanners += " and gitleaks"
	}
	res.Proof = append(res.Proof, fmt.Sprintf("Secrets scan: %d added lines clean (%s).", len(lines), scanners))
}

// reviewBindingProblem checks the independent-review part of a pending owner review:
// the review the attempt relied on still stands, no later review found problems, and
// sensitive work has a review (or the owner's waiver) for this snapshot.
func reviewBindingProblem(s *State, f *FinishResult, snap string) string {
	if s.Mode == "design" || s.Mode == "review" {
		return ""
	}
	r := reviewAt(s, "code", snap, f.reviewTime(s))
	switch {
	case r.Status == "fail" || r.Status == "disputed":
		return r.describe()
	case f.ReviewPacket != "" && (r.Status != "pass" || r.Request.Packet != f.ReviewPacket):
		return "the independent review the finish relied on no longer stands"
	case s.Risk == "sensitive" && f.ReviewPacket == "" && s.Waived("review", snap) == nil:
		return "sensitive work has no independent review of this snapshot"
	}
	return ""
}

// reviewTime: a report already recorded stands regardless of when acceptance happens,
// so deadlines are evaluated at the finish attempt's position, not the wall clock.
func (f *FinishResult) reviewTime(s *State) time.Time {
	return s.Updated
}

// crewMissing says why a crew item can't finish yet: its work must be in the checkout
// (applied), or the Lead must have stopped the crew and built the rest solo.
func crewMissing(s *State) string {
	c := s.Crew
	if c == nil || len(c.Waves) == 0 || c.Solo != "" || c.Apply != nil && c.Apply.Applied {
		return ""
	}
	if c.Apply != nil {
		return fmt.Sprintf("The crew's work is held on branch %s (%s), not in your checkout. The user merges it, or puts the files back and runs %s.", c.Apply.Branch, c.Apply.Reason, offer(s, policy.Charter{}, "", "apply-integration", ""))
	}
	if s.SpecRole != "part" {
		return "The Builders' work isn't in your checkout yet: " + takeOverCall(s) + "."
	}
	return "The crew's work isn't in your checkout yet: call ship_next until it applies. If Builders can't do it, ask the owner."
}
