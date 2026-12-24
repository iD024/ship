package engine

import (
	"github.com/iD024/ship/internal/record"
)

// What design and review events do to an item's state.

func foldDesign(s *State, e record.Event) {
	p, _ := decoded[struct {
		Path string `json:"path"`
	}](e)
	s.Design = p.Path
}

func foldDesignApproved(s *State, e record.Event) {
	p, _ := decoded[DesignApproval](e)
	p.Seq = e.Seq
	s.DesignApproved = &p
}

func foldReviewRequested(s *State, e record.Event) {
	p, _ := decoded[ReviewRequest](e)
	p.Seq = e.Seq
	if p.Scope == "" {
		p.Scope = s.scopeDigest()
	}
	s.Reviews = append(s.Reviews, p)
}

func foldReviewCarried(s *State, e record.Event) {
	p, _ := decoded[struct{ Packet, Snapshot string }](e)
	if r := s.requestByPacket(p.Packet); r != nil && p.Snapshot != "" {
		r.Carried = append(r.Carried, p.Snapshot)
	}
}

func foldReviewFetched(s *State, e record.Event) {
	p, _ := decoded[struct{ Packet string }](e)
	if r := s.requestByPacket(p.Packet); r != nil {
		r.Fetched++
	}
}

func foldReviewSearch(s *State, e record.Event) {
	p, _ := decoded[struct{ Packet string }](e)
	if r := s.requestByPacket(p.Packet); r != nil {
		r.Searches++
	}
}

func foldReviewSubmitted(s *State, e record.Event) {
	p, _ := decoded[ReviewReport](e)
	p.Seq, p.Actor = e.Seq, e.Actor
	req := s.requestByPacket(p.Packet)
	if req != nil {
		for i := range p.Findings {
			p.Findings[i].ID = req.findingID(i, p.Correction)
		}
	}
	s.Reports = append(s.Reports, p)
	// A report that does not pass returns a pending owner review to active.
	if s.Status == StReadyForReview && req != nil && reviewAt(s, req.Target, req.Snapshot, e.TS).Status != "pass" {
		s.Status = StActive
	}
}

// foldFindingDismissed: only the owner can dismiss a finding.
func foldFindingDismissed(s *State, e record.Event) {
	if e.Actor != "user" {
		return
	}
	n := noteOf(e)
	if f := s.reviewFinding(n.Ref); f != nil {
		n.Ref = f.ID
	}
	s.Dismissed[n.Ref] = &n
}

func foldReviewAsked(s *State, e record.Event) {
	if p, ok := decoded[ReviewAsk](e); ok {
		p.TS = e.TS
		s.ReviewAsked = &p
	}
}

func foldReviewAccepted(s *State, e record.Event) {
	if p, ok := decoded[Acceptance](e); ok {
		s.Accepted = &p
	}
}
