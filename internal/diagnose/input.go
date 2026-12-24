// Package diagnose reads SHIP's debug records for the owner: it renders the
// merged timeline of a run and applies plain Go rules to it, each finding with what
// happened, the evidence lines, the likely cause, the code location and a next step.
// No model is called and nothing here reaches an agent.
//
// The engine assembles an Input from the trace (internal/trace) and, for records older
// than the trace, from the item event logs, calls.jsonl, servers.jsonl, hook-calls.jsonl
// and meter.jsonl, converted to the same line shape (Line.Synth marks those). Rules work
// on the Input alone, so each one is tested with a fixture.
package diagnose

import (
	"time"

	"github.com/iD024/ship/internal/trace"
)

// Input is everything one timeline or diagnosis looks at.
type Input struct {
	Now     time.Time
	Root    string // the repository
	Project string // its project id
	Scope   string // what was asked for, in words: "spec docs/spec.md (run it_…)", "item it_…", "last 2h"
	From    time.Time
	To      time.Time

	Items []Item // the items in scope, oldest first
	Lines []Line // every line in scope, oldest first

	// Packets are the task packets of the items in scope, by id.
	Packets map[string]Packet
	// Failures are the failed check runs of the items in scope, with output tails.
	Failures []Failure
	// History is every failed check run of the project in the last 14 days (rule 7).
	History []Failure

	// Done checks: what the approved plan proposed, what the charter has, and what
	// gated the run (0.3.7 run_checks).
	PlanDoneChecks    []string
	CharterDoneChecks []string
	RunDoneChecks     []string

	// 0.3.10 (input.go).
	Decisions  []Decision
	Unreadable []Unreadable
	Damage     []Damage
	Reports    []Report

	GuardInstalled bool // the repository has SHIP's workspace hooks (.agents/hooks.json)

	// Degraded: the scope has no trace lines, so everything came from older records.
	Degraded bool
	// HostNotes say what the host adapters found ("Antigravity CLI log: not found").
	HostNotes []string

	// GroupAlive reports whether a process group still has members (rule 3). nil means
	// unknown: treat as not alive.
	GroupAlive func(pgid int) bool `json:"-"`
	// Alive reports whether a process is still running. nil: unknown.
	Alive func(pid int) bool `json:"-"`
}

// Line is a trace line plus where it came from.
type Line struct {
	trace.Line
	// Synth is the older record the line was rebuilt from ("events", "calls", "servers",
	// "hook-calls", "meter", "host"); "" for a real trace line.
	Synth string `json:"synth,omitempty"`
	// Ref locates the line for evidence: "trace.jsonl:12", "it_…/events.jsonl#34".
	Ref string `json:"ref,omitempty"`
}

// Item is one item in scope.
type Item struct {
	ID      string
	Request string
	Mode    string
	Status  string
	Spec    string // spec path ("" when not a spec item)
	Role    string // intake | part | ""
	Part    string // P1, P2, … for a part
	Run     string // the spec run it belongs to
	Created time.Time
	Updated time.Time
	Open    bool // not terminal
	Crew    bool // the item ran Builders

	// 0.3.10, for a part.
	Finished  bool      // verified or checked
	Commits   bool      // its run commits each part
	Commit    string    // its commit on the run's branch
	Committed time.Time // when
	NoChange  bool      // recorded as having nothing to commit
	Builds    []Build   // who was given its tasks, in order
}

// Packet is one task packet handed to a Builder.
type Packet struct {
	ID      string
	Item    string
	Task    string
	Attempt int
	Reason  string // "", retry, no_tools, conflict, fix, escalate
	Fix     string // why this attempt exists (a fix packet's text)
	Writes  []string
	Created time.Time
	Claimed bool // a Builder fetched it (task_claimed)
	ByLead  bool // the Lead built it in the checkout: no Builder was given it
}

// Failure is one failed check run with the tail of its output.
type Failure struct {
	Item      string
	RunID     string
	Command   string
	Criterion string
	Purpose   string
	Verdict   string // fail, or why it proves nothing: error, timeout, …
	Exit      int
	TS        time.Time
	Tail      string // the last lines of the output, redacted
	Ref       string
}

// Finding is one diagnosis.
type Finding struct {
	Rule     int      `json:"rule"`
	Title    string   `json:"title"`
	What     string   `json:"what"`     // what happened, in plain sentences
	Evidence []string `json:"evidence"` // lines with times and ids
	Cause    string   `json:"cause"`    // the likely cause
	Code     string   `json:"code"`     // where in SHIP: file and function
	Next     string   `json:"next"`     // the next step for the owner
	Degraded bool     `json:"degraded,omitempty"`
}

// What the 0.3.10 rules read, beside the lines: the engine fills these from the item event
// logs, the logs' own bytes and git.

// Decision is something the owner decided for an item.
type Decision struct {
	TS   time.Time
	Item string
	Part string
	What string // the command: "waive red:AC2", "go-solo"; "" when a refused one wasn't recorded
	Why  string // the owner's words, or why SHIP refused
	Chat bool   // from a chat reply; else a command in the terminal
	// Proof says how far SHIP could check a chat acceptance ("checked against the conversation").
	Proof string
	// NoEffect: the command took the item over and recorded nothing.
	NoEffect bool
	Ref      string
}

// Build is one hand-out of a task of a part, or (Done) the Lead's report that it is built.
type Build struct {
	TS     time.Time
	Task   string
	By     string // lead | builders
	Packet string
	Done   bool
	Ref    string
}

// Unreadable is something of the run that git can't read any more.
type Unreadable struct {
	Item, Part string
	What       string // "the branch ship/spec", "P4's commit 38548082", "the files P12 started from"
	Err        string
}

// Damage is a stretch of NUL bytes in one of SHIP's logs: lines the machine never wrote to
// disk. Before and After are the times of the lines around it (After is zero when nothing
// was written to that log since).
type Damage struct {
	File          string
	Bytes         int
	Before, After time.Time
}

// Report is a ship_report of a subagent that didn't go through.
type Report struct {
	TS     time.Time
	Item   string
	Part   string
	Task   string // "" for a Reviewer's
	Packet string
	Role   string // builder | reviewer
	Err    string
	// Refused: SHIP found the work wanting and said what to fix. Otherwise the call failed
	// inside SHIP or git, or was made wrongly.
	Refused bool
	// Later is when the same packet's report went through after all.
	Later time.Time
	Ref   string
}
