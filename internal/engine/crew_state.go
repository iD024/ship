package engine

import (
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/record"
)

// What the events of a crew, and of the git effects behind it, do to an item's state.

// crewKinds are the events of a crew that change more than the crew's existence.
var crewKinds = map[string]bool{
	"wave_started": true, "task_packet": true, "task_superseded": true, "task_claimed": true, "task_write": true,
	"task_run": true, "task_reported": true, "task_rejected": true, "wave_integrated": true,
	"integration_applied": true, "integration_held": true, "crew_solo": true, "crew_grant": true, "work_saved": true,
	"task_report_failed": true,
}

// crew is the item's crew, made when its first event is folded.
func (s *State) crew() *Crew {
	if s.Crew == nil {
		s.Crew = &Crew{}
	}
	return s.Crew
}

// builderSide is the attempt behind packet, marked as heard from at the event's time.
func (s *State) builderSide(packet string, e record.Event) *TaskAttempt {
	a := s.crew().attempt(packet)
	if a != nil {
		a.LastSide = e.TS
	}
	return a
}

func foldWaveStarted(s *State, e record.Event) {
	c := s.crew()
	w, _ := decoded[WaveState](e)
	w.Seq, w.Started = e.Seq, e.TS
	if len(c.Waves) == 0 || w.Fresh {
		c.Base, c.Apply = w.Base, nil
	}
	c.Waves = append(c.Waves, &w)
}

func foldTaskPacket(s *State, e record.Event) {
	c := s.crew()
	a, _ := decoded[TaskAttempt](e)
	a.Seq, a.Created = e.Seq, e.TS
	for _, o := range c.Attempts {
		if o.Task == a.Task && o.Superseded == "" {
			o.Superseded = "attempt " + itoaInt(a.Attempt) + " replaced it"
		}
	}
	c.Attempts = append(c.Attempts, &a)
}

func foldTaskSuperseded(s *State, e record.Event) {
	p, _ := decoded[struct{ Packet, Reason string }](e)
	if a := s.crew().attempt(p.Packet); a != nil && a.Superseded == "" {
		a.Superseded = p.Reason
	}
}

func foldWorkSaved(s *State, e record.Event) {
	w, _ := decoded[SavedWork](e)
	if a := s.crew().attempt(w.Packet); a != nil {
		a.Saved = &w
	}
}

func foldTaskClaimed(s *State, e record.Event) {
	p, _ := decoded[struct {
		Packet   string    `json:"packet"`
		Deadline time.Time `json:"deadline"` // 0.3.10; before that it ran from the hand-out
	}](e)
	a := s.builderSide(p.Packet, e)
	if a == nil || a.ClaimSession != "" {
		return
	}
	a.Claimed, a.ClaimSession = e.TS, e.Session
	if !p.Deadline.IsZero() {
		a.Deadline = p.Deadline
	}
}

func foldTaskWrite(s *State, e record.Event) {
	p, _ := decoded[struct {
		Packet string `json:"packet"`
	}](e)
	if a := s.builderSide(p.Packet, e); a != nil {
		a.Writes++
	}
}

func foldTaskRun(s *State, e record.Event) {
	p, _ := decoded[struct {
		Packet   string          `json:"packet"`
		Evidence evidence.Record `json:"evidence"`
		Made     string          `json:"made"`
	}](e)
	a := s.builderSide(p.Packet, e)
	if a == nil {
		return
	}
	if p.Evidence.Purpose == "run" {
		a.Made = p.Made
	}
	if p.Evidence.Derived != "" { // SHIP's own run at the report
		s.addRun(p.Evidence, e.Seq)
		return
	}
	a.Runs = append(a.Runs, p.Evidence)
	// A Builder's RED is the criterion's historical RED (it failed before the
	// fix, whichever worktree it ran in). Its GREEN never proves your checkout.
	if evidence.IsValidRed(p.Evidence) {
		s.addRun(p.Evidence, e.Seq)
	}
}

func foldTaskReported(s *State, e record.Event) {
	r, _ := decoded[TaskReport](e)
	r.Seq, r.TS = e.Seq, e.TS
	if a := s.builderSide(r.Packet, e); a != nil {
		a.Report, a.HandIn = &r, nil
	}
}

func foldTaskReportFailed(s *State, e record.Event) {
	f, _ := decoded[FailedHandIn](e)
	f.TS = e.TS
	if a := s.builderSide(f.Packet, e); a != nil {
		a.HandIn = &f
	}
}

func foldTaskRejected(s *State, e record.Event) {
	p, _ := decoded[struct{ Packet, Text string }](e)
	if a := s.builderSide(p.Packet, e); a != nil {
		a.Rejections, a.HandIn = append(a.Rejections, p.Text), nil
	}
}

func foldWaveIntegrated(s *State, e record.Event) {
	in, _ := decoded[Integration](e)
	in.Seq, in.TS = e.Seq, e.TS
	if w := s.crew().Wave(in.Wave); w != nil {
		w.Integrated = &in
	}
}

func foldIntegrationApplied(s *State, e record.Event) {
	r, _ := decoded[ApplyResult](e)
	r.Seq = e.Seq
	r.Applied = e.Kind == "integration_applied"
	s.crew().Apply = &r
}

func foldCrewSolo(s *State, e record.Event) {
	c := s.crew()
	p, _ := decoded[struct {
		Reason string
		Keeps  bool
	}](e)
	c.Solo, c.Keeps = p.Reason, p.Keeps
	for _, a := range c.Attempts {
		if a.Superseded == "" && a.Report == nil {
			a.Superseded = wentSolo
		}
	}
}

func foldCrewGrant(s *State, e record.Event) {
	c := s.crew()
	p, _ := decoded[struct{ Task, Reason string }](e)
	if c.Grants == nil {
		c.Grants, c.Granted = map[string]int{}, map[string]Grant{}
	}
	c.Grants[p.Task]++
	c.Granted[p.Task] = Grant{Seq: e.Seq, Words: p.Reason}
}

func foldEffect(s *State, e record.Event) {
	ef, _ := decoded[Effect](e)
	if s.Effects == nil {
		s.Effects = map[string]*Effect{}
	}
	switch e.Kind {
	case "effect_intent":
		ef.Seq = e.Seq
		s.Effects[ef.ID] = &ef
		s.EffectOrder = append(s.EffectOrder, ef.ID)
	case "effect_done":
		if cur := s.Effects[ef.ID]; cur != nil {
			cur.Done, cur.Result, cur.Error = true, ef.Result, ef.Error
		}
	}
}
