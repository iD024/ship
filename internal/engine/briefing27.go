package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/codemap"
	"github.com/iD024/ship/internal/policy"
	"github.com/iD024/ship/internal/snapshot"
)

// M2.7 briefing additions: likely files from the project's map source, the exact
// skill files the mode needs, the ledger line, and a short list of recent open items.
// None of these can fail a start or a resume: problems become a line of text.

// projectSettings are the optional M2.7 members of .ship/project.json. 0.2.6 ignores
// them; identity (schema, id) is read as before.
type projectSettings struct {
	Context struct {
		Provider string `json:"provider"`
	} `json:"context"`
	Meter *bool `json:"meter"`
}

func readProjectSettings(root string) projectSettings {
	var ps projectSettings
	if b, err := os.ReadFile(filepath.Join(root, ".ship", "project.json")); err == nil {
		_ = json.Unmarshal(b, &ps)
	}
	return ps
}

// MeterOn reports whether the hook meter records tool calls for this workspace.
func (ps projectSettings) MeterOn() bool { return ps.Meter == nil || *ps.Meter }

// LedgerLine is said once, in a new item's briefing. Telling the agent that its work is
// recorded and independently checked reduced undisclosed shortcuts in the Truthgate
// study (arXiv 2611.23335).
const LedgerLine = "Ledger: everything in this item is recorded in a ledger and checked by an independent Reviewer."

// ledgerLine is LedgerLine for items that get a Reviewer; a routine or read-only item
// gets no Reviewer, so its line says only what is true.
func ledgerLine(s *State) string {
	if s.Risk == "routine" || s.Mode == "answer" {
		return "Ledger: everything in this item is recorded in a ledger, and ship_finish checks it against fresh proof."
	}
	return LedgerLine
}

// likelyFiles runs the project's map source for a fresh Answer, Build or Debug item.
func likelyFiles(ctx context.Context, root, request string, scratch []string) codemap.Result {
	changed := workingChanges(ctx, root)
	return codemap.Find(ctx, codemap.Options{Root: root, Request: request, Provider: readProjectSettings(root).Context.Provider, Scratch: scratch, Changed: changed})
}

// workingChanges lists files changed against HEAD, untracked included.
func workingChanges(ctx context.Context, root string) []string {
	out, err := snapshot.Git(ctx, root, nil, "status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil {
		return nil
	}
	var files []string
	for _, rec := range strings.Split(out, "\x00") {
		if len(rec) > 3 {
			files = append(files, rec[3:])
		}
	}
	return files
}

var uiExt = map[string]bool{".html": true, ".htm": true, ".css": true, ".scss": true, ".jsx": true, ".tsx": true, ".vue": true, ".svelte": true}

// Whole words of the path (split on / _ - .), so build_utils.dart is not UI.
var reDartUI = regexp.MustCompile(`(^|[/_.-])(screens?|widgets?|pages?|views?|ui)([/_.-]|$)`)

// isUIPath reports whether p is a UI file: a UI extension, a .dart file under lib/ whose
// path names a screen, widget, page, view or ui, or a match for a charter ui glob.
func isUIPath(p string, globs []string) bool {
	p = filepath.ToSlash(p)
	ext := strings.ToLower(filepath.Ext(p))
	if uiExt[ext] {
		return true
	}
	if ext == ".dart" && (strings.HasPrefix(p, "lib/") || strings.Contains(p, "/lib/")) && reDartUI.MatchString(strings.ToLower(p)) {
		return true
	}
	for _, g := range globs {
		if policy.MatchGlob(g, p) {
			return true
		}
	}
	return false
}

func touchesUI(paths []string, criteria []Criterion) bool {
	for _, p := range paths {
		if uiExt[strings.ToLower(filepath.Ext(p))] {
			return true
		}
	}
	for _, c := range criteria {
		for _, w := range strings.Fields(c.Check + " " + c.Expect) {
			if uiExt[strings.ToLower(filepath.Ext(strings.Trim(w, "`'\",;()")))] || strings.Contains(w, "jsdom") || strings.Contains(w, "playwright") {
				return true
			}
		}
	}
	return false
}

// skillsFor names the skills a mode needs at this point. Debug: systematic-debugging.
// Build: brainstorming only while the design is open (no criteria and no recorded
// approval); UI skills (Build only) when a likely file or criterion touches UI files. Design:
// brainstorming and writing-plans.
func skillsFor(s *State, candidates []string) []string {
	var names []string
	switch s.Mode {
	case "debug":
		names = append(names, "systematic-debugging")
	case "build":
		// 0.3.5: a spec part never brainstorms: the spec, the design and the user's
		// answers are its design.
		if len(s.Criteria) == 0 && latestUserDecision(s) == nil && s.SpecRole != "part" {
			names = append(names, "brainstorming")
		}
	case "design":
		names = append(names, "brainstorming", "writing-plans")
	}
	// 0.3.5: a spec intake brainstorms and plans, once: until its design is recorded.
	if s.SpecRole == "intake" && s.SpecDesign == nil {
		names = append(names, "brainstorming", "writing-plans")
	}
	// M2.8: UI skills for Build only. A Debug restores behaviour; in the 0.2.7 runs the
	// design skills cost ~150 lines of reading and changed nothing.
	if s.Mode == "build" && touchesUI(candidates, s.Criteria) {
		names = append(names, "taste-skill", "web-design-guidelines")
	}
	return names
}

// skillRoots are the folders Antigravity loads skills from, in precedence order: the
// workspace, the user's config, then plugins. ~/.gemini/skills is the CLI's folder and
// is not visible to the App.
func skillRoots(root string) []string {
	roots := []string{filepath.Join(root, ".agents", "skills")}
	if home, err := os.UserHomeDir(); err == nil {
		cfg := filepath.Join(home, ".gemini", "config")
		roots = append(roots, filepath.Join(cfg, "skills"))
		plugins, _ := filepath.Glob(filepath.Join(cfg, "plugins", "*", "skills"))
		roots = append(roots, plugins...)
	}
	return roots
}

// skillPath finds name's SKILL.md as a regular file in a real directory (Antigravity
// doesn't follow symlinks), or "".
func skillPath(root, name string) string {
	for _, r := range skillRoots(root) {
		dir := filepath.Join(r, name)
		di, err := os.Lstat(dir)
		if err != nil || !di.IsDir() {
			continue
		}
		p := filepath.Join(dir, "SKILL.md")
		if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// skillsLine is the briefing line naming each needed skill's file.
func skillsLine(root string, names []string) string {
	if len(names) == 0 {
		return ""
	}
	var parts []string
	for _, n := range names {
		if p := skillPath(root, n); p != "" {
			parts = append(parts, n+" ("+p+")")
		} else {
			parts = append(parts, n+" (not installed: follow its practice yourself)")
		}
	}
	return "Skills for this step: " + strings.Join(parts, "; ") + ". Read only these files; don't browse for other skills."
}

// latestUserDecision is the newest decision recorded from the user's own words.
func latestUserDecision(s *State) *Note {
	for i := len(s.Notes) - 1; i >= 0; i-- {
		n := s.Notes[i]
		if n.Kind == "decision" && (n.Source == "user_chat" || n.Source == "user_cli" || n.Actor == "user") && n.Ref == "" {
			return &s.Notes[i]
		}
	}
	return nil
}

// recentOpen lists other open items touched in the last 7 days (at most 3) and counts
// the rest. M2.8: items waiting on the owner are named with the command that closes
// them (the Lead can't), and an open item whose request overlaps this one is pointed
// out first, so a repeat of earlier work continues that item instead of opening another.
func (e *Engine) recentOpen(pid, except, request string) string {
	items, _ := e.ListItems(pid)
	var shown, owner []string
	older, staleOwner := 0, 0
	similar := ""
	for _, it := range items {
		if it.Item == except || Terminal(it.Status) {
			continue
		}
		if similar == "" && request != "" && codemap.Overlap(request, it.Request) >= 2 {
			similar = fmt.Sprintf("This request looks like open item %s [%s/%s] %q.", it.Item, it.Mode, it.Status, clip(it.Request, 80))
			if it.Status == StReadyForReview {
				similar += fmt.Sprintf(" It is waiting for the owner's review: if it's the same problem, ask the user whether to accept it (`ship decide %s review-accept`) or cancel it (`ship decide %s cancel --reason …`) before doing the work again.", it.Item, it.Item)
			} else {
				similar += fmt.Sprintf(" If it's the same work, continue that item instead (ship_start item=%s) and record nothing here.", it.Item)
			}
		}
		if it.Status == StReadyForReview {
			// 0.3.1: an item that has waited more than 3 days is counted, not named, so the
			// same old item isn't raised at the start of every conversation.
			if e.Now().Sub(it.Updated) > 3*24*time.Hour {
				staleOwner++
				continue
			}
			owner = append(owner, fmt.Sprintf("%s (%s, %s)", it.Item, clip(it.Request, 50), it.Updated.Local().Format("02 Jan")))
			continue
		}
		if e.Now().Sub(it.Updated) > 7*24*time.Hour || len(shown) == 3 {
			older++
			continue
		}
		shown = append(shown, fmt.Sprintf("%s [%s/%s] %s", it.Item, it.Mode, it.Status, clip(it.Request, 60)))
	}
	var parts []string
	if similar != "" {
		parts = append(parts, similar)
	}
	if len(shown) > 0 {
		parts = append(parts, "Other open items (last 7 days): "+strings.Join(shown, "; ")+". If this request continues one, use ship_start with item=<id> instead.")
	}
	if len(owner) > 0 {
		parts = append(parts, fmt.Sprintf("Waiting for the owner's review: %s. Mention them to the user once: `ship decide <item> review-accept` closes one, `ship decide <item> cancel --reason …` drops it.", strings.Join(owner, "; ")))
	}
	if staleOwner > 0 {
		parts = append(parts, fmt.Sprintf("%d earlier item(s) still wait for the owner's review; don't raise them unless the user asks (`ship status --project` lists them; the owner closes one with `ship decide <item> review-accept` or `cancel --reason …`).", staleOwner))
	}
	if older > 0 {
		parts = append(parts, fmt.Sprintf("%d older open item(s) not shown (`ship status --project` lists them); ignore them unless the user asks.", older))
	}
	return strings.Join(parts, " ")
}

// candidatePaths returns the paths of a map result.
func candidatePaths(r codemap.Result) []string {
	var out []string
	for _, c := range r.Candidates {
		out = append(out, c.Path)
	}
	return out
}

func containsAny(list []string, xs ...string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return slices.Contains(xs, s) })
}
