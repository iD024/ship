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

// M3: the owner's crew decisions (ship decide ITEM retry-task|go-solo|apply-integration)
// and `ship clean ITEM`, which removes an item's worktrees, branches and base ref.

func crewDecision(action string) bool {
	return action == "retry-task" || action == "go-solo" || action == "apply-integration"
}

func (h *handle) crewDecide(ctx context.Context, action, target, reason string) (string, error) {
	c := h.st.Crew
	if c == nil || len(c.Waves) == 0 {
		return "", errors.New("this item has no crew")
	}
	if c.Solo != "" {
		return "", fmt.Errorf("the crew already stopped (%s)", c.Solo)
	}
	switch action {
	case "retry-task":
		if _, ok := h.task(target); !ok {
			return "", fmt.Errorf("usage: ship decide %s retry-task TASK (a task id from the plan)", h.st.Item)
		}
		if err := h.append("crew_grant", "", map[string]string{"task": target, "source": "user_cli", "reason": reason}); err != nil {
			return "", err
		}
		return fmt.Sprintf("Granted one more attempt at %s. The agent continues with ship_wave(item=%s, retry=\"%s\").", target, h.st.Item, target), nil
	case "go-solo":
		why := "the owner stopped the crew"
		if strings.TrimSpace(reason) != "" {
			why += ": " + strings.TrimSpace(reason)
		}
		return h.goSolo(ctx, why)
	case "apply-integration":
		if c.Apply == nil || c.Apply.Applied {
			return "", errors.New("no crew work is held: nothing to apply")
		}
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
	if h, err := e.open(item, false, false); err == nil {
		root = h.st.Root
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
	dir := filepath.Join(root, ".ship", "wt", item)
	ents, _ := os.ReadDir(dir)
	for _, en := range ents {
		p := filepath.Join(dir, en.Name())
		if err := r.Remove(ctx, p); err != nil {
			return strings.Join(acts, "\n"), err
		}
		acts = append(acts, "removed worktree "+p)
	}
	_ = os.Remove(dir)
	_ = os.Remove(filepath.Join(root, ".ship", "wt"))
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
	if len(acts) == 0 {
		return "Nothing to clean for " + item + " in " + root + ".", nil
	}
	return strings.Join(acts, "\n"), nil
}
