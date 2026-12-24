package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// A Builder's report that failed inside SHIP or git, not on the Builder's work. The
// failure is an event of its own, so nothing waits for a Builder that is done, and SHIP can
// hand the same files in again once the cause is gone.

// FailedHandIn is the event task_report_failed.
type FailedHandIn struct {
	Packet  string `json:"packet"`
	Error   string `json:"error"`
	Summary string `json:"summary,omitempty"`
	Skipped string `json:"skipped,omitempty"`
	Risks   string `json:"risks,omitempty"`

	TS time.Time `json:"-"`
}

// errRefused marks a report SHIP refused for what is in it: the Builder can put it right.
var errRefused = errors.New("report refused")

// handInFailed records that the report in failed with cause and says what the Builder does.
func (b *builderCtx) handInFailed(in BuilderReportInput, cause error) error {
	f := FailedHandIn{Packet: b.p.ID, Error: clip(strings.TrimSpace(cause.Error()), 1200), Summary: clip(strings.TrimSpace(in.Summary), 2000), Skipped: clip(strings.TrimSpace(in.Skipped), 1500), Risks: clip(strings.TrimSpace(in.Risks), 1500)}
	if err := b.appendIf("task_report_failed", f); err != nil {
		return errors.Join(cause, err)
	}
	return fmt.Errorf("SHIP couldn't take your report: %w\nThis is SHIP's problem, not your work: your files are kept as they are, and SHIP hands them in itself. Reply to the Lead with one line, \"%s: SHIP couldn't take my report\", and stop", cause, b.p.Task)
}

// handInAgain hands in attempt a's files once more, with the report its Builder gave.
func (h *handle) handInAgain(ctx context.Context, a *TaskAttempt) error {
	b, err := h.e.openTask(a.Packet)
	if err != nil {
		return err
	}
	if why := b.live(); why != "" {
		return errors.New(why)
	}
	in := BuilderReportInput{Packet: a.Packet, Summary: a.HandIn.Summary, Skipped: a.HandIn.Skipped, Risks: a.HandIn.Risks}
	_, err = b.handIn(ctx, in)
	return errors.Join(err, h.reload())
}

// failedHandIns are the open attempts whose Builder is done but whose report SHIP couldn't take.
func (c *Crew) failedHandIns() []*TaskAttempt {
	return slices.DeleteFunc(slices.Clone(c.Attempts), func(a *TaskAttempt) bool {
		return a.HandIn == nil || a.Wave == 0 || a.Report != nil || c.Current(a.Task) != a
	})
}

// repairHandIns hands every failed report in again, each once per call. It returns what the
// owner has to know about those that fail again, the attempts whose work was refused (their
// Builder is gone), and whether any went through.
func (h *handle) repairHandIns(ctx context.Context) (ask string, refused []*TaskAttempt, passed bool, err error) {
	var failed []*TaskAttempt
	for _, a := range h.st.Crew.failedHandIns() {
		switch err := h.handInAgain(ctx, a); {
		case ctx.Err() != nil:
			return "", nil, passed, ctx.Err()
		case err == nil:
			passed = true
		case errors.Is(err, errRefused):
			refused = append(refused, a)
		default:
			if n := h.st.Crew.attempt(a.Packet); n != nil && n.HandIn != nil {
				a = n
			}
			failed = append(failed, a)
		}
	}
	if len(failed) == 0 {
		return "", refused, passed, nil
	}
	var b strings.Builder
	for _, a := range failed {
		fmt.Fprintf(&b, "%s is built, but SHIP couldn't take its files: %s\nThey are safe in %s.\n", a.Task, a.HandIn.Error, a.Worktree)
	}
	fmt.Fprintf(&b, "This is not the Builder's fault, and another Builder would end the same way. Ask the owner: put right what the error names and say continue (ship_next hands the same files in again), or should you build the rest yourself, with these files in the checkout? For that %s, and call ship_next.", chatCall(h.st.Item, "go-solo"))
	return b.String(), refused, passed, nil
}
