package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iD024/ship/internal/spec"
	"github.com/iD024/ship/internal/worktree"
)

// 0.3.5 fix: a complete spec is checked against the checkout before it is reported as
// built. On ship-bench a commit had deleted the app, and ship_start(spec) still said
// "3/3 parts done", so the Lead told the user everything was built.

// goneFiles returns the files the spec's parts wrote that its final state still has but
// the checkout no longer does, and how many such files there were. A file a later part
// deleted on purpose is not in the final state, so it isn't counted.
func (v *specView) goneFiles(ctx context.Context, plan spec.Plan) (gone []string, total int) {
	var last *State
	seen := map[string]bool{}
	var files []string
	for _, p := range plan.Parts {
		st := v.parts[p.ID]
		if st == nil || st.LastFinish == nil || st.LastFinish.Tree == "" || st.BaseTree == "" {
			continue
		}
		if last == nil || st.Updated.After(last.Updated) {
			last = st
		}
		paths, err := worktree.Repo{Root: st.Root}.ChangedPaths(ctx, st.BaseTree, st.LastFinish.Tree)
		if err != nil {
			continue
		}
		for _, f := range paths {
			if !seen[f] && !strings.HasPrefix(f, ".ship/") {
				seen[f] = true
				files = append(files, f)
			}
		}
	}
	if last == nil || len(files) == 0 {
		return nil, 0
	}
	final, err := treeEntries(ctx, last.Root, last.LastFinish.Tree, files)
	if err != nil {
		return nil, 0
	}
	for _, f := range files {
		if _, ok := final[f]; !ok {
			continue
		}
		total++
		if _, err := os.Lstat(filepath.Join(last.Root, filepath.FromSlash(f))); os.IsNotExist(err) {
			gone = append(gone, f)
		}
	}
	return gone, total
}

// goneNotice is the warning for a complete spec whose files are missing, or "".
func (v *specView) goneNotice(ctx context.Context, plan spec.Plan) string {
	gone, total := v.goneFiles(ctx, plan)
	if len(gone) == 0 {
		return ""
	}
	s := fmt.Sprintf("But %d of the %d files its parts wrote are missing from the checkout (%s)", len(gone), total, listFiles(gone, 5))
	if c, err := gitCmd(ctx, v.root, "log", "-1", "--diff-filter=D", "--format=%h %s", "--", gone[0]); err == nil && strings.TrimSpace(c) != "" {
		s += fmt.Sprintf("; %s was deleted by commit %s", gone[0], strings.TrimSpace(c))
	}
	s += fmt.Sprintf(". The built code is gone, so don't tell the user it is built. Tell them what is missing and ask once: restore it (for example git revert or git checkout), or build it again with ship_start(project, spec=%s, replan=true) and new part ids (a part that keeps its id keeps its finished item).", v.path)
	return s
}
