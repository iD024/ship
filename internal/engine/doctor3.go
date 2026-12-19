package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/worktree"
)

// Doctor checks added in M3: the Builder role beside the Reviewer, and crew leftovers
// (engine worktrees and ship/ branches) of items that are no longer open. Doctor only
// reports; `ship clean ITEM` removes an item's leftovers.

// crewLeftovers lists, for one repository, the worktree folders and branches that belong
// to items with no open state in this store.
func (e *Engine) crewLeftovers(ctx context.Context, root string) (wts, branches []string) {
	open := map[string]bool{}
	if pid, err := projectIDAt(root); err == nil {
		for _, it := range e.openItems(pid) {
			open[it.Item] = true
		}
	}
	ents, _ := os.ReadDir(filepath.Join(root, ".ship", "wt"))
	for _, en := range ents {
		if en.IsDir() && !open[en.Name()] {
			wts = append(wts, filepath.Join(root, ".ship", "wt", en.Name()))
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	bs, _ := worktree.Repo{Root: root}.Branches(ctx, "ship/")
	for _, b := range bs {
		item, _, _ := strings.Cut(strings.TrimPrefix(b, "ship/"), "/")
		if strings.HasPrefix(item, "it_") && !open[item] {
			branches = append(branches, b)
		}
	}
	return wts, branches
}

// leftoverItems names the items behind leftovers, for the `ship clean` hint.
func leftoverItems(wts, branches []string) []string {
	var items []string
	for _, w := range wts {
		items = append(items, filepath.Base(w))
	}
	for _, b := range branches {
		item, _, _ := strings.Cut(strings.TrimPrefix(b, "ship/"), "/")
		items = append(items, item)
	}
	slices.Sort(items)
	return slices.Compact(items)
}

// doctor3 appends the M3 checks for one repository (the working directory's, or an
// opted-in one) to Doctor's report.
func (e *Engine) doctor3(b *strings.Builder, root string) {
	if root == "" {
		return
	}
	if c, _, err := policy.Load(root); err == nil {
		if c.ReviewOn() {
			fmt.Fprintf(b, "[ok  ] %s: independent review is on for standard-risk work\n", root)
		} else {
			fmt.Fprintf(b, "[ok  ] %s: independent review is off (items end \"checked, not reviewed\"). To turn it on, set \"review\": \"on\" in .ship/charter.json\n", root)
		}
	}
	rv := pinnedVersion(filepath.Join(root, ".agents", "agents", "ship-reviewer.md"))
	bv := pinnedVersion(builderRolePath(root))
	switch {
	case rv != "" && bv == "":
		fmt.Fprintf(b, "[WARN] %s: no ship-builder role, so crews are unavailable here. Fix (run it yourself): ship connect antigravity --project %s\n", root, root)
	case bv != "" && rv != "" && bv != rv:
		fmt.Fprintf(b, "[WARN] %s: ship-builder runs SHIP %s but ship-reviewer runs %s. Fix (run it yourself): ship connect antigravity --project %s\n", root, bv, rv, root)
	}
	if lv := pinnedVersion(liteRolePath(root)); bv != "" && lv == "" {
		fmt.Fprintf(b, "[WARN] %s: no ship-builder-lite role, so small tasks run on ship-builder. Fix (run it yourself): ship connect antigravity --project %s\n", root, root)
	} else if lv != "" && bv != "" && lv != bv {
		fmt.Fprintf(b, "[WARN] %s: ship-builder-lite runs SHIP %s but ship-builder runs %s. Fix (run it yourself): ship connect antigravity --project %s\n", root, lv, bv, root)
	}
	wts, branches := e.crewLeftovers(context.Background(), root)
	if len(wts)+len(branches) == 0 {
		return
	}
	fmt.Fprintf(b, "[WARN] %s: crew leftovers of items that aren't open: %d worktree folder(s), %d branch(es)", root, len(wts), len(branches))
	for _, it := range leftoverItems(wts, branches) {
		fmt.Fprintf(b, "\n       remove (run it yourself): ship clean %s", it)
	}
	b.WriteString("\n")
}
