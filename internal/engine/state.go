package engine

import (
	"encoding/json"
	"github.com/iD024/ship/internal/fsx"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/spec"
)

// Item statuses.
const (
	StActive         = "active"
	StBlocked        = "blocked"
	StReadyForReview = "ready_for_review"
	StVerified       = "verified"
	StAnswered       = "answered"
	StException      = "closed_with_exception"
	StCancelled      = "cancelled"
	StReviewed       = "reviewed" // Review mode: findings and a verdict recorded for a snapshot
	StChecked        = "checked"  // 0.3.1: every check passed on the current files; the Reviewer is off, so nobody independent looked
)

// Terminal reports whether no more work happens on an item with this status.
func Terminal(s string) bool {
	return s == StVerified || s == StAnswered || s == StException || s == StCancelled || s == StReviewed || s == StChecked
}

// Criterion is one acceptance criterion with the check that proves it.
type Criterion struct {
	ID        string `json:"id"`
	Expect    string `json:"expect"`
	Check     string `json:"check"`
	Cwd       string `json:"cwd,omitempty"`
	ExpectRed bool   `json:"expect_red"`
}

// Step is one plan step.
type Step struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"` // todo | doing | done | skipped
}

// Note is a decision, blocker, lesson, dead end or plain note.
type Note struct {
	Seq      int       `json:"seq"`
	TS       time.Time `json:"ts"`
	Actor    string    `json:"actor"`
	Kind     string    `json:"kind"`
	Text     string    `json:"text"`
	Source   string    `json:"source,omitempty"` // user_chat | user_cli | lead | engine
	Ref      string    `json:"ref,omitempty"`
	Snapshot string    `json:"snapshot,omitempty"`
	Open     bool      `json:"open,omitempty"`
}

// OpenRun is a run_started without its run_finished.
type OpenRun struct {
	RunID    string `json:"run_id"`
	Command  string `json:"command"`
	PID      int    `json:"pid"`
	PGID     int    `json:"pgid"`
	PIDStart string `json:"pid_start"`
	Session  string `json:"session"`
	Seq      int    `json:"seq"`
	// ServerPID and ServerStart (0.3.7) identify the SHIP process that started the run,
	// so a run whose server died is recognised and cleaned up without a manual resume.
	ServerPID   int    `json:"server_pid,omitempty"`
	ServerStart string `json:"server_start,omitempty"`
}

// cutOff reports whether the process that started an open run is gone, so nothing will
// ever record its result (0.3.7). Runs from before 0.3.7 carry no server pid: they count
// as cut off once the command itself has ended.
func (o OpenRun) cutOff(session string) bool {
	if o.Session == session {
		return false
	}
	if o.ServerPID > 0 {
		return !fsx.Alive(o.ServerPID, o.ServerStart)
	}
	return !fsx.Alive(o.PID, o.PIDStart)
}

// allCutOff reports whether every open run of s is cut off (and there is at least one).
func allCutOff(s *State, session string) bool {
	if len(s.Open) == 0 {
		return false
	}
	for _, o := range s.Open {
		if !o.cutOff(session) {
			return false
		}
	}
	return true
}

// FinishResult is the outcome of a finish attempt.
type FinishResult struct {
	Status   string   `json:"status"`
	Missing  []string `json:"missing,omitempty"`
	Proof    []string `json:"proof,omitempty"`
	Snapshot string   `json:"snapshot"`
	Tree     string   `json:"tree,omitempty"`
	// EvidenceIDs cite, in check order (criteria, then done checks), the evidence a
	// successful attempt relied on. PolicyID identifies its effective charter. Both are
	// absent in attempts recorded before M1 hardening.
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
	PolicyID    string   `json:"policy_id,omitempty"`
	// ReviewPacket is the independent review this attempt relied on (M2).
	ReviewPacket string `json:"review_packet,omitempty"`
	// Caveats are the review's non-blocking (P2/P3) findings, repeated in the result so
	// they aren't lost behind VERIFIED (M2.8). Never a gate.
	Caveats []string `json:"caveats,omitempty"`
	Seq     int      `json:"-"`
	// Spec (0.3.4) is spec progress text shown with the result; never stored.
	Spec string `json:"-"`
	// Regressions (0.3.7) are the earlier parts' checks this finish broke, with their
	// output, so a fix packet can carry them. Never stored; Missing has the same lines.
	Regressions []Regression `json:"-"`
}

// FixGrant is the event fix_grant (0.3.7): the owner's words granting one more Builder
// fix after the part's fix steps ran out, and the Lead's optional diagnosis for it.
type FixGrant struct {
	Text string `json:"text"`
	Hint string `json:"hint,omitempty"`
}

// Regression is one earlier part's check that fails on the current tree (0.3.7).
type Regression struct {
	Line    string // the Missing line
	Part    string
	Item    string
	Command string
	Tail    string
}

// State is the projection of an item's events. It is never stored; it is recomputed.
type State struct {
	Now                          time.Time
	ScopeSeq                     int
	LoweredTree, LoweredSnapshot string
	Item, Project, Root          string
	Request, Mode, Risk          string
	Reason                       string
	Status                       string
	Created, Updated             time.Time
	BaseCommit, BaseTree         string
	StartSnapshot, StartTree     string
	Approved                     *policy.Charter
	PolicyPending                bool   // current observation, recomputed on open
	Guard                        string // current observation of host hooks, recomputed on open
	CriterionSeq                 map[string]int
	Criteria                     []Criterion
	Plan                         []Step
	// M3: the task plan, carried on the plan event beside steps derived from it.
	Tasks []Task
	// M3: whether the recorded task plan runs as a crew, and why not.
	CrewPlanned bool
	CrewWhy     string
	// M3: git effects behind a crew, by id, in the order they were intended.
	Effects     map[string]*Effect
	EffectOrder []string
	// M3: the crew, nil until a wave starts.
	Crew *Crew
	// PlanTracked: a step event was recorded. M2.5 stopped asking for step progress, so
	// an untracked plan is shown without statuses instead of as all "todo".
	PlanTracked   bool `json:"-"`
	Runs          []evidence.Record
	RunSeq        map[string]int // evidence id -> event seq
	Open          map[string]OpenRun
	Notes         []Note
	Waivers       []Note
	LastFinish    *FinishResult
	LastReconcile *Reconcile
	BudgetHits    []Note
	Summary       string
	Events        int
	LastSeq       int
	LeaseSession  string
	RiskRaises    []string
	// M2: design, review base and independent review.
	Design                     string
	DesignApproved             *DesignApproval
	ReviewBase, ReviewBaseTree string
	Reviews                    []ReviewRequest
	Reports                    []ReviewReport
	Rejected                   []Note
	Resolutions                []Note
	Dismissed                  map[string]*Note // finding id or packet id -> owner's dismissal
	// M2.7
	MapSource   string
	Map         []string
	Skills      []string
	Disclosures string // the newest disclosures given at review request or finish
	// 0.3.4: spec intake. Spec is the spec file's project-relative path; SpecRole is
	// "intake" (reads the spec and plans parts) or "part" (builds one part of the plan).
	Spec, SpecRole, SpecPart, SpecIntake string
	SpecSrc                              *specSource // the newest outline recorded by an intake
	SpecPlan                             spec.Plan   // the intake's merged plan
	// 0.3.5: the design recorded on an intake, the files the engine wrote when it
	// finished, and the seq of the newest spec or spec_design event (the "one yes" must
	// come after it).
	SpecDesign   *SpecDesign
	SpecFiles    *SpecFiles
	SpecEditSeq  int
	SpecFresh    bool            // an intake whose plan doesn't carry earlier parts over
	Run          string          // 0.3.6: the run an intake or part belongs to (event spec_run)
	Issued       map[string]bool // 0.3.6 conductor events: packet ids Next handed out
	LastStep     *ConductStep
	SetupRuns    []SetupRun
	PartSummary  string
	BranchCommit *BranchCommit
	Takeovers    []Takeover             // 0.3.6: checkout edits to in-flight tasks' files (event lead_takeover)
	FixGrants    []FixGrant             // 0.3.7: the owner's "fix it" after the fix steps ran out (event fix_grant)
	RunChecks    []spec.DoneCheck       // 0.3.7: the approved plan's done checks, gating this part (event run_checks)
	Reinvoked    map[string][]time.Time // 0.3.7: packet -> when ship_next started its Builder again (event builder_reinvoke)
	Quota        []QuotaReading         // 0.3.6: the owner's readings of the App's quota indicator (event quota_reading)
	Did          int                    // 0.3.6: tasks the Lead built itself (conduct_step "did")
}

// QuotaReading is the event quota_reading: a percentage the owner read off the App.
type QuotaReading struct {
	Percent int       `json:"percent"`
	TS      time.Time `json:"-"`
}

// Takeover is the event lead_takeover: the checkout changed files an in-flight task
// writes, so the Lead (or the owner) edited them while a Builder held the task.
type Takeover struct {
	Task  string   `json:"task"`
	Wave  int      `json:"wave"`
	Files []string `json:"files"`
	// Reason (0.3.7) is "after_ask" for checkout edits between a failed part finish and a
	// passing one with no Builder fix applied in between; empty for wave takeovers.
	Reason string `json:"reason,omitempty"`
}

// ConductStep is the event conduct_step.
type ConductStep struct {
	Step    int      `json:"step"`
	Action  string   `json:"action"`
	Packets []string `json:"packets,omitempty"`
	Task    string   `json:"task,omitempty"`
}

// SetupRun is the event setup_run (Task is empty for a part's setup).
type SetupRun struct {
	Part    string `json:"part"`
	Task    string `json:"task,omitempty"`
	Index   int    `json:"index"`
	Command string `json:"command"`
	OK      bool   `json:"ok"`
}

// BranchCommit is the event branch_commit.
type BranchCommit struct {
	Branch string `json:"branch"`
	Commit string `json:"commit"`
	Base   string `json:"base"`
	Part   string `json:"part"`
	Run    string `json:"run"`
}

func (s *State) setupDone(part, task string, index int) bool {
	return slices.ContainsFunc(s.SetupRuns, func(r SetupRun) bool { return r.OK && r.Part == part && r.Task == task && r.Index == index })
}

// run is the run this spec item belongs to. A 0.3.5 item has no spec_run: an intake is
// its own run and a part belongs to its intake's.
func (s *State) run() string {
	switch {
	case s.Run != "":
		return s.Run
	case s.SpecRole == "intake":
		return s.Item
	}
	return s.SpecIntake
}

// SpecDesign is the design text of an intake (event spec_design).
type SpecDesign struct {
	Text string `json:"text"`
	SHA  string `json:"sha"`
}

// SpecFileRef is a file the engine wrote, with the hash of what it wrote.
type SpecFileRef struct {
	Path string `json:"path"`
	SHA  string `json:"sha"`
}

// SpecFiles is the event spec_files: the design and plan files of a finished intake.
type SpecFiles struct {
	Design SpecFileRef `json:"design"`
	Plan   SpecFileRef `json:"plan"`
}

// DesignApproval records that a design passed its gate.
type DesignApproval struct {
	Seq      int    `json:"-"`
	Snapshot string `json:"snapshot"`
	Doc      string `json:"doc"`
	Packet   string `json:"packet,omitempty"`
	Approval string `json:"approval,omitempty"`
}

// Reconcile is what a resume found.
type Reconcile struct {
	Snapshot      string   `json:"snapshot"`
	Tree          string   `json:"tree"`
	Seq           int      `json:"-"`
	PrevSnapshot  string   `json:"prev_snapshot"`
	Changed       []string `json:"changed,omitempty"`
	StaleEvidence []string `json:"stale_evidence,omitempty"`
	KilledOrphans []string `json:"killed_orphans,omitempty"`
	Takeover      bool     `json:"takeover,omitempty"`
	// EnvChanged: this session would run the pending review's checks in a different
	// environment from the one that produced its evidence.
	EnvChanged bool `json:"env_changed,omitempty"`
}

type startedPayload struct {
	Charter    *policy.Charter `json:"charter,omitempty"`
	Request    string          `json:"request"`
	Mode       string          `json:"mode"`
	Risk       string          `json:"risk"`
	Reason     string          `json:"reason"`
	Root       string          `json:"root"`
	Project    string          `json:"project"`
	BaseCommit string          `json:"base_commit"`
	BaseTree   string          `json:"base_tree"`
	Snapshot   string          `json:"snapshot"`
	// Review mode: the ref whose tree the reviewed change is compared with.
	ReviewBase     string `json:"review_base,omitempty"`
	ReviewBaseTree string `json:"review_base_tree,omitempty"`
	// M2.7: the map source and files suggested at start, and the skills the briefing
	// named. Shown by ship stats; never a gate.
	MapSource string   `json:"map_source,omitempty"`
	Map       []string `json:"map,omitempty"`
	Skills    []string `json:"skills,omitempty"`
	// 0.3.4: set on spec items only.
	Spec       string `json:"spec,omitempty"`
	SpecRole   string `json:"spec_role,omitempty"`
	SpecPart   string `json:"part,omitempty"`
	SpecIntake string `json:"spec_intake,omitempty"`
	SpecFresh  bool   `json:"spec_fresh,omitempty"` // 0.3.5: earlier parts don't carry over
}

// Project folds events into State.
func Project(evs []record.Event) *State {
	s := &State{CriterionSeq: map[string]int{}, Open: map[string]OpenRun{}, RunSeq: map[string]int{}, Status: StActive, Dismissed: map[string]*Note{}, Issued: map[string]bool{}}
	for _, e := range evs {
		s.Events++
		s.LastSeq = e.Seq
		s.Updated = e.TS
		note := func(kind string) Note {
			var p struct {
				Text   string `json:"text"`
				Source string `json:"source"`
				Ref    string `json:"ref"`
			}
			_ = e.Decode(&p)
			return Note{Snapshot: e.Snapshot, Seq: e.Seq, TS: e.TS, Actor: e.Actor, Kind: kind, Text: p.Text, Source: p.Source, Ref: p.Ref}
		}
		// A pending review covers exactly the facts evaluated by its finish attempt. Any
		// event that could change them returns the item to active.
		if s.Status == StReadyForReview {
			switch e.Kind {
			case "criteria", "plan", "step", "design", "mode", "risk_raised", "risk_lowered", "waiver", "charter_approved", "run_started", "run_finished", "finish_attempt":
				s.Status = StActive
			}
		}
		switch e.Kind {
		case "criteria", "plan", "step", "design":
			s.ScopeSeq = e.Seq
			s.DesignApproved = nil
		}
		switch e.Kind {
		case "item_started":
			var p startedPayload
			_ = e.Decode(&p)
			s.Item, s.Request, s.Mode, s.Risk, s.Reason = e.Item, p.Request, p.Mode, p.Risk, p.Reason
			s.Root, s.Project, s.BaseCommit, s.BaseTree = p.Root, p.Project, p.BaseCommit, p.BaseTree
			s.StartSnapshot, s.StartTree = p.Snapshot, p.BaseTree
			s.Created = e.TS
			s.Approved = p.Charter
			s.ReviewBase, s.ReviewBaseTree = p.ReviewBase, p.ReviewBaseTree
			s.MapSource, s.Map, s.Skills = p.MapSource, p.Map, p.Skills
			s.Spec, s.SpecRole, s.SpecPart, s.SpecIntake = p.Spec, p.SpecRole, p.SpecPart, p.SpecIntake
			s.SpecFresh = p.SpecFresh
		case "builder_reinvoke":
			var p struct {
				Packet string `json:"packet"`
			}
			if e.Decode(&p) == nil && p.Packet != "" {
				if s.Reinvoked == nil {
					s.Reinvoked = map[string][]time.Time{}
				}
				s.Reinvoked[p.Packet] = append(s.Reinvoked[p.Packet], e.TS)
			}
		case "run_checks":
			var p struct {
				Checks []spec.DoneCheck `json:"checks"`
			}
			if e.Decode(&p) == nil {
				s.RunChecks = p.Checks
			}
		case "spec_run":
			var p struct {
				Run string `json:"run"`
			}
			if e.Decode(&p) == nil {
				s.Run = p.Run
			}
		case "quota_reading":
			var p QuotaReading
			if e.Decode(&p) == nil {
				p.TS = e.TS
				s.Quota = append(s.Quota, p)
			}
		case "lead_takeover":
			var p Takeover
			if e.Decode(&p) == nil {
				s.Takeovers = append(s.Takeovers, p)
			}
		case "fix_grant":
			var p FixGrant
			if e.Decode(&p) == nil {
				s.FixGrants = append(s.FixGrants, p)
			}
		case "conduct_step":
			var p ConductStep
			_ = e.Decode(&p)
			s.LastStep = &p
			if p.Action == "did" {
				s.Did++
			}
			for _, id := range p.Packets {
				s.Issued[id] = true
			}
		case "setup_run":
			var p SetupRun
			_ = e.Decode(&p)
			s.SetupRuns = append(s.SetupRuns, p)
		case "part_summary":
			var p struct{ Text string }
			_ = e.Decode(&p)
			s.PartSummary = p.Text
		case "branch_commit":
			var p BranchCommit
			_ = e.Decode(&p)
			s.BranchCommit = &p
		case "spec_source":
			var p specSource
			if e.Decode(&p) == nil {
				s.SpecSrc = &p
			}
		case "spec":
			var p spec.Plan
			if e.Decode(&p) == nil {
				s.SpecPlan = p
				s.SpecEditSeq = e.Seq
			}
		case "spec_design":
			var p SpecDesign
			if e.Decode(&p) == nil {
				s.SpecDesign = &p
				s.SpecEditSeq = e.Seq
			}
		case "spec_files":
			var p SpecFiles
			if e.Decode(&p) == nil {
				s.SpecFiles = &p
			}
		case "design":
			var p struct {
				Path string `json:"path"`
			}
			_ = e.Decode(&p)
			s.Design = p.Path
		case "design_approved":
			var p DesignApproval
			_ = e.Decode(&p)
			p.Seq = e.Seq
			s.DesignApproved = &p
		case "review_requested":
			var p ReviewRequest
			_ = e.Decode(&p)
			p.Seq = e.Seq
			if p.Scope == "" {
				p.Scope = s.scopeDigest()
			}
			s.Reviews = append(s.Reviews, p)
		case "review_carried":
			var p struct{ Packet, Snapshot string }
			_ = e.Decode(&p)
			if r := s.requestByPacket(p.Packet); r != nil && p.Snapshot != "" {
				r.Carried = append(r.Carried, p.Snapshot)
			}
		case "review_packet_fetched":
			var p struct{ Packet string }
			_ = e.Decode(&p)
			if r := s.requestByPacket(p.Packet); r != nil {
				r.Fetched++
			}
		case "review_search":
			var p struct{ Packet string }
			_ = e.Decode(&p)
			if r := s.requestByPacket(p.Packet); r != nil {
				r.Searches++
			}
		case "review_submitted":
			var p ReviewReport
			_ = e.Decode(&p)
			p.Seq, p.Actor = e.Seq, e.Actor
			if req := s.requestByPacket(p.Packet); req != nil {
				for i := range p.Findings {
					p.Findings[i].ID = req.findingID(i, p.Correction)
				}
			}
			s.Reports = append(s.Reports, p)
			// A report that does not pass returns a pending owner review to active.
			if s.Status == StReadyForReview {
				if r := s.requestByPacket(p.Packet); r != nil && reviewAt(s, r.Target, r.Snapshot, e.TS).Status != "pass" {
					s.Status = StActive
				}
			}
		case "review_rejected":
			s.Rejected = append(s.Rejected, note("review_rejected"))
		case "finding_resolved":
			s.Resolutions = append(s.Resolutions, note("finding_resolved"))
		case "finding_dismissed":
			if e.Actor == "user" {
				n := note("finding_dismissed")
				if f := s.reviewFinding(n.Ref); f != nil {
					n.Ref = f.ID
				}
				s.Dismissed[n.Ref] = &n
			}
		case "charter_approved":
			var c policy.Charter
			if e.Decode(&c) == nil {
				s.Approved = &c
			}
		case "lease_acquired":
			s.LeaseSession = e.Session
		case "criteria":
			var p struct {
				Criteria []Criterion `json:"criteria"`
			}
			_ = e.Decode(&p)
			// Upsert by id.
			for _, c := range p.Criteria {
				found := false
				for i := range s.Criteria {
					if s.Criteria[i].ID == c.ID {
						if s.Criteria[i] != c {
							s.CriterionSeq[c.ID] = e.Seq
						}
						s.Criteria[i], found = c, true
					}
				}
				if !found {
					s.CriterionSeq[c.ID] = e.Seq
					s.Criteria = append(s.Criteria, c)
				}
			}
		case "plan":
			var p struct {
				Steps   []Step `json:"steps"`
				Tasks   []Task `json:"tasks"`
				Crew    bool   `json:"crew"`
				CrewWhy string `json:"crew_why"`
			}
			_ = e.Decode(&p)
			s.Plan, s.Tasks, s.CrewPlanned, s.CrewWhy = p.Steps, p.Tasks, p.Crew, p.CrewWhy
		case "step":
			var p Step
			_ = e.Decode(&p)
			s.PlanTracked = true
			for i := range s.Plan {
				if s.Plan[i].ID == p.ID {
					s.Plan[i].Status = p.Status
				}
			}
		case "mode":
			var p struct {
				Mode, Reason string
				Charter      *policy.Charter
			}
			_ = e.Decode(&p)
			if s.Mode == "answer" && p.Charter != nil {
				s.Approved = p.Charter
			}
			s.Mode = p.Mode
		case "risk_raised", "risk_lowered":
			var p struct {
				Risk   string   `json:"risk"`
				Reason string   `json:"reason"`
				Files  []string `json:"files"`
			}
			_ = e.Decode(&p)
			if e.Kind == "risk_lowered" && e.Actor == "user" {
				var lower struct{ Tree string }
				_ = e.Decode(&lower)
				s.LoweredTree, s.LoweredSnapshot = lower.Tree, e.Snapshot
			}
			s.Risk = p.Risk
			s.RiskRaises = append(s.RiskRaises, p.Reason)
		case "decision", "lesson", "dead_end", "note":
			s.Notes = append(s.Notes, note(e.Kind))
		case "blocker":
			n := note("blocker")
			n.Open = true
			s.Notes = append(s.Notes, n)
			if !Terminal(s.Status) {
				s.Status = StBlocked
			}
		case "unblocked":
			n := note("unblocked")
			for i := range s.Notes {
				if s.Notes[i].Kind == "blocker" && (n.Ref == "" || s.Notes[i].Ref == n.Ref) {
					s.Notes[i].Open = false
				}
			}
			if s.Status == StBlocked && len(s.OpenBlockers()) == 0 {
				s.Status = StActive
			}
			s.Notes = append(s.Notes, n)
		case "waiver":
			s.Waivers = append(s.Waivers, note("waiver"))
		case "run_started":
			var p OpenRun
			_ = e.Decode(&p)
			p.Session, p.Seq = e.Session, e.Seq
			s.Open[p.RunID] = p
		case "run_finished":
			var p struct {
				RunID    string          `json:"run_id"`
				Evidence evidence.Record `json:"evidence"`
			}
			_ = e.Decode(&p)
			delete(s.Open, p.RunID)
			if p.Evidence.ID != "" {
				s.Runs = append(s.Runs, p.Evidence)
				s.RunSeq[p.Evidence.ID] = e.Seq
			}
		case "budget_hit":
			s.BudgetHits = append(s.BudgetHits, note("budget_hit"))
		case "finish_attempt":
			var p FinishResult
			_ = e.Decode(&p)
			p.Seq = e.Seq
			s.LastFinish = &p
		case "reconciled":
			var p Reconcile
			_ = e.Decode(&p)
			p.Seq = e.Seq
			s.LastReconcile = &p
			if s.Status == StReadyForReview && (s.LastFinish == nil || p.Snapshot != s.LastFinish.Snapshot || p.EnvChanged) {
				s.Status = StActive
			}
		case "wave_started", "task_packet", "task_superseded", "task_claimed", "task_write", "task_run", "task_reported", "task_rejected", "wave_integrated", "integration_applied", "integration_held", "crew_solo", "crew_poll", "crew_grant":
			s.foldCrew(e)
		case "effect_intent", "effect_done":
			var p Effect
			_ = e.Decode(&p)
			s.foldEffect(e.Kind, e.Seq, p)
		case "disclosures":
			var p struct{ Text string }
			_ = e.Decode(&p)
			s.Disclosures = p.Text
		case "status":
			var p struct {
				Status  string `json:"status"`
				Summary string `json:"summary"`
			}
			_ = e.Decode(&p)
			s.Status = p.Status
			if p.Summary != "" {
				s.Summary = p.Summary
			}
		}
	}
	return s
}

// OpenBlockers returns blockers not yet resolved.
func (s *State) OpenBlockers() []Note {
	var out []Note
	for _, n := range s.Notes {
		if n.Kind == "blocker" && n.Open {
			out = append(out, n)
		}
	}
	return out
}

// NotesOf returns notes of a kind.
func (s *State) NotesOf(kind string) []Note {
	var out []Note
	for _, n := range s.Notes {
		if n.Kind == kind {
			out = append(out, n)
		}
	}
	return out
}

// Waived returns the user's waiver for target, if one applies. A RED waiver
// ("red:AC1") covers the criterion's current definition and survives implementation
// edits; it lapses when the criterion is redefined. A secrets waiver covers only the
// snapshot it was granted on. Waivers recorded before M1 hardening follow the same rules.
func (s *State) Waived(target, snapshot string) *Note {
	for i := len(s.Waivers) - 1; i >= 0; i-- {
		w := &s.Waivers[i]
		if w.Ref != target || w.Actor != "user" {
			continue
		}
		if (target == "secrets" || target == "review" && w.Seq > s.ScopeSeq) && snapshot != "" && w.Snapshot == snapshot {
			return w
		}
		if id, ok := strings.CutPrefix(target, "red:"); ok && s.CriterionSeq[id] > 0 && w.Seq > s.CriterionSeq[id] {
			return w
		}
	}
	return nil
}

func mustJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
