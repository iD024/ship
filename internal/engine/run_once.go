package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/evidence"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/ids"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/runner"
	"github.com/iD024/ship/internal/secrets"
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

// output is what run r printed, or "" when that isn't stored any more.
func (e *Engine) output(pid string, r evidence.Record) string {
	if r.OutputBlob == "" || filepath.Base(r.OutputBlob) != r.OutputBlob {
		return ""
	}
	b, _ := os.ReadFile(filepath.Join(e.projectDir(pid), "blobs", r.OutputBlob))
	return string(b)
}

// tailOfRun is the end of a run's stored output, as execute returns it.
func (h *handle) tailOfRun(r evidence.Record) string {
	return tailOf(h.e.output(h.pid, r), 4096)
}

// runCriterionIn runs criterion c's check in the tree at root under the charter's budgets and
// returns its evidence record, unsigned by any event, and the redacted output tail;
// timeoutS > 0 replaces the default timeout.
func runCriterionIn(ctx context.Context, e *Engine, charter policy.Charter, pid, root, item string, c Criterion, purpose string, timeoutS int) (evidence.Record, string, error) {
	dir, rel, err := within(root, c.Cwd)
	if err != nil {
		return evidence.Record{}, "", err
	}
	tmp := e.tmpDir()
	if err := fsx.MkdirPrivate(tmp); err != nil {
		return evidence.Record{}, "", err
	}
	before, err := snapshot.Compute(ctx, root, charter.ExtraInputs, charter.Scratch, tmp)
	if err != nil {
		return evidence.Record{}, "", err
	}
	bud := charter.Budgets
	if bud.DefaultTimeoutS == 0 {
		bud = policy.DefaultBudgets
	}
	raw := filepath.Join(tmp, ids.New("run")+".log")
	defer os.Remove(raw)
	timeout := min(bud.DefaultTimeoutS, bud.MaxTimeoutS)
	if timeoutS > 0 {
		timeout = min(timeoutS, bud.MaxTimeoutS)
	}
	res := runner.Run(ctx, runner.Spec{Command: c.Check, Dir: dir, OutputPath: raw, Timeout: time.Duration(timeout) * time.Second,
		Idle: time.Duration(bud.IdleTimeoutS) * time.Second, MaxOutput: int64(max(bud.MaxOutputMB, 1)) << 20})
	data, _ := os.ReadFile(raw)
	text := secrets.Redact(string(data))
	tests := evidence.ParseTests(c.Check, text, res.Exit)
	verdict := evidence.Classify(string(res.Outcome), res.Exit, tests)
	// The output is kept like any run's: finish checks the cited output's digest.
	sum := sha256.Sum256([]byte(text))
	blob := hex.EncodeToString(sum[:])
	blobDir := filepath.Join(e.projectDir(pid), "blobs")
	if err := fsx.MkdirPrivate(blobDir); err != nil {
		return evidence.Record{}, "", err
	}
	if err := fsx.WriteFileAtomic(filepath.Join(blobDir, blob), []byte(text), 0o600); err != nil {
		verdict, blob = evidence.Error, ""
	}
	tail := tailOf(text, 4096)
	env := snapshot.EnvFor(c.Check, dir, os.Environ(), charter.EnvKeys)
	rec := evidence.Record{Schema: evidence.Schema, ID: ids.New("ev"), Item: item, Command: c.Check, CommandKey: evidence.CommandKey(c.Check, rel), Cwd: rel,
		Snapshot: before.ID, Tree: before.Tree, Env: env.ID, Purpose: purpose, Criterion: c.ID, Exit: res.Exit, Verdict: verdict, Tests: tests,
		Started: e.Now().UTC().Add(-res.Duration), DurationMs: res.Duration.Milliseconds(), OutputBlob: blob, OutputBytes: res.OutputBytes, Survivors: res.Survivors, Source: "engine"}
	rec.Signature = evidence.Signature(verdict, tests, tail)
	return rec, tail, nil
}
