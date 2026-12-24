package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iD024/ship/internal/snapshot"
)

// Design and Review modes.
//
// Design ends with a recorded design document, criteria and a task plan. Standard and
// sensitive designs also need an independent review of the design and the owner's
// approval (standard: the owner's chat message, quoted verbatim; sensitive: `ship
// decide ITEM approve-design` in a terminal). A design that passes its gate switches
// the same item to Build, keeping its criteria.
//
// Review reviews an existing change against a base ref. It never edits files; it ends
// with the Reviewer's findings and verdict recorded for the reviewed snapshot.

const statusDesignApproved = "design_approved"

// resolveBase returns the commit and tree of a Review-mode base ref.
func resolveBase(ctx context.Context, root, ref string) (commit, tree string, err error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "-") {
		return "", "", errors.New("review mode needs base: the branch, tag or commit the change is compared with (e.g. main)")
	}
	commit, err = snapshot.Git(ctx, root, nil, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", "", fmt.Errorf("base %q is not a commit in this repository", ref)
	}
	tree, err = snapshot.Git(ctx, root, nil, "rev-parse", commit+"^{tree}")
	return commit, tree, err
}

// recordDesign records the design document path (repository-relative, must exist).
func (h *handle) recordDesign(path string) error {
	if h.st.Mode != "design" {
		return errors.New("design: only in design mode (ship_record kind=mode mode=design first)")
	}
	path = filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	if path == "" || !filepath.IsLocal(path) || strings.HasPrefix(path, ".ship/") {
		return errors.New("design: text must be the repository-relative path of the design document (outside .ship/)")
	}
	if fi, err := os.Stat(filepath.Join(h.st.Root, path)); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("design: %s does not exist; write and save it first", path)
	}
	return h.append("design", "", map[string]string{"path": path})
}

// recordDesignApproval records the owner's chat approval of the current design.
func (h *handle) recordDesignApproval(ctx context.Context, text, source string) error {
	if h.st.Mode != "design" {
		return errors.New("design_approval: only in design mode")
	}
	if source != "user_chat" || text == "" {
		return errors.New("design_approval: quote the owner's own words verbatim in text, with source=user_chat. Never write an approval yourself")
	}
	if h.st.Risk == "sensitive" {
		return fmt.Errorf("sensitive designs are approved in the owner's terminal: %s", offer(h.st, h.charter, "", "approve-design", ""))
	}
	snap, err := h.snapshot(ctx)
	if err != nil {
		return err
	}
	return h.append("decision", snap.ID, map[string]string{"text": text, "source": "user_chat", "ref": "approve-design"})
}

// recordFinding records the Lead's resolution of a review finding. It informs the
// owner and the next round; it never clears a blocking finding by itself.
func (h *handle) recordFinding(ref, resolution, text string) error {
	switch resolution {
	case "fix", "contest", "escalate", "decline":
	default:
		return errors.New("finding: resolution must be fix, contest, escalate or decline")
	}
	f := h.st.reviewFinding(ref)
	if text == "" || f == nil {
		return errors.New("finding: give ref (the full finding id from ship_status), resolution and text (what you did, or the evidence for contesting)")
	}
	return h.append("finding_resolved", "", map[string]string{"ref": f.ID, "text": resolution + ": " + text, "source": "lead"})
}

// designApproval returns the approval that covers snapshot snap, or "".
func designApproval(s *State, snap string) string {
	for i := len(s.Notes) - 1; i >= 0; i-- {
		n := s.Notes[i]
		if n.Kind != "decision" || n.Ref != "approve-design" || n.Snapshot != snap || n.Seq <= s.ScopeSeq {
			continue
		}
		if n.Actor == "user" || (s.Risk != "sensitive" && n.Source == "user_chat") {
			return fmt.Sprintf("%s (%s)", clip(n.Text, 200), n.Source)
		}
	}
	return ""
}

// designGate is the finish gate in Design mode.
func (h *handle) designGate(ctx context.Context, snap snapshot.Snapshot, res *FinishResult) {
	s := h.st
	if s.Design == "" {
		res.Missing = append(res.Missing, "No design document recorded: ship_record(kind=design, text=<repository path of the design doc>).")
	} else if _, err := snapshot.ShowFile(ctx, s.Root, snap.Tree, s.Design); err != nil {
		res.Missing = append(res.Missing, "The design document "+s.Design+" is not in the current snapshot. Save it.")
	}
	if len(s.Criteria) == 0 {
		res.Missing = append(res.Missing, "No acceptance criteria. Record them (with the commands that will prove them) before the design is approved.")
	}
	if len(s.Plan) == 0 {
		res.Missing = append(res.Missing, "No task plan. Record it with ship_record(kind=plan).")
	}
	if files, err := snapshot.ChangedFiles(ctx, s.Root, s.StartTree, snap.Tree); err != nil {
		res.Missing = append(res.Missing, "Could not list changed files: "+err.Error())
	} else {
		var other []string
		for _, f := range files {
			if f != s.Design {
				other = append(other, f)
			}
		}
		if len(other) > 0 {
			res.Missing = append(res.Missing, "Design mode changes only the design document; revert or move these to the build step: "+strings.Join(firstN(other, 8), ", "))
		}
	}
	if len(res.Missing) > 0 {
		return
	}
	if s.Risk != "routine" {
		r := reviewAt(s, "design", snap.ID, h.e.Now())
		switch r.Status {
		case "pass":
			res.ReviewPacket = r.Request.Packet
			res.Proof = append(res.Proof, capitalize(r.describe())+".")
		case "fail", "disputed":
			res.Missing = append(res.Missing, capitalize(r.describe())+". Revise the design and request a new review, or ask the owner to dismiss a finding.")
		default:
			res.Missing = append(res.Missing, "Standard and sensitive designs need an independent design review of this snapshot ("+r.describe()+"): ship_review_request(target=design), then invoke ship-reviewer.")
		}
		if a := designApproval(s, snap.ID); a != "" {
			res.Proof = append(res.Proof, "Owner approved this design: "+a)
		} else if s.Risk == "sensitive" {
			res.Missing = append(res.Missing, fmt.Sprintf("The owner must approve this design in a terminal: %s (after the review passes; any later edit needs a new approval).", offer(s, h.charter, snap.ID, "approve-design", "")))
		} else {
			res.Missing = append(res.Missing, "The owner must approve this design. Show them the design and the review result; record their exact words with ship_record(kind=design_approval, source=user_chat). Any later edit needs a new approval.")
		}
	}
	h.scanSecrets(ctx, snap, res)
	if len(res.Missing) == 0 {
		res.Status = statusDesignApproved
		res.Proof = append(res.Proof, fmt.Sprintf("Design %s, %d criteria and a %d-step plan recorded.", s.Design, len(s.Criteria), len(s.Plan)))
	}
}

// frozenReview is the snapshot selected when standalone Review started.
func (s *State) frozenReview() snapshot.Snapshot {
	return snapshot.Snapshot{ID: s.StartSnapshot, Tree: s.StartTree}
}

func (h *handle) reviewModeGate(res *FinishResult) {
	s := h.st
	snap := s.frozenReview()
	res.Snapshot, res.Tree = snap.ID, snap.Tree
	r := reviewAt(s, "code", snap.ID, h.e.Now())
	switch r.Status {
	case "pass", "fail", "disputed":
	default:
		res.Missing = append(res.Missing, "No review report for the starting snapshot ("+r.describe()+"). Call ship_review_request, invoke ship-reviewer with the packet, then finish.")
		return
	}
	res.ReviewPacket = r.Request.Packet
	res.Status = StReviewed
	res.Proof = append(res.Proof, fmt.Sprintf("Reviewer verdict %s on %s (packet %s): %s", r.Report.Verdict, snap.ID, r.Request.Packet, clip(r.Report.Summary, 300)))
	for _, f := range r.Report.Findings {
		if f.Citation == "dropped" {
			continue
		}
		res.Proof = append(res.Proof, fmt.Sprintf("%s %s %s at %s:%d (citation %s)", f.ID, f.Severity, clip(f.Title, 120), f.File, f.Line, f.Citation))
	}
}

// concludeDesign records the outcome of a passed design gate: the approval event and
// the switch to Build on the same item. The item stays active.
func (h *handle) concludeDesign(res FinishResult, summary string) (*FinishResult, string, error) {
	if err := h.append("finish_attempt", res.Snapshot, res); err != nil {
		return nil, "", err
	}
	if err := h.append("design_approved", res.Snapshot, DesignApproval{Snapshot: res.Snapshot, Doc: h.st.Design, Packet: res.ReviewPacket, Approval: designApproval(h.st, res.Snapshot)}); err != nil {
		return nil, "", err
	}
	if err := h.append("mode", res.Snapshot, map[string]string{"mode": "build", "reason": "design approved: " + clip(summary, 200)}); err != nil {
		return nil, "", err
	}
	handoff := RenderHandoff(h.st, h.charter)
	if steps := buildSteps(h.st); steps != "" {
		handoff = steps + "\n\n" + handoff
	}
	return &res, handoff + h.warning(), nil
}

// modeChangeProblem says why the Lead may not switch the item to mode m, or "".
func (h *handle) modeChangeProblem(m string) string {
	switch {
	case m == h.st.Mode:
		return "the item is already in " + m + " mode"
	case m == "answer":
		return "start a separate read-only item for a question"
	case m == "review" || h.st.Mode == "review":
		return "review mode is chosen when the item starts (with its base ref); start a new item instead"
	case h.st.Mode == "design" && h.st.Risk != "routine" && h.st.DesignApproved == nil:
		return "a standard or sensitive design must pass its gate first: finish the design (ship_finish) once it is reviewed and approved"
	}
	return ""
}
