package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iD024/ship/internal/connect"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/worktree"
)

// Doctor checks added in M2.7: skill folders as Antigravity sees them, a missing done
// check, which SHIP version each opted-in repository's Reviewer and guard run, and an
// information note about codebase-memory's startup routine in GEMINI.md. Doctor reports
// what it sees on disk. It never claims the App loaded a skill, and it changes nothing:
// commands it prints are suggestions for the owner.

// skillIssue is one problem with a skill folder.
type skillIssue struct{ path, problem, fix string }

type skillRoot struct {
	dir, label string
	app        bool // visible to the Antigravity App (false: the agy CLI's own folders)
}

func doctorSkillRoots(root string) []skillRoot {
	var roots []skillRoot
	if root != "" {
		roots = append(roots, skillRoot{filepath.Join(root, ".agents", "skills"), "workspace", true})
	}
	if home, err := os.UserHomeDir(); err == nil {
		cfg := filepath.Join(home, ".gemini", "config")
		roots = append(roots, skillRoot{filepath.Join(cfg, "skills"), "user", true})
		plugins, _ := filepath.Glob(filepath.Join(cfg, "plugins", "*", "skills"))
		for _, p := range plugins {
			roots = append(roots, skillRoot{p, "plugin " + filepath.Base(filepath.Dir(p)), true})
		}
		roots = append(roots,
			skillRoot{filepath.Join(home, ".gemini", "skills"), "CLI only", false},
			skillRoot{filepath.Join(home, ".gemini", "antigravity-cli", "skills"), "CLI only", false})
	}
	return roots
}

var reFrontName = regexp.MustCompile(`(?m)^name:\s*["']?([^"'\n]+?)["']?\s*$`)
var reFrontDesc = regexp.MustCompile(`(?m)^description:\s*\S`)

// frontmatter returns the skill's declared name, or why its frontmatter is unusable.
func frontmatter(p string) (string, string) {
	f, err := os.Open(p)
	if err != nil {
		return "", "unreadable SKILL.md"
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	var lines []string
	for i := 0; sc.Scan() && i < 60; i++ {
		lines = append(lines, sc.Text())
	}
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", "SKILL.md has no frontmatter (it must start with ---, then name and description)"
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return "", "SKILL.md frontmatter is not closed with ---"
	}
	fm := strings.Join(lines[1:end], "\n")
	m := reFrontName.FindStringSubmatch(fm)
	if m == nil {
		return "", "SKILL.md frontmatter has no name"
	}
	if !reFrontDesc.MatchString(fm) {
		return strings.TrimSpace(m[1]), "SKILL.md frontmatter has no description"
	}
	return strings.TrimSpace(m[1]), ""
}

// SkillReport inspects the skill roots without following symlinks.
func SkillReport(root string) (issues []skillIssue, visible int) {
	seen := map[string]string{} // skill name -> first root that has it
	cliOnly := map[string][]string{}
	defer func() {
		dirs := make([]string, 0, len(cliOnly))
		for d := range cliOnly {
			dirs = append(dirs, d)
		}
		sort.Strings(dirs)
		for _, d := range dirs {
			issues = append(issues, skillIssue{d, fmt.Sprintf("%d skill(s) in the agy CLI's own folder, which the Antigravity App doesn't load: %s", len(cliOnly[d]), strings.Join(cliOnly[d], ", ")), fmt.Sprintf("cp -r %q/<name> ~/.gemini/config/skills/ for each one the App should use", d)})
		}
	}()
	for _, r := range doctorSkillRoots(root) {
		fi, err := os.Lstat(r.dir)
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(r.dir)
			issues = append(issues, skillIssue{r.dir, "the skills folder itself is a symbolic link (to " + target + "): Antigravity doesn't follow it, so none of its skills load", fmt.Sprintf("rm %q && cp -r %q %q", r.dir, target, r.dir)})
			continue
		}
		entries, err := os.ReadDir(r.dir)
		if err != nil {
			continue
		}
		for _, en := range entries {
			p := filepath.Join(r.dir, en.Name())
			li, err := os.Lstat(p)
			if err != nil || strings.HasPrefix(en.Name(), ".") {
				continue
			}
			if li.Mode()&os.ModeSymlink != 0 {
				target, _ := os.Readlink(p)
				if _, err := os.Stat(p); err != nil {
					issues = append(issues, skillIssue{p, "dangling symbolic link (to " + target + ")", fmt.Sprintf("rm %q", p)})
				} else {
					issues = append(issues, skillIssue{p, "symbolic link (to " + target + "): not visible to Antigravity, which doesn't follow links or junctions", fmt.Sprintf("rm %q && cp -r %q %q", p, target, p)})
				}
				continue
			}
			if !li.IsDir() {
				continue
			}
			sk := filepath.Join(p, "SKILL.md")
			si, err := os.Lstat(sk)
			switch {
			case err != nil:
				if !strings.Contains(en.Name(), "backup") {
					issues = append(issues, skillIssue{p, "no SKILL.md", ""})
				}
				continue
			case si.Mode()&os.ModeSymlink != 0:
				target, _ := os.Readlink(sk)
				issues = append(issues, skillIssue{sk, "SKILL.md is a symbolic link (to " + target + "): not visible to Antigravity", fmt.Sprintf("cp --remove-destination %q %q", target, sk)})
				continue
			}
			name, problem := frontmatter(sk)
			if problem != "" {
				issues = append(issues, skillIssue{sk, problem, ""})
				if name == "" {
					continue
				}
			}
			if !r.app {
				cliOnly[r.dir] = append(cliOnly[r.dir], en.Name())
				continue
			}
			if first, dup := seen[name]; dup {
				issues = append(issues, skillIssue{p, "skill name " + name + " is shadowed by " + first + " (found first)", ""})
				continue
			}
			seen[name] = p
			visible++
		}
	}
	return issues, visible
}

var rePinned = regexp.MustCompile(`ship-(\d+\.\d+\.\d+[0-9A-Za-z.\-]*?)-[0-9a-f]{8}\b`)

// pinnedVersion is the SHIP version a rendered role or hook file runs, or "".
func pinnedVersion(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if m := rePinned.FindStringSubmatch(string(b)); m != nil {
		return m[1]
	}
	return ""
}

// ReviewerPinNote is the briefing line for a repository whose Reviewer runs an older
// SHIP than this Lead, or "".
func (e *Engine) ReviewerPinNote(root string) string {
	v := pinnedVersion(filepath.Join(root, ".agents", "agents", "ship-reviewer.md"))
	if v == "" || v == Version {
		return ""
	}
	return fmt.Sprintf("Reviewer pinned to SHIP %s while this Lead runs %s (workspace wiring is refreshed when the repo is idle, or with `ship connect antigravity --project DIR`); its tools and search limits may differ.", v, Version)
}

// doctor27 appends the M2.7 checks to Doctor's report.
func (e *Engine) doctor27(b *strings.Builder, wdRoot string) {
	ok := func(good bool, s string) {
		mark := "ok  "
		if !good {
			mark = "WARN"
		}
		fmt.Fprintf(b, "[%s] %s\n", mark, s)
	}
	issues, visible := SkillReport(wdRoot)
	ok(len(issues) == 0, fmt.Sprintf("skills: %d visible on disk to Antigravity (loading not observed by doctor)", visible))
	for _, is := range issues {
		fmt.Fprintf(b, "       %s: %s\n", is.path, is.problem)
		if is.fix != "" {
			fmt.Fprintf(b, "         fix (run it yourself): %s\n", is.fix)
		}
	}
	if wdRoot != "" {
		if c, exists, err := policy.Load(wdRoot); err == nil && exists && len(c.DoneChecks) == 0 {
			if found := policy.Detect(wdRoot); len(found) > 0 {
				j, _ := json.Marshal(found)
				ok(false, "this repo's charter has no done checks, but SHIP now detects some. To have ship_finish run them, set in .ship/charter.json (owner only): \"done_checks\": "+string(j))
			}
		}
	}
	roots := connect.OptedIn(e.Home)
	if !slices.Contains(roots, wdRoot) {
		e.doctor3(b, wdRoot)
	}
	for _, r := range roots {
		e.doctor3(b, r)
	}
	if len(roots) > 0 {
		b.WriteString("Opted-in repositories (Reviewer / guard version, open items):\n")
	}
	sort.Strings(roots)
	for _, r := range roots {
		rv := pinnedVersion(filepath.Join(r, ".agents", "agents", "ship-reviewer.md"))
		gv := pinnedVersion(filepath.Join(r, ".agents", "hooks.json"))
		open := 0
		if pid, err := projectIDAt(r); err == nil {
			open = len(e.openItems(pid))
		}
		line := fmt.Sprintf("       %s: Reviewer %s, guard %s, %d open item(s)", r, orUnknown(rv), orUnknown(gv), open)
		if rv != "" && rv != Version {
			line += fmt.Sprintf(" (older than this %s: refreshed when the repo is idle, or `ship connect antigravity --project %s`)", Version, r)
		}
		b.WriteString(line + "\n")
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, p := range []string{filepath.Join(home, ".gemini", "GEMINI.md"), filepath.Join(home, ".gemini", "config", "GEMINI.md")} {
			if txt, err := os.ReadFile(p); err == nil && strings.Contains(string(txt), "codebase-memory") && strings.Contains(strings.ToLower(string(txt)), "list_projects") {
				fmt.Fprintf(b, "[info] %s asks agents to run codebase-memory's startup routine (list_projects …). The /ship skill skips it during an item; SHIP doesn't edit this file.\n", p)
			}
		}
	}
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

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
	pid, _ := projectIDAt(root)
	for _, base := range []string{filepath.Join(e.Home, "wt", pid), filepath.Join(root, ".ship", "wt")} {
		ents, _ := os.ReadDir(base)
		for _, en := range ents {
			if en.IsDir() && !open[en.Name()] {
				wts = append(wts, filepath.Join(base, en.Name()))
			}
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
			fmt.Fprintf(b, "[ok  ] %s: standard-risk work isn't reviewed and ends \"checked, not reviewed\" (%s). To turn reviews on, set \"review\": \"on\" in .ship/charter.json\n", root, notReviewedWhy(c))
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
