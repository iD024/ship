package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/iD024/ship/internal/ids"
	"github.com/iD024/ship/internal/worktree"
)

// Every git operation behind a crew is an effect. An effect_intent event is
// appended before it runs and an effect_done event after, so a Lead that dies in
// between leaves an intent the next session inspects (did the ref, worktree or commit
// appear?) before anything is retried.

// Effect is one recorded git operation.
type Effect struct {
	ID     string            `json:"id"`
	Op     string            `json:"op"` // base | add | commit | merge | apply | remove
	Args   map[string]string `json:"args,omitempty"`
	Result map[string]string `json:"result,omitempty"`
	Error  string            `json:"error,omitempty"`
	Done   bool              `json:"-"`
	Seq    int               `json:"-"`
}

// PendingEffects are intents without a done event, oldest first.
func (s *State) PendingEffects() []Effect {
	var out []Effect
	for _, id := range s.EffectOrder {
		if ef := s.Effects[id]; ef != nil && !ef.Done {
			out = append(out, *ef)
		}
	}
	return out
}

// repo is the item's repository for crew git work.
func (h *handle) repo() worktree.Repo { return worktree.Repo{Root: h.st.Root} }

// Crew paths and names for an item.
//
// Worktrees live in the SHIP store (<home>/wt/<project>/<item>/<task>), outside
// the repository, so no test runner or linter in the checkout can see them. Worktrees an
// older run made under <repo>/.ship/wt are still found, used and removed.
func legacyWtDir(root, item string) string { return filepath.Join(root, ".ship", "wt", item) }

func (e *Engine) wtDir(pid, item string) string { return filepath.Join(e.Home, "wt", pid, item) }

func (e *Engine) taskWorktree(pid, root, item, task string) string {
	if old := filepath.Join(legacyWtDir(root, item), task); dirExists(old) {
		return old // an in-flight crew from 0.3.8 keeps its worktree
	}
	return filepath.Join(e.wtDir(pid, item), task)
}

func (e *Engine) mergeWorktree(pid, root, item string) string {
	return e.taskWorktree(pid, root, item, "_merge")
}

func dirExists(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }

func (h *handle) taskPath(task string) string {
	return h.e.taskWorktree(h.pid, h.st.Root, h.st.Item, task)
}
func (h *handle) mergePath() string { return h.e.mergeWorktree(h.pid, h.st.Root, h.st.Item) }

// crewDirs are the folders that may hold an item's worktrees: the store first, then the
// legacy in-repo folder.
func (e *Engine) crewDirs(pid, root, item string) []string {
	return []string{e.wtDir(pid, item), legacyWtDir(root, item)}
}

// pruneWtDirs removes the item's now-empty worktree folders (and the empty parents).
func (e *Engine) pruneWtDirs(pid, root, item string) {
	_ = os.Remove(e.wtDir(pid, item))
	_ = os.Remove(filepath.Join(e.Home, "wt", pid))
	_ = os.Remove(legacyWtDir(root, item))
	_ = os.Remove(filepath.Join(root, ".ship", "wt"))
}
func taskBranch(item, task string) string  { return "ship/" + item + "/" + task }
func integrationBranch(item string) string { return "ship/" + item + "/integration" }
func baseRef(item string) string           { return "refs/ship/" + item + "/base" }

// effect records an intent, runs fn and records its outcome. An error from fn is
// recorded as the effect's error and returned.
func (h *handle) effect(op string, args map[string]string, fn func() (map[string]string, error)) (map[string]string, error) {
	id := ids.New("ef")
	if err := h.append("effect_intent", "", Effect{ID: id, Op: op, Args: args}); err != nil {
		return nil, err
	}
	res, err := fn()
	done := Effect{ID: id, Op: op, Result: res}
	if err != nil {
		done.Error = err.Error()
	}
	if aerr := h.append("effect_done", "", done); aerr != nil {
		return res, fmt.Errorf("%s ran but its outcome wasn't recorded (%v); the next call inspects it", op, aerr)
	}
	return res, err
}

// inspectEffect decides what an unfinished effect left behind. done reports that the
// operation took effect (result says what it produced); otherwise it is safe to retry.
func (h *handle) inspectEffect(ctx context.Context, ef Effect) (done bool, result map[string]string, err error) {
	r := h.repo()
	a := ef.Args
	switch ef.Op {
	case "base":
		c, err := r.RefCommit(ctx, a["ref"])
		return c != "", map[string]string{"commit": c}, err
	case "add":
		ok, err := r.WorktreeExists(ctx, a["path"])
		return ok, nil, err
	case "commit", "merge":
		// The branch moved past where the operation started: it happened.
		c, err := r.RefCommit(ctx, a["branch"])
		if err != nil {
			return false, nil, err
		}
		if c != "" && c != a["from"] {
			return true, map[string]string{"commit": c}, nil
		}
		if ef.Op == "merge" && a["path"] != "" {
			// A merge interrupted mid-way may have left MERGE_HEAD; put the worktree back.
			if ok, _ := r.WorktreeExists(ctx, a["path"]); ok && a["from"] != "" {
				_ = r.ResetTo(ctx, a["path"], a["from"])
			}
		}
		return false, nil, nil
	case "owner_commit":
		// HEAD moved past where the commit started: it happened.
		c, err := r.RefCommit(ctx, "HEAD")
		if err != nil {
			return false, nil, err
		}
		return c != "" && c != a["from"], map[string]string{"commit": c}, nil
	case "setup", "branch_commit":
		return false, nil, nil // safe to run again: setup is skipped once green, the commit is found by its trailers
	case "remove":
		ok, err := r.WorktreeExists(ctx, a["path"])
		return !ok, nil, err
	case "apply":
		// Whether a patch reached the working tree can't be told from git refs: an
		// unchanged checkout means it didn't; a patch whose reverse applies means it did.
		snap, err := h.snapshot(ctx)
		if err != nil {
			return false, nil, err
		}
		if snap.ID == a["before_snapshot"] {
			return false, nil, nil
		}
		patch, err := os.ReadFile(a["patch"])
		if err != nil {
			return false, nil, err
		}
		return r.ReverseApplies(ctx, patch), nil, nil
	}
	return false, nil, fmt.Errorf("unknown effect %q", ef.Op)
}

// recoverEffects closes every pending effect: one that took effect is recorded as
// done with what it produced; one that didn't is recorded as not applied, so the
// operation that needs it runs again.
func (h *handle) recoverEffects(ctx context.Context) ([]string, error) {
	var notes []string
	for _, ef := range h.st.PendingEffects() {
		done, res, err := h.inspectEffect(ctx, ef)
		if err != nil {
			var ur *worktree.UnreadableRef
			if ef.Op == "owner_commit" || !errors.As(err, &ur) {
				return notes, fmt.Errorf("inspecting an interrupted %s: %w", ef.Op, err)
			}
			done = false // a crash took what it wrote: it runs again
		}
		out := Effect{ID: ef.ID, Op: ef.Op, Result: res}
		if done {
			if out.Result == nil {
				out.Result = map[string]string{}
			}
			out.Result["recovered"] = "true"
			notes = append(notes, "An interrupted "+ef.Op+" had completed; SHIP recorded it.")
		} else {
			out.Error = "interrupted before it took effect; it runs again"
			notes = append(notes, "An interrupted "+ef.Op+" hadn't taken effect; it runs again.")
		}
		if err := h.append("effect_done", "", out); err != nil {
			return notes, err
		}
	}
	return notes, nil
}
