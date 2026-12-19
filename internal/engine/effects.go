package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/iD024/ship/internal/ids"
	"github.com/iD024/ship/internal/worktree"
)

// M3: every git operation behind a crew is an effect. An effect_intent event is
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

func (s *State) foldEffect(kind string, seq int, ef Effect) {
	if s.Effects == nil {
		s.Effects = map[string]*Effect{}
	}
	switch kind {
	case "effect_intent":
		ef.Seq = seq
		s.Effects[ef.ID] = &ef
		s.EffectOrder = append(s.EffectOrder, ef.ID)
	case "effect_done":
		if cur := s.Effects[ef.ID]; cur != nil {
			cur.Done, cur.Result, cur.Error = true, ef.Result, ef.Error
		}
	}
}

// repo is the item's repository for crew git work.
func (h *handle) repo() worktree.Repo { return worktree.Repo{Root: h.st.Root} }

// Crew paths and names for an item.
func taskWorktree(root, item, task string) string {
	return filepath.Join(root, ".ship", "wt", item, task)
}
func mergeWorktree(root, item string) string {
	return filepath.Join(root, ".ship", "wt", item, "_merge")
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
		return res, fmt.Errorf("%s ran but its outcome wasn't recorded (%v); the next ship_wave inspects it", op, aerr)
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
			return notes, fmt.Errorf("inspecting an interrupted %s: %w", ef.Op, err)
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
