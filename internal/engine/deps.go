package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/iD024/ship/internal/worktree"
)

// newDependencies lists dependencies that a change adds to a package manifest, from one
// tree or commit to another. It is a free check: a note for the owner, never a gate.
func newDependencies(ctx context.Context, r worktree.Repo, from, to string) []string {
	paths, err := r.ChangedPaths(ctx, from, to)
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range paths {
		kind := manifestKind(path.Base(p))
		if kind == "" {
			continue
		}
		before, _ := r.Show(ctx, from, p)
		after, _ := r.Show(ctx, to, p)
		old := manifestDeps(kind, before)
		var added []string
		for name := range manifestDeps(kind, after) {
			if !old[name] {
				added = append(added, name)
			}
		}
		sort.Strings(added)
		for _, n := range added {
			out = append(out, n+" ("+p+")")
		}
	}
	return out
}

func manifestKind(base string) string {
	switch {
	case base == "package.json":
		return "npm"
	case base == "go.mod":
		return "go"
	case base == "Cargo.toml":
		return "cargo"
	case base == "Gemfile":
		return "gem"
	case strings.HasPrefix(base, "requirements") && strings.HasSuffix(base, ".txt"):
		return "pip"
	}
	return ""
}

var (
	reGoReq    = regexp.MustCompile(`^\s*(?:require\s+)?([A-Za-z0-9][\w./~-]*\.[\w./~-]+)\s+v[\w.+-]+\s*(//.*)?$`)
	rePipName  = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9._-]*)`)
	reGem      = regexp.MustCompile(`^\s*gem\s+['"]([^'"]+)['"]`)
	reTomlKey  = regexp.MustCompile(`^\s*([A-Za-z0-9_.-]+)\s*=`)
	reTomlSect = regexp.MustCompile(`^\s*\[([^\]]+)\]`)
)

// manifestDeps returns the dependency names a manifest declares.
func manifestDeps(kind, content string) map[string]bool {
	deps := map[string]bool{}
	switch kind {
	case "npm":
		var pj map[string]json.RawMessage
		if json.Unmarshal([]byte(content), &pj) != nil {
			return deps
		}
		for _, sec := range []string{"dependencies", "devDependencies", "peerDependencies", "optionalDependencies"} {
			var m map[string]string
			if json.Unmarshal(pj[sec], &m) == nil {
				for n := range m {
					deps[n] = true
				}
			}
		}
	case "go":
		for _, l := range strings.Split(content, "\n") {
			if m := reGoReq.FindStringSubmatch(l); m != nil && !strings.Contains(m[2], "indirect") {
				deps[m[1]] = true
			}
		}
	case "pip":
		for _, l := range strings.Split(content, "\n") {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "-") {
				continue
			}
			if m := rePipName.FindStringSubmatch(l); m != nil {
				deps[strings.ToLower(m[1])] = true
			}
		}
	case "gem":
		for _, l := range strings.Split(content, "\n") {
			if m := reGem.FindStringSubmatch(l); m != nil {
				deps[m[1]] = true
			}
		}
	case "cargo":
		sect := ""
		for _, l := range strings.Split(content, "\n") {
			if m := reTomlSect.FindStringSubmatch(l); m != nil {
				sect = m[1]
				for _, p := range []string{"dependencies.", "dev-dependencies.", "build-dependencies."} {
					if strings.HasPrefix(sect, p) {
						deps[strings.TrimPrefix(sect, p)] = true
					}
				}
				continue
			}
			if sect == "dependencies" || sect == "dev-dependencies" || sect == "build-dependencies" {
				if m := reTomlKey.FindStringSubmatch(l); m != nil {
					deps[m[1]] = true
				}
			}
		}
	}
	return deps
}

// isTestPath guesses whether a path is a test file.
func isTestPath(p string) bool {
	l := strings.ToLower(p)
	b := path.Base(l)
	return strings.Contains(l, "/tests/") || strings.HasPrefix(l, "tests/") || strings.HasPrefix(l, "test/") || strings.Contains(l, "/test/") ||
		strings.Contains(l, "/__tests__/") || strings.Contains(b, ".test.") || strings.Contains(b, ".spec.") ||
		strings.Contains(b, "_test.") || strings.HasPrefix(b, "test_") || strings.HasPrefix(l, "integration_test/") ||
		strings.Contains(l, "/integration_test/")
}

// diffFigures are the size of a change: lines added and removed, split into tests and
// the rest, and the files touched.
type diffFigures struct {
	files                  int
	added, removed         int
	testAdded, testRemoved int
	testFiles              int
}

func diffSize(ctx context.Context, r worktree.Repo, from, to string) (diffFigures, bool) {
	var d diffFigures
	fs, err := r.NumStat(ctx, from, to)
	if err != nil {
		return d, false
	}
	for _, f := range fs {
		if strings.HasPrefix(f.Path, ".ship/") {
			continue
		}
		d.files++
		d.added += f.Added
		d.removed += f.Removed
		if isTestPath(f.Path) {
			d.testFiles++
			d.testAdded += f.Added
			d.testRemoved += f.Removed
		}
	}
	return d, true
}

func (d diffFigures) String() string {
	return fmt.Sprintf("%d file(s), +%d/-%d lines; tests: %d file(s), +%d/-%d lines", d.files, d.added, d.removed, d.testFiles, d.testAdded, d.testRemoved)
}

// changeStats is the size of an item's change for `ship stats`: lines, tests and new
// dependencies, from the item's start to its last finish.
func changeStats(st *State) string {
	if st.LastFinish == nil || st.LastFinish.Tree == "" || st.BaseTree == "" || st.Root == "" || (st.Mode != "build" && st.Mode != "debug") {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r := worktree.Repo{Root: st.Root}
	d, ok := diffSize(ctx, r, st.BaseTree, st.LastFinish.Tree)
	if !ok {
		return ""
	}
	line := "Change: " + d.String() + ".\n"
	if deps := newDependencies(ctx, r, st.BaseTree, st.LastFinish.Tree); len(deps) > 0 {
		line += "New dependency: " + strings.Join(deps, ", ") + ".\n"
	} else {
		line += "New dependencies: none.\n"
	}
	return line
}
