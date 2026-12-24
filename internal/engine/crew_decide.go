package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iD024/ship/internal/worktree"
)

// The owner's crew decisions (ship decide ITEM retry-task|go-solo|apply-integration)
// and `ship clean ITEM`, which removes an item's worktrees, branches and base ref.

func crewDecision(action string) bool {
	return action == "retry-task" || action == "go-solo" || action == "apply-integration"
}

func (h *handle) crewDecide(ctx context.Context, action, target, reason string) (string, error) {
	if action == "go-solo" { // in every state, and safe to repeat
		why := "the owner stopped the crew"
		if strings.TrimSpace(reason) != "" {
			why += ": " + strings.TrimSpace(reason)
		}
		out, err := h.goSolo(ctx, why)
		if err == nil && h.st.SpecRole == "part" {
			out += "\nThis is " + h.st.SpecPart + "'s setting; for the parts after it, tell the agent to build them itself too."
		}
		return out, err
	}
	switch action {
	case "retry-task":
		if err := h.append("crew_grant", "", map[string]string{"task": target, "source": "user_cli", "reason": reason}); err != nil {
			return "", err
		}
		return grantedText(target), nil
	case "apply-integration":
		return h.applyBack(ctx)
	}
	return "", fmt.Errorf("unknown crew decision %q", action)
}

// Clean removes an item's crew leftovers from the repository at root: its worktrees,
// its ship/<item>/ branches and its base ref. An item whose crew work isn't in the
// checkout yet (running or held) is refused, so the work can't be lost by accident.
func (e *Engine) Clean(ctx context.Context, root, item string) (string, error) {
	if e.Actor != "user" {
		return "", errors.New("ship clean is run by the user")
	}
	item = strings.TrimSpace(item)
	if !strings.HasPrefix(item, "it_") || strings.ContainsAny(item, "/\\ .") {
		return "", fmt.Errorf("usage: ship clean ITEM (an it_… id)")
	}
	var ih *handle
	if h, err := e.open(item, false, false); err == nil {
		ih, root = h, h.st.Root
		if c := h.st.Crew; !Terminal(h.st.Status) && c != nil && len(c.Waves) > 0 && c.Solo == "" && (c.Apply == nil || !c.Apply.Applied) {
			return "", fmt.Errorf("%s's crew work isn't in the checkout yet (branch %s). Finish or stop the crew first (`ship decide %s go-solo`), or merge the branch yourself", item, integrationBranch(item), item)
		}
	}
	if root == "" {
		return "", errors.New("give the repository with --project")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	r := worktree.Repo{Root: root}
	var acts []string
	pid, perr := projectIDAt(root)
	if perr != nil {
		return "", perr
	}
	for _, dir := range e.crewDirs(pid, root, item) {
		ents, _ := os.ReadDir(dir)
		for _, en := range ents {
			p := filepath.Join(dir, en.Name())
			if ih != nil && ih.st.Crew != nil { // files no Builder reported outlive the cleaning
				if a := ih.st.Crew.Latest(en.Name()); a != nil && a.Report == nil && a.Saved == nil && a.Wave > 0 && a.Worktree == p {
					w, err := e.saveWork(ctx, r, item, a, ih.charter, ih.shared())
					if err != nil {
						return strings.Join(acts, "\n"), fmt.Errorf("%s holds files no Builder reported, and they can't be saved: %w", p, err)
					}
					if len(w.Files) > 0 {
						acts = append(acts, w.line(a.Task))
					}
				}
			}
			if err := r.Remove(ctx, p); err != nil {
				return strings.Join(acts, "\n"), err
			}
			acts = append(acts, "removed worktree "+p)
		}
	}
	e.pruneWtDirs(pid, root, item)
	bs, err := r.Branches(ctx, "ship/"+item+"/")
	if err != nil {
		return strings.Join(acts, "\n"), err
	}
	for _, b := range bs {
		if err := r.DeleteBranch(ctx, b); err != nil {
			return strings.Join(acts, "\n"), err
		}
		acts = append(acts, "deleted branch "+b)
	}
	if c, _ := r.RefCommit(ctx, baseRef(item)); c != "" {
		if err := r.DeleteRef(ctx, baseRef(item)); err != nil {
			return strings.Join(acts, "\n"), err
		}
		acts = append(acts, "deleted "+baseRef(item))
	}
	if h, err := e.open(item, false, false); err != nil || Terminal(h.st.Status) {
		dropTrees(ctx, root, item) // an open item keeps its base
	}
	if len(acts) == 0 {
		return "Nothing to clean for " + item + " in " + root + ".", nil
	}
	return strings.Join(acts, "\n"), nil
}
