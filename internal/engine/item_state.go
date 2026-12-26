package engine

import (
	"slices"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/record"
)

// What the events of an item itself do to its state: start, scope, notes, runs, finish.

func foldItemStarted(s *State, e record.Event) {
	p, _ := decoded[startedPayload](e)
	s.Item, s.Request, s.Mode, s.Risk, s.Reason = e.Item, p.Request, p.Mode, p.Risk, p.Reason
	s.Root, s.Project, s.BaseCommit, s.BaseTree = p.Root, p.Project, p.BaseCommit, p.BaseTree
	s.StartSnapshot, s.StartTree = p.Snapshot, p.BaseTree
	s.Created = e.TS
	s.Approved = p.Charter
	s.ReviewBase, s.ReviewBaseTree = p.ReviewBase, p.ReviewBaseTree
	s.MapSource, s.Map, s.Skills = p.MapSource, p.Map, p.Skills
	s.Spec, s.SpecRole, s.SpecPart, s.SpecIntake = p.Spec, p.SpecRole, p.SpecPart, p.SpecIntake
	s.SpecFresh = p.SpecFresh
}

// foldItemRebased: the item's base tree was lost in a crash.
func foldItemRebased(s *State, e record.Event) {
	if p, ok := decoded[ItemRebased](e); ok && p.Tree != "" {
		s.BaseTree, s.StartTree = p.Tree, p.Tree
		s.LoweredTree, s.LoweredSnapshot = "", ""
	}
}

func foldCharterApproved(s *State, e record.Event) {
	if c, ok := decoded[policy.Charter](e); ok {
		s.Approved = &c
	}
}

func foldMode(s *State, e record.Event) {
	p, _ := decoded[struct {
		Mode, Reason string
		Charter      *policy.Charter
	}](e)
	if s.Mode == "answer" && p.Charter != nil {
		s.Approved = p.Charter
	}
	s.Mode = p.Mode
}

func foldRisk(s *State, e record.Event) {
	p, _ := decoded[struct {
		Risk   string   `json:"risk"`
		Reason string   `json:"reason"`
		Files  []string `json:"files"`
	}](e)
	if e.Kind == "risk_lowered" && e.Actor == "user" {
		lower, _ := decoded[struct{ Tree string }](e)
		s.LoweredTree, s.LoweredSnapshot = lower.Tree, e.Snapshot
	}
	s.Risk = p.Risk
	s.RiskRaises = append(s.RiskRaises, p.Reason)
}

// foldCriteria adds criteria, or replaces those whose id is already there.
func foldCriteria(s *State, e record.Event) {
	p, _ := decoded[struct {
		Criteria []Criterion `json:"criteria"`
		Dropped  []string    `json:"dropped"`
	}](e)
	s.Criteria = slices.DeleteFunc(s.Criteria, func(c Criterion) bool { return slices.Contains(p.Dropped, c.ID) })
	for _, c := range p.Criteria {
		s.upsertCriterion(c, e.Seq)
	}
}

func (s *State) upsertCriterion(c Criterion, seq int) {
	found := false
	for i := range s.Criteria {
		if s.Criteria[i].ID == c.ID {
			if s.Criteria[i] != c {
				s.CriterionSeq[c.ID] = seq
			}
			s.Criteria[i], found = c, true
		}
	}
	if !found {
		s.CriterionSeq[c.ID] = seq
		s.Criteria = append(s.Criteria, c)
	}
}

func foldPlan(s *State, e record.Event) {
	p, _ := decoded[struct {
		Steps []Step `json:"steps"`
		Tasks []Task `json:"tasks"`
	}](e)
	s.Plan, s.Tasks = p.Steps, p.Tasks
}

func foldStep(s *State, e record.Event) {
	p, _ := decoded[Step](e)
	s.PlanTracked = true
	for i := range s.Plan {
		if s.Plan[i].ID == p.ID {
			s.Plan[i].Status = p.Status
		}
	}
}

func foldNote(s *State, e record.Event) {
	n := noteOf(e)
	if s.newAnswer(n) {
		s.SpecEditSeq = e.Seq
	}
	s.Notes = append(s.Notes, n)
}

func foldBlocker(s *State, e record.Event) {
	n := noteOf(e)
	n.Open = true
	s.Notes = append(s.Notes, n)
	if !Terminal(s.Status) {
		s.Status = StBlocked
	}
}

func foldUnblocked(s *State, e record.Event) {
	n := noteOf(e)
	for i := range s.Notes {
		if s.Notes[i].Kind == "blocker" && (n.Ref == "" || s.Notes[i].Ref == n.Ref) {
			s.Notes[i].Open = false
		}
	}
	if s.Status == StBlocked && len(s.OpenBlockers()) == 0 {
		s.Status = StActive
	}
	s.Notes = append(s.Notes, n)
}

func foldQuotaReading(s *State, e record.Event) {
	if p, ok := decoded[QuotaReading](e); ok {
		p.TS = e.TS
		s.Quota = append(s.Quota, p)
	}
}

func foldRunStarted(s *State, e record.Event) {
	p, _ := decoded[OpenRun](e)
	p.Session, p.Seq = e.Session, e.Seq
	s.Open[p.RunID] = p
}

func foldRunFinished(s *State, e record.Event) {
	p, _ := decoded[struct {
		RunID    string          `json:"run_id"`
		Evidence evidence.Record `json:"evidence"`
		Changed  bool            `json:"changed"`
	}](e)
	delete(s.Open, p.RunID)
	if p.Changed {
		if s.ChangedTree == nil {
			s.ChangedTree = map[string]bool{}
		}
		s.ChangedTree[p.Evidence.ID] = true
	}
	if p.Evidence.ID != "" {
		s.addRun(p.Evidence, e.Seq)
	}
}

// foldBaseRun: the engine's run of a check criterion before its task started (0.3.9).
func foldBaseRun(s *State, e record.Event) {
	p, ok := decoded[struct {
		Evidence evidence.Record `json:"evidence"`
	}](e)
	if ok && p.Evidence.ID != "" {
		s.addRun(p.Evidence, e.Seq)
	}
}

func (s *State) addRun(r evidence.Record, seq int) {
	s.Runs = append(s.Runs, r)
	s.RunSeq[r.ID] = seq
}

func foldFinishAttempt(s *State, e record.Event) {
	p, _ := decoded[FinishResult](e)
	p.Seq, p.At = e.Seq, e.TS
	s.LastFinish = &p
}

func foldReconciled(s *State, e record.Event) {
	p, _ := decoded[Reconcile](e)
	p.Seq = e.Seq
	s.LastReconcile = &p
	if s.Status == StReadyForReview && (s.LastFinish == nil || p.Snapshot != s.LastFinish.Snapshot || p.EnvChanged) {
		s.Status = StActive
	}
}

func foldDisclosures(s *State, e record.Event) {
	p, _ := decoded[struct{ Text string }](e)
	s.Disclosures = p.Text
}

func foldStatus(s *State, e record.Event) {
	p, _ := decoded[struct {
		Status  string `json:"status"`
		Summary string `json:"summary"`
	}](e)
	s.Status = p.Status
	if p.Summary != "" {
		s.Summary = p.Summary
	}
}
