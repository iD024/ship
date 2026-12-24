package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/ids"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/snapshot"
)

// A check runs once per command and version of the files. Its result is recorded for
// every criterion that has the same check, and stands until a file, the charter's extra
// inputs or the environment change. A run that failed is only ever reused as another
// criterion's RED, and a run that changed the files is not reused at all.

// proofRuns are the purposes of the runs SHIP makes to prove something. A command somebody
// tried out is not reused: what it depends on outside the files may be gone.
var proofRuns = []string{"green", "done"}

// reusable is the recorded run that answers key on snapshot snap in environment env: the
// newest one, if it is a proof run that passed or, with red, an intentional failing run.
func reusable(runs []evidence.Record, changed map[string]bool, key, snap, env string, red bool) *evidence.Record {
	for i := len(runs) - 1; i >= 0; i-- {
		r := &runs[i]
		if r.CommandKey != key || r.Derived != "" || r.Purpose == "setup" || !evidence.IsCurrent(*r, snap, env) {
			continue
		}
		if !changed[r.ID] && (red && evidence.IsValidRed(*r) || !red && slices.Contains(proofRuns, r.Purpose) && evidence.IsPass(*r)) {
			return r
		}
		return nil
	}
	return nil
}

// resultFor is run r's result as criterion's own record.
func resultFor(r evidence.Record, criterion, purpose string) evidence.Record {
	if r.Reused == "" {
		r.Reused = r.ID
	}
	r.ID, r.Criterion, r.Purpose = ids.New("ev"), criterion, purpose
	return r
}

// ran is how many commands were really run: a result recorded for one more criterion costs
// nothing.
func (s *State) ran() int { return countRan(s.Runs) }

// allRan lists every command run for the item: the gate's and, beside them, the Builders' own.
// An accepted RED of a Builder is among both.
func (s *State) allRan() []evidence.Record {
	var out []evidence.Record
	seen := map[string]bool{}
	add := func(runs []evidence.Record) {
		for _, r := range runs {
			if r.Reused == "" && !seen[r.ID] {
				seen[r.ID] = true
				out = append(out, r)
			}
		}
	}
	add(s.Runs)
	if s.Crew != nil {
		for _, a := range s.Crew.Attempts {
			add(a.Runs)
		}
	}
	return out
}

func countRan(runs []evidence.Record) int {
	n := 0
	for _, r := range runs {
		if r.Reused == "" {
			n++
		}
	}
	return n
}

// passedNow is the pass of command key that stands on snapshot snap, or nil.
func (h *handle) passedNow(c Criterion, dir, key, snap string) *evidence.Record {
	env := snapshot.EnvFor(c.Check, dir, os.Environ(), h.charter.EnvKeys).ID
	return reusable(h.st.Runs, h.st.ChangedTree, key, snap, env, false)
}

// checkOnce is execute for a criterion's check in the checkout, but a command that already
// ran on these files isn't run again: its result is recorded for in.Criterion. ran holds the
// results of the caller's loop, so a check that several criteria share fails once.
func (h *handle) checkOnce(ctx context.Context, dir, rel string, in RunInput, crit *Criterion, ran map[string]*RunOutput, onStart func(string)) (*RunOutput, error) {
	snap, err := h.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	key, red := evidence.CommandKey(in.Command, rel), in.Purpose == "red"
	memo := strings.Join([]string{key, snap.ID, in.Purpose}, " ")
	out := ran[memo]
	if out == nil && !h.policyPending {
		env := snapshot.EnvFor(in.Command, dir, os.Environ(), h.charter.EnvKeys).ID
		if r := reusable(h.st.Runs, h.st.ChangedTree, key, snap.ID, env, red); r != nil {
			out = &RunOutput{Evidence: *r, Tail: h.tailOfRun(*r), Notes: []string{"It already ran on exactly these files (" + r.ID + "), so SHIP used that result."}, Next: NextAction(h.st, h.charter, snap.ID)}
		}
	}
	if out == nil {
		if out, err = h.execute(ctx, in.Command, dir, rel, in, crit, onStart); err == nil && ran != nil {
			ran[memo] = out
		}
		return out, err
	}
	if out.Refused != "" || out.Evidence.Criterion == in.Criterion {
		return out, nil
	}
	shared := *out
	shared.Evidence = resultFor(out.Evidence, in.Criterion, in.Purpose)
	return &shared, h.append("run_finished", snap.ID, map[string]any{"evidence": shared.Evidence})
}

// tailOfRun is the end of a run's stored output, as execute returns it.
func (h *handle) tailOfRun(r evidence.Record) string {
	b, err := os.ReadFile(filepath.Join(h.e.projectDir(h.pid), "blobs", filepath.Base(r.OutputBlob)))
	if err != nil {
		return ""
	}
	return tailOf(string(b), 4096)
}

// onceIn runs criteria in one worktree: a command that several of them share runs once for
// the same files. The zero value is ready to use.
type onceIn map[string]onceRun

type onceRun struct {
	rec  evidence.Record
	tail string
}

func (o onceIn) run(ctx context.Context, e *Engine, charter policy.Charter, pid, root, item string, c Criterion, purpose string) (evidence.Record, string, error) {
	key, err := worktreeKey(ctx, e, charter, root, c, purpose)
	if err != nil {
		return evidence.Record{}, "", err
	}
	if r, ok := o[key]; ok {
		return resultFor(r.rec, c.ID, purpose), r.tail, nil
	}
	rec, tail, err := runCriterionIn(ctx, e, charter, pid, root, item, c, purpose)
	if err == nil {
		o[key] = onceRun{rec, tail}
	}
	return rec, tail, err
}

// worktreeKey names a check on the files of the tree at root as they are now.
func worktreeKey(ctx context.Context, e *Engine, charter policy.Charter, root string, c Criterion, purpose string) (string, error) {
	_, rel, err := within(root, c.Cwd)
	if err != nil {
		return "", err
	}
	if err := fsx.MkdirPrivate(e.tmpDir()); err != nil {
		return "", err
	}
	snap, err := snapshot.Compute(ctx, root, charter.ExtraInputs, charter.Scratch, e.tmpDir())
	return strings.Join([]string{evidence.CommandKey(c.Check, rel), snap.ID, purpose}, " "), err
}
