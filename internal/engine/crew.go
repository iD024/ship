package engine

import (
	"time"

	"github.com/iD024/ship/internal/evidence"
)

// The crew's state, projected from wave, packet and Builder events like the rest of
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
	Deadline time.Time `json:"deadline"`         // set again when the Builder fetches the packet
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
	HandIn       *FailedHandIn     `json:"-"` // its report, when SHIP couldn't take it
	Superseded   string            `json:"-"` // why, when a later attempt or the Lead replaced it
	Made         string            `json:"-"` // the worktree's tree after its run commands last passed
	Saved        *SavedWork        `json:"-"` // 0.3.10: its files, when the worktree went before they were merged
}

// late reports whether the attempt ran out of time. The time runs from the moment its
// Builder fetched the packet; one that never did is ship_next's to start again. An attempt
// whose report SHIP couldn't take was in time.
func (a *TaskAttempt) late(now time.Time) bool {
	return !a.Claimed.IsZero() && a.HandIn == nil && now.After(a.Deadline)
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
	Plan  [][]string `json:"plan,omitempty"` // the crew's first wave only: the layout every wave follows
	// Fresh: the wave starts from the checkout, where the earlier waves already are.
	Fresh bool `json:"fresh,omitempty"`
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
	Base     string // the commit the waves since the last fresh start build on
	Waves    []*WaveState
	Attempts []*TaskAttempt
	Apply    *ApplyResult
	Solo     string         // why the Lead turned the plan into solo steps, if it did
	Keeps    bool           // going solo keeps the files of unfinished tasks
	Grants   map[string]int // task -> extra attempts the owner granted (ship decide retry-task)
	Granted  map[string]Grant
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

// Wave returns the wave numbered n in the part's layout, or nil when it wasn't started.
func (c *Crew) Wave(n int) *WaveState {
	for _, w := range c.Waves {
		if w.N == n {
			return w
		}
	}
	return nil
}

// Head is the commit the next wave starts from: the last integration, else the base.
func (c *Crew) Head() string {
	for i := len(c.Waves) - 1; i >= 0; i-- {
		if in := c.Waves[i].Integrated; in != nil && in.Commit != "" && len(in.Conflict) == 0 {
			return in.Commit
		}
		if c.Waves[i].Fresh {
			break
		}
	}
	return c.Base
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
