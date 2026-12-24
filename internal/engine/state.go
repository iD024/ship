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
	StChecked        = "checked"  // every check passed on the current files; the Reviewer is off, so nobody independent looked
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
	// Class is "check" for a criterion whose command isn't a test runner: the
	// engine records its RED by running it before the work starts. "" is a test.
	Class string `json:"class,omitempty"`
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

// lookedAround reports whether a run event is of a look-around run that changed nothing:
// it says nothing new about the files the owner is reviewing.
func lookedAround(e record.Event) bool {
	var p struct {
		Purpose  string          `json:"purpose"`
		Changed  bool            `json:"changed"`
		Evidence evidence.Record `json:"evidence"`
	}
	_ = e.Decode(&p)
	return !p.Changed && cmpOr(p.Purpose, p.Evidence.Purpose) == "explore"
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
	Purpose  string `json:"purpose,omitempty"` // 0.3.10
	// ServerPID and ServerStart identify the SHIP process that started the run,
	// so a run whose server died is recognised and cleaned up without a manual resume.
	ServerPID   int    `json:"server_pid,omitempty"`
	ServerStart string `json:"server_start,omitempty"`
}

// cutOff reports whether the process that started an open run is gone, so nothing will
// ever record its result. Runs from before 0.3.7 carry no server pid: they count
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
	// ReviewPacket is the independent review this attempt relied on.
	ReviewPacket string `json:"review_packet,omitempty"`
	// Caveats are the review's non-blocking (P2/P3) findings, repeated in the result so
	// they aren't lost behind VERIFIED. Never a gate.
	Caveats []string `json:"caveats,omitempty"`
	// Accept is what to show the owner when the item waits for them.
	Accept string `json:"-"`
	Seq    int    `json:"-"`
	// At is when the attempt was recorded.
	At time.Time `json:"-"`
	// Spec is spec progress text shown with the result; never stored.
	Spec string `json:"-"`
	// Regressions are the earlier parts' checks this finish broke, with their
	// output, so a fix packet can carry them. Never stored; Missing has the same lines.
	Regressions []Regression `json:"-"`
}

// FixGrant is the event fix_grant: the owner's words granting one more Builder
// fix after the part's fix steps ran out, and the Lead's optional diagnosis for it.
type FixGrant struct {
	Text string `json:"text"`
	Hint string `json:"hint,omitempty"`
}

// Regression is one earlier part's check that fails on the current tree.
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
	// The task plan, carried on the plan event beside steps derived from it.
	Tasks []Task
	// Whether the recorded task plan runs as a crew, and why not.
	CrewPlanned bool
	CrewWhy     string
	// Git effects behind a crew, by id, in the order they were intended.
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
	// Design, review base and independent review.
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
	// Spec intake. Spec is the spec file's project-relative path; SpecRole is
	// "intake" (reads the spec and plans parts) or "part" (builds one part of the plan).
	Spec, SpecRole, SpecPart, SpecIntake string
	SpecSrc                              *specSource // the newest outline recorded by an intake
	SpecPlan                             spec.Plan   // the intake's merged plan
	// The design recorded on an intake, the files the engine wrote when it
	// finished, and the seq of the newest spec or spec_design event (the "one yes" must
	// come after it).
	SpecDesign  *SpecDesign
	SpecFiles   *SpecFiles
	ReviewAsked *ReviewAsk   // READY FOR REVIEW was shown
	Accepted    *Acceptance  // the owner accepted the review
	IntakeFiles []IntakeFile // the Lead's JSON files SHIP recorded from
	SpecSetup   *SpecSetup   // what the yes also approves (event spec_setup)
	SpecReady   *SpecReady   // what was done of it (event spec_ready)
	SpecEditSeq int
	SpecFresh   bool            // an intake whose plan doesn't carry earlier parts over
	Run         string          // the run an intake or part belongs to (event spec_run)
	Issued      map[string]bool // 0.3.6 conductor events: packet ids Next handed out
	// Handed: when Next handed a packet out, since it last asked the owner.
	Handed       map[string][]time.Time
	LastStep     *ConductStep
	ChangedTree  map[string]bool // runs (by evidence ID) that changed the files they ran on
	AskedNewConv bool            // a conduct_step asked for a new conversation
	SetupRuns    []SetupRun
	PartSummary  string
	BranchCommit *BranchCommit
	PartBuilder  *PartBuilder           // who builds this part (event part_builder)
	Takeovers    []Takeover             // checkout edits to in-flight tasks' files (event lead_takeover)
	FixGrants    []FixGrant             // the owner's "fix it" after the fix steps ran out (event fix_grant)
	RunAssets    []string               // the approved plan's asset folders, linked into this run's worktrees (event run_assets)
	RunChecks    []spec.DoneCheck       // the approved plan's done checks, gating this part (event run_checks)
	Reinvoked    map[string][]time.Time // packet -> when ship_next started its Builder again (event builder_reinvoke)
	Quota        []QuotaReading         // the owner's readings of the App's quota indicator (event quota_reading)
	Did          int                    // tasks the Lead built itself (conduct_step "did")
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
	// Reason is "after_ask" for checkout edits between a failed part finish and a
	// passing one with no Builder fix applied in between; empty for wave takeovers.
	Reason string `json:"reason,omitempty"`
	// Words is the owner's own text for reason "owner_solo".
	Words string `json:"words,omitempty"`
}

// ConductStep is the event conduct_step.
type ConductStep struct {
	Step    int      `json:"step"`
	Action  string   `json:"action"`
	Packets []string `json:"packets,omitempty"`
	Task    string   `json:"task,omitempty"`
	// NewConv: the owner was asked to open a new conversation for the new agents.
	NewConv bool `json:"new_conversation,omitempty"`
}

// SetupRun is the event setup_run (Task is empty for a part's setup).
type SetupRun struct {
	Part    string `json:"part"`
	Task    string `json:"task,omitempty"`
	Kind    string `json:"kind,omitempty"` // "run" for a task's run commands; else setup or pre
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
	// None closes a part that has nothing to commit; Left names files that differ
	// from the branch but belong to no task of the part, so they were not committed; Extra
	// names files the part changed outside its tasks' writes, which were committed; Rebuilt is the lost commit this one replaces after a crash.
	None    bool     `json:"none,omitempty"`
	Left    []string `json:"left,omitempty"`
	Extra   []string `json:"extra,omitempty"`
	Rebuilt string   `json:"rebuilt,omitempty"`
}

func (s *State) setupDone(part, task string, index int) bool {
	return slices.ContainsFunc(s.SetupRuns, func(r SetupRun) bool {
		return r.OK && r.Kind == "" && r.Part == part && r.Task == task && r.Index == index
	})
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
	// The map source and files suggested at start, and the skills the briefing
	// named. Shown by ship stats; never a gate.
	MapSource string   `json:"map_source,omitempty"`
	Map       []string `json:"map,omitempty"`
	Skills    []string `json:"skills,omitempty"`
	// Set on spec items only.
	Spec       string `json:"spec,omitempty"`
	SpecRole   string `json:"spec_role,omitempty"`
	SpecPart   string `json:"part,omitempty"`
	SpecIntake string `json:"spec_intake,omitempty"`
	SpecFresh  bool   `json:"spec_fresh,omitempty"` // 0.3.5: earlier parts don't carry over
}

// Project folds events into State.
func Project(evs []record.Event) *State {
	s := &State{CriterionSeq: map[string]int{}, Open: map[string]OpenRun{}, RunSeq: map[string]int{}, Status: StActive, Dismissed: map[string]*Note{}, Issued: map[string]bool{}, Handed: map[string][]time.Time{}}
	for _, e := range evs {
		s.fold(e)
	}
	return s
}

// folds is what each kind of event does to the state. A kind that is not here only counts
// as an event. Each function stands in the *_state.go file of its feature.
var folds = map[string]func(*State, record.Event){
	// The item itself (item_state.go).
	"item_started":     foldItemStarted,
	"item_rebased":     foldItemRebased,
	"lease_acquired":   func(s *State, e record.Event) { s.LeaseSession = e.Session },
	"charter_approved": foldCharterApproved,
	"mode":             foldMode,
	"risk_raised":      foldRisk,
	"risk_lowered":     foldRisk,
	"criteria":         foldCriteria,
	"plan":             foldPlan,
	"step":             foldStep,
	"decision":         foldNote,
	"lesson":           foldNote,
	"dead_end":         foldNote,
	"note":             foldNote,
	"blocker":          foldBlocker,
	"unblocked":        foldUnblocked,
	"waiver":           func(s *State, e record.Event) { s.Waivers = append(s.Waivers, noteOf(e)) },
	"budget_hit":       func(s *State, e record.Event) { s.BudgetHits = append(s.BudgetHits, noteOf(e)) },
	"quota_reading":    foldQuotaReading,
	"run_started":      foldRunStarted,
	"run_finished":     foldRunFinished,
	"base_run":         foldBaseRun,
	"finish_attempt":   foldFinishAttempt,
	"reconciled":       foldReconciled,
	"disclosures":      foldDisclosures,
	"status":           foldStatus,

	// Design and review (review_state.go).
	"design":                foldDesign,
	"design_approved":       foldDesignApproved,
	"review_requested":      foldReviewRequested,
	"review_carried":        foldReviewCarried,
	"review_packet_fetched": foldReviewFetched,
	"review_search":         foldReviewSearch,
	"review_submitted":      foldReviewSubmitted,
	"review_rejected":       func(s *State, e record.Event) { s.Rejected = append(s.Rejected, noteOf(e)) },
	"finding_resolved":      func(s *State, e record.Event) { s.Resolutions = append(s.Resolutions, noteOf(e)) },
	"finding_dismissed":     foldFindingDismissed,
	"review_asked":          foldReviewAsked,
	"review_accepted":       foldReviewAccepted,

	// Spec intake (spec_state.go).
	"spec_run":             foldSpecRun,
	"spec_source":          foldSpecSource,
	"spec":                 foldSpec,
	"spec_design":          foldSpecDesign,
	"spec_setup":           foldSpecSetup,
	"spec_ready":           foldSpecReady,
	"spec_files":           foldSpecFiles,
	"intake_file":          foldIntakeFile,
	"intake_files_removed": foldIntakeFilesRemoved,

	// Parts of a spec and the conductor (part_state.go).
	"conduct_step":     foldConductStep,
	"part_builder":     foldPartBuilder,
	"builder_reinvoke": foldBuilderReinvoke,
	"lead_takeover":    foldLeadTakeover,
	"fix_grant":        foldFixGrant,
	"run_assets":       foldRunAssets,
	"run_checks":       foldRunChecks,
	"setup_run":        foldSetupRun,
	"part_summary":     foldPartSummary,
	"branch_commit":    foldBranchCommit,

	// The crew and its git effects (crew_state.go).
	"wave_started":        foldWaveStarted,
	"task_packet":         foldTaskPacket,
	"task_superseded":     foldTaskSuperseded,
	"task_claimed":        foldTaskClaimed,
	"task_write":          foldTaskWrite,
	"task_run":            foldTaskRun,
	"task_reported":       foldTaskReported,
	"task_report_failed":  foldTaskReportFailed,
	"task_rejected":       foldTaskRejected,
	"work_saved":          foldWorkSaved,
	"wave_integrated":     foldWaveIntegrated,
	"integration_applied": foldIntegrationApplied,
	"integration_held":    foldIntegrationApplied,
	"crew_solo":           foldCrewSolo,
	"crew_grant":          foldCrewGrant,
	"crew_poll":           func(s *State, _ record.Event) { s.crew() },
	"effect_intent":       foldEffect,
	"effect_done":         foldEffect,
}

// fold applies one event.
func (s *State) fold(e record.Event) {
	s.Events++
	s.LastSeq = e.Seq
	// A finished item that ship_next opens again, only to give the final report,
	// has not gone on: its time is what stats, diagnose and the item list go by.
	if !(Terminal(s.Status) && (e.Kind == "lease_acquired" || e.Kind == "conduct_step")) {
		s.Updated = e.TS
	}
	if s.Status == StReadyForReview && reopensReview(e) {
		s.Status = StActive
	}
	switch e.Kind {
	case "criteria", "plan", "step", "design":
		s.ScopeSeq = e.Seq
		s.DesignApproved = nil
	}
	if f := folds[e.Kind]; f != nil {
		f(s, e)
	}
}

// reopensReview: a pending review covers exactly the facts evaluated by its finish attempt.
// Any event that could change them returns the item to active.
func reopensReview(e record.Event) bool {
	switch e.Kind {
	case "criteria", "plan", "step", "design", "mode", "risk_raised", "risk_lowered", "waiver", "charter_approved", "finish_attempt":
		return true
	case "run_started", "run_finished":
		return !lookedAround(e)
	}
	return false
}

// decoded is e's payload as a T, and whether it could be read as one.
func decoded[T any](e record.Event) (T, bool) {
	var p T
	err := e.Decode(&p)
	return p, err == nil
}

// noteOf is the note an event carries, under the event's own kind.
func noteOf(e record.Event) Note {
	p, _ := decoded[struct {
		Text   string `json:"text"`
		Source string `json:"source"`
		Ref    string `json:"ref"`
	}](e)
	return Note{Snapshot: e.Snapshot, Seq: e.Seq, TS: e.TS, Actor: e.Actor, Kind: e.Kind, Text: p.Text, Source: p.Source, Ref: p.Ref}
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
// edits; it lapses when the criterion is redefined, and it alone may come from the
// owner's chat reply. A secrets waiver covers only the
// snapshot it was granted on. Waivers recorded before M1 hardening follow the same rules.
func (s *State) Waived(target, snapshot string) *Note {
	for i := len(s.Waivers) - 1; i >= 0; i-- {
		w := &s.Waivers[i]
		inChat := w.Source == "user_chat" && strings.HasPrefix(target, "red:")
		if w.Ref != target || w.Actor != "user" && !inChat {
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
