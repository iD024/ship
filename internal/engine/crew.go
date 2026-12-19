package engine

import (
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/record"
)

// M3: the crew's state, projected from wave, packet and Builder events like the rest of
// State. Builders append side events (claims, writes, runs, reports) without the lease;
// the Lead appends everything else.

// TaskAttempt is one Builder attempt at a task: one task packet.
type TaskAttempt struct {
	Packet   string    `json:"packet"`
	Task     string    `json:"task"`
	Attempt  int       `json:"attempt"`
	Wave     int       `json:"wave"`
	From     string    `json:"from"` // the commit the worktree started from
	Worktree string    `json:"worktree"`
	Branch   string    `json:"branch"`
	Deadline time.Time `json:"deadline"`
	Reason   string    `json:"reason,omitempty"` // "", retry, no_tools, conflict, fix, escalate
	Agent    string    `json:"agent,omitempty"`  // the subagent the attempt was issued to (spec parts); "" = ship-builder
	Digest   string    `json:"digest"`

	Seq          int               `json:"-"`
	Created      time.Time         `json:"-"`
	ClaimSession string            `json:"-"`
	Claimed      time.Time         `json:"-"`
	LastSide     time.Time         `json:"-"`
	Writes       int               `json:"-"`
	Runs         []evidence.Record `json:"-"`
	Report       *TaskReport       `json:"-"`
	Rejections   []string          `json:"-"`
	Superseded   string            `json:"-"` // why, when a later attempt or the Lead replaced it
}

// TaskReport is a Builder's accepted report.
type TaskReport struct {
	Packet  string   `json:"packet"`
	Summary string   `json:"summary"`
	Skipped string   `json:"skipped,omitempty"`
	Risks   string   `json:"risks,omitempty"`
	Commit  string   `json:"commit"`
	Files   []string `json:"files,omitempty"`

	Seq int       `json:"-"`
	TS  time.Time `json:"-"`
}

// WaveState is one wave of the crew.
type WaveState struct {
	N     int        `json:"wave"`
	Base  string     `json:"base"` // commit every task worktree of this wave starts from
	Tasks []string   `json:"tasks"`
	Plan  [][]string `json:"plan,omitempty"` // wave 1 only: the layout every wave follows
	// Checkout is the owner's checkout tree when the wave started.
	Checkout string    `json:"checkout,omitempty"`
	Started  time.Time `json:"-"`
	Seq      int       `json:"-"`

	Integrated *Integration `json:"-"`
}

// Integration is the outcome of merging a wave.
type Integration struct {
	Wave     int       `json:"wave"`
	Commit   string    `json:"commit,omitempty"`
	Merged   []string  `json:"merged,omitempty"`
	Conflict []string  `json:"conflict,omitempty"` // paths, when the merge was aborted
	Failed   []string  `json:"failed,omitempty"`   // criteria whose checks failed on the merged code
	Checks   []string  `json:"checks,omitempty"`   // one line per criterion check run there
	Seq      int       `json:"-"`
	TS       time.Time `json:"-"`
}

// ApplyResult records whether the crew's work reached the owner's checkout.
type ApplyResult struct {
	Applied  bool     `json:"applied"`
	Commit   string   `json:"commit"`             // the integration commit
	Files    []string `json:"files,omitempty"`    // paths the crew changed
	Overlap  []string `json:"overlap,omitempty"`  // checkout edits that collide, when held
	Branch   string   `json:"branch,omitempty"`   // where the work waits, when held
	Reason   string   `json:"reason,omitempty"`   // why it was held
	Snapshot string   `json:"snapshot,omitempty"` // the checkout's snapshot after applying
	Seq      int      `json:"-"`
}

// Crew is the state of an item's crew, nil when it never started one.
type Crew struct {
	Base     string // the base commit of wave 1
	Waves    []*WaveState
	Attempts []*TaskAttempt
	Apply    *ApplyResult
	Solo     string         // why the Lead turned the plan into solo steps, if it did
	Polls    int            // ship_wave calls that found a wave still running
	Grants   map[string]int // task -> extra attempts the owner granted (ship decide retry-task)
}

func (c *Crew) attempt(packet string) *TaskAttempt {
	for _, a := range c.Attempts {
		if a.Packet == packet {
			return a
		}
	}
	return nil
}

// Current returns the task's live attempt: its latest one that nothing superseded.
func (c *Crew) Current(task string) *TaskAttempt {
	for i := len(c.Attempts) - 1; i >= 0; i-- {
		if a := c.Attempts[i]; a.Task == task {
			if a.Superseded != "" {
				return nil
			}
			return a
		}
	}
	return nil
}

// Latest returns the task's latest attempt, superseded or not.
func (c *Crew) Latest(task string) *TaskAttempt {
	for i := len(c.Attempts) - 1; i >= 0; i-- {
		if c.Attempts[i].Task == task {
			return c.Attempts[i]
		}
	}
	return nil
}

// AttemptsOf counts the task's attempts by reason.
func (c *Crew) AttemptsOf(task string) (all, retries int) {
	for _, a := range c.Attempts {
		if a.Task == task {
			all++
			if a.Reason == "retry" || a.Reason == "fix" || a.Reason == "conflict" {
				retries++
			}
		}
	}
	return all, retries
}

// Wave returns wave n (1-based), or nil.
func (c *Crew) Wave(n int) *WaveState {
	if n < 1 || n > len(c.Waves) {
		return nil
	}
	return c.Waves[n-1]
}

// Head is the commit the next wave starts from: the last integration, else the base.
func (c *Crew) Head() string {
	for i := len(c.Waves) - 1; i >= 0; i-- {
		if in := c.Waves[i].Integrated; in != nil && in.Commit != "" && len(in.Conflict) == 0 {
			return in.Commit
		}
	}
	return c.Base
}

// foldCrew applies one crew event to the state.
func (s *State) foldCrew(e record.Event) {
	kind, seq, ts, decode := e.Kind, e.Seq, e.TS, e.Decode
	if s.Crew == nil {
		s.Crew = &Crew{}
	}
	c := s.Crew
	side := func(packet string) *TaskAttempt {
		a := c.attempt(packet)
		if a != nil {
			a.LastSide = ts
		}
		return a
	}
	switch kind {
	case "wave_started":
		var w WaveState
		_ = decode(&w)
		w.Seq, w.Started = seq, ts
		if len(c.Waves) == 0 {
			c.Base = w.Base
		}
		c.Waves = append(c.Waves, &w)
	case "task_packet":
		var a TaskAttempt
		_ = decode(&a)
		a.Seq, a.Created = seq, ts
		for _, o := range c.Attempts {
			if o.Task == a.Task && o.Superseded == "" {
				o.Superseded = "attempt " + itoaInt(a.Attempt) + " replaced it"
			}
		}
		c.Attempts = append(c.Attempts, &a)
	case "task_superseded":
		var p struct{ Packet, Reason string }
		_ = decode(&p)
		if a := c.attempt(p.Packet); a != nil && a.Superseded == "" {
			a.Superseded = p.Reason
		}
	case "task_claimed":
		var p struct {
			Packet string `json:"packet"`
		}
		_ = decode(&p)
		if a := side(p.Packet); a != nil && a.ClaimSession == "" {
			a.Claimed, a.ClaimSession = ts, e.Session
		}
	case "task_write":
		var p struct {
			Packet string `json:"packet"`
		}
		_ = decode(&p)
		if a := side(p.Packet); a != nil {
			a.Writes++
		}
	case "task_run":
		var p struct {
			Packet   string          `json:"packet"`
			Evidence evidence.Record `json:"evidence"`
		}
		_ = decode(&p)
		if a := side(p.Packet); a != nil {
			a.Runs = append(a.Runs, p.Evidence)
			// A Builder's RED is the criterion's historical RED (it failed before the
			// fix, whichever worktree it ran in). Its GREEN never proves your checkout.
			if evidence.IsValidRed(p.Evidence) {
				s.Runs = append(s.Runs, p.Evidence)
				s.RunSeq[p.Evidence.ID] = seq
			}
		}
	case "task_reported":
		var r TaskReport
		_ = decode(&r)
		r.Seq, r.TS = seq, ts
		if a := side(r.Packet); a != nil {
			a.Report = &r
		}
	case "task_rejected":
		var p struct{ Packet, Text string }
		_ = decode(&p)
		if a := side(p.Packet); a != nil {
			a.Rejections = append(a.Rejections, p.Text)
		}
	case "wave_integrated":
		var in Integration
		_ = decode(&in)
		in.Seq, in.TS = seq, ts
		if w := c.Wave(in.Wave); w != nil {
			w.Integrated = &in
		}
	case "integration_applied", "integration_held":
		var r ApplyResult
		_ = decode(&r)
		r.Seq = seq
		r.Applied = kind == "integration_applied"
		c.Apply = &r
	case "crew_solo":
		var p struct{ Reason string }
		_ = decode(&p)
		c.Solo = p.Reason
		for _, a := range c.Attempts {
			if a.Superseded == "" && a.Report == nil {
				a.Superseded = "the Lead went solo"
			}
		}
	case "crew_poll":
		c.Polls++
	case "crew_grant":
		var p struct{ Task string }
		_ = decode(&p)
		if c.Grants == nil {
			c.Grants = map[string]int{}
		}
		c.Grants[p.Task]++
	}
}

func itoaInt(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

// crewKinds are the events foldCrew handles.
var crewKinds = map[string]bool{
	"wave_started": true, "task_packet": true, "task_superseded": true, "task_claimed": true, "task_write": true,
	"task_run": true, "task_reported": true, "task_rejected": true, "wave_integrated": true,
	"integration_applied": true, "integration_held": true, "crew_solo": true, "crew_poll": true, "crew_grant": true,
}
