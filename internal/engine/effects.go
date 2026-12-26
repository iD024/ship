package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/iD024/ship/internal/ids"
	"github.com/iD024/ship/internal/record"
	"github.com/iD024/ship/internal/worktree"
)

// A commit SHIP makes, or a setup command it runs, is an effect. An effect_intent event is
// appended before it runs and an effect_done event after, so a Lead that dies in
// between leaves an intent the next session inspects (did the commit appear?) before anything is retried.

// Effect is one recorded git operation.
type Effect struct {
	ID     string            `json:"id"`
	Op     string            `json:"op"` // owner_commit | branch_commit | setup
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

// repo is the item's repository.
func (h *handle) repo() worktree.Repo { return worktree.Repo{Root: h.st.Root} }

// wtDir holds the item's worktrees while SHIP runs tests in them. It is outside the
// repository, so no test runner or linter in the checkout can see them.
func (e *Engine) wtDir(pid, item string) string { return filepath.Join(e.Home, "wt", pid, item) }

// pruneWtDirs removes the item's now-empty worktree folders (and the empty parents).
func (e *Engine) pruneWtDirs(pid, root, item string) {
	old := filepath.Join(root, ".ship", "wt") // up to 0.3.8
	for _, d := range []string{e.wtDir(pid, item), filepath.Join(e.Home, "wt", pid), filepath.Join(old, item), old} {
		_ = os.Remove(d)
	}
}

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
	if ef.Op != "owner_commit" {
		// Safe to run again: setup is skipped once green, a part's commit is found by its
		// trailers. Older versions had others, for their crew: takeCrew looks at the files.
		return false, nil, nil
	}
	// HEAD moved past where the commit started: it happened.
	c, err := h.repo().RefCommit(ctx, "HEAD")
	if err != nil {
		return false, nil, err
	}
	return c != "" && c != ef.Args["from"], map[string]string{"commit": c}, nil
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

func foldEffect(s *State, e record.Event) {
	ef, _ := decoded[Effect](e)
	if s.Effects == nil {
		s.Effects = map[string]*Effect{}
	}
	switch e.Kind {
	case "effect_intent":
		ef.Seq = e.Seq
		s.Effects[ef.ID] = &ef
		s.EffectOrder = append(s.EffectOrder, ef.ID)
	case "effect_done":
		if cur := s.Effects[ef.ID]; cur != nil {
			cur.Done, cur.Result, cur.Error = true, ef.Result, ef.Error
		}
	}
}
