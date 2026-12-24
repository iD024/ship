package engine

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/snapshot"
	"github.com/iD024/ship/internal/spec"
)

// 0.3.9 shared assets. A spec often leans on folders git doesn't hold: notes, source PDFs,
// raw images. A Builder's worktree is a clean checkout, so without help it can't see them.
// At intake the engine finds the untracked or ignored folders the spec or plan names and
// puts them in the plan as assets. Worktrees of that run link them in like share_dirs
// (read-only: a Builder write through the link is refused and commits leave them out), and
// a changed asset voids proof through the snapshot's extras. SHIP never edits the charter.

const maxAssets = 8

var reAssetPath = regexp.MustCompile(`[A-Za-z0-9_][A-Za-z0-9_.-]*(?:/[A-Za-z0-9_.-]+)*/?`)

// literalPrefix is the part of a write entry before its first wildcard, as a folder path.
func literalPrefix(w string) string {
	if i := strings.IndexAny(w, "*?"); i >= 0 {
		w = w[:i]
		if j := strings.LastIndex(w, "/"); j >= 0 {
			return w[:j]
		}
		return ""
	}
	return strings.TrimSuffix(w, "/")
}

func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// untrackedDir reports whether dir is an existing folder with files and none tracked.
func untrackedDir(ctx context.Context, root, dir string) bool {
	fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir)))
	if err != nil || !fi.IsDir() {
		return false
	}
	if out, err := snapshot.Git(ctx, root, nil, "ls-files", "-z", "--", dir); err != nil || strings.Trim(out, "\x00") != "" {
		return false
	}
	found := false
	_ = filepath.WalkDir(filepath.Join(root, filepath.FromSlash(dir)), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// detectAssets lists the untracked or ignored folders that text names, in order of first
// mention. Folders a task writes into, tool folders and shared dirs are not assets.
func detectAssets(ctx context.Context, root string, text string, p spec.Plan, shared []string) []string {
	var writes []string
	for _, x := range p.Parts {
		for _, t := range x.Tasks {
			for _, w := range t.Writes {
				writes = append(writes, literalPrefix(strings.ReplaceAll(w, "\\", "/")))
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, tok := range reAssetPath.FindAllString(text, -1) {
		if !strings.Contains(tok, "/") {
			continue
		}
		segs := strings.Split(strings.TrimSuffix(tok, "/"), "/")
		if !strings.HasSuffix(tok, "/") {
			segs = segs[:len(segs)-1] // a file: its folder
		}
		// The folder as named; a shorter one only when the named one doesn't exist.
		for i := len(segs); i >= 1 && len(out) < maxAssets; i-- {
			dir := path.Join(segs[:i]...)
			if strings.HasPrefix(dir, ".") || !untrackedDir(ctx, root, dir) {
				continue
			}
			if !seen[dir] {
				seen[dir] = true
				skip := len(policy.ToolArtifacts(root, []string{dir + "/x"})) > 0
				for _, s := range shared {
					skip = skip || overlaps(dir, s)
				}
				for _, w := range writes {
					skip = skip || overlaps(dir, w)
				}
				if !skip {
					out = append(out, dir)
				}
			}
			break
		}
	}
	return outermost(out)
}

// outermost drops the folders that lie inside another one of the list: a link to the outer
// folder shows them already.
func outermost(dirs []string) []string {
	return slices.DeleteFunc(slices.Clone(dirs), func(d string) bool {
		return slices.ContainsFunc(dirs, func(o string) bool { return strings.HasPrefix(d, o+"/") })
	})
}

// planAssets is the plan's assets: those it carries, plus any the engine finds in the
// spec text and the plan's own strings.
func planAssets(ctx context.Context, root, specText string, p spec.Plan, shared []string) []string {
	out := slices.Clone(p.Assets)
	var b strings.Builder
	b.WriteString(specText)
	for _, x := range p.Parts {
		b.WriteString("\n" + x.Title + "\n" + x.Goal + "\n" + strings.Join(x.Accept, "\n"))
		for _, t := range x.Tasks {
			b.WriteString("\n" + t.Title)
			for _, c := range t.Criteria {
				b.WriteString("\n" + c.Expect + "\n" + c.Check)
			}
		}
	}
	b.WriteString("\n" + strings.Join(p.Constraints, "\n") + "\n" + strings.Join(p.Context, "\n"))
	for _, a := range detectAssets(ctx, root, b.String(), p, shared) {
		if !slices.Contains(out, a) && len(out) < maxAssets {
			out = append(out, a)
		}
	}
	return outermost(out)
}

// readSpecText reads the spec file of an intake, or "" if it can't be read.
func readSpecText(root, rel string) string {
	if rel == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	return string(b)
}

// assetLine is the intake summary line; the one yes approves it.
func assetLine(assets []string) string {
	if len(assets) == 0 {
		return ""
	}
	var ds []string
	for _, a := range assets {
		ds = append(ds, a+"/")
	}
	return "Builders will see " + joinAnd(ds) + " read-only (linked into their worktrees; your yes approves it; SHIP never edits the charter, and a change to them voids earlier proof).\n"
}

func joinAnd(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

// sharedDirs are the folders linked into this run's Builder worktrees: the charter's
// share_dirs and the plan's assets.
func sharedDirs(c policy.Charter, assets []string) []string {
	out := slices.Clone(c.Team.Shared())
	for _, a := range assets {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// inWorktree is the charter as snapshots of a Builder's worktree read it: as withAssets,
// and without the links SHIP made there. So the same files give the same tree in the
// worktree and in the checkout.
func inWorktree(ctx context.Context, c policy.Charter, wt string, assets []string) policy.Charter {
	links := sharedDirs(c, assets)
	c = withAssets(ctx, c, wt, assets)
	c.Scratch = slices.Concat(c.Scratch, links) // untracked paths only; tracked folders count
	return c
}

func (h *handle) shared() []string { return sharedDirs(h.charter, h.st.RunAssets) }

// withAssets is the charter as snapshots of an asset-using run read it: an untracked asset
// stays out of the tree and its digest goes in the snapshot's extras (so a changed asset
// voids proof); a tracked one isn't scratch, whatever the scratch globs say. With no assets
// it is the charter itself, so snapshot ids don't change.
func withAssets(ctx context.Context, c policy.Charter, root string, assets []string) policy.Charter {
	if len(assets) == 0 {
		return c
	}
	scratch, extra := slices.Clone(c.Scratch), slices.Clone(c.ExtraInputs)
	for _, a := range assets {
		glob := a + "/**"
		if out, err := snapshot.Git(ctx, root, nil, "ls-files", "-z", "--", a); err == nil && strings.Trim(out, "\x00") != "" {
			scratch = slices.DeleteFunc(scratch, func(g string) bool { return g == glob })
			continue
		}
		if !slices.Contains(scratch, glob) {
			scratch = append(scratch, glob)
		}
		if !slices.Contains(extra, a) {
			extra = append(extra, a)
		}
	}
	c.Scratch, c.ExtraInputs = scratch, extra
	return c
}

func (h *handle) runCharter(ctx context.Context) policy.Charter {
	return withAssets(ctx, h.charter, h.st.Root, h.st.RunAssets)
}

// runAssets are the asset folders a part item of the approved plan gets: the plan's, or
// (for a plan recorded without them) what the engine finds now, as the intake showed.
func (e *Engine) runAssets(ctx context.Context, root string, planned *State, p spec.Plan) []string {
	if len(p.Assets) > 0 {
		return outermost(p.Assets)
	}
	var text string
	if planned != nil && planned.SpecSrc != nil {
		text = readSpecText(root, planned.SpecSrc.Path)
	}
	c, _, _ := policy.Load(root)
	return planAssets(ctx, root, text, p, c.Team.Shared())
}
