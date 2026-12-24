package mcp

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/engine"
)

var reToolName = regexp.MustCompile(`\bship_[a-z_]+\b`)

// notTools are ship_ words that name something else: the servers, the guard hook and a doctor check.
var notTools = []string{"ship_build", "ship_review", "ship_guard", "ship_review_server"}

func listed(actor string) []string {
	var out []string
	for _, tl := range (&Server{E: &engine.Engine{Actor: actor}}).tools() {
		out = append(out, tl["name"].(string))
	}
	return out
}

// unlisted are the tools text names that are not in any of lists.
func unlisted(text string, lists ...[]string) []string {
	var out []string
	for _, n := range reToolName.FindAllString(text, -1) {
		if !slices.Contains(notTools, n) && !slices.Contains(slices.Concat(lists...), n) {
			out = append(out, n)
		}
	}
	return out
}

// An agent can call only the tools its server lists. A text that names another one sends
// it to a dead end, as "start the crew: ship_wave" did after 0.3.6 stopped listing it.
func TestAgentTextNamesOnlyListedTools(t *testing.T) {
	lead, builder, reviewer := listed("lead"), listed(engine.ActorBuilder), listed(engine.ActorReviewer)
	toolText := func(ts []obj) string { return toJSON(ts) }
	for _, c := range []struct {
		name, text string
		lists      [][]string
	}{
		// The skill says what a subagent calls, the Reviewer's file what the Lead calls.
		{"skill", string(assets.Skill), [][]string{lead, {"ship_report"}}},
		{"ship-builder", string(assets.Builder), [][]string{builder}},
		{"ship-builder-lite", string(assets.BuilderLite), [][]string{builder}},
		{"build steps", string(assets.Steps), [][]string{lead}},
		{"planning steps", string(assets.PlanSteps), [][]string{lead}},
		{"builder brief", string(assets.Brief), [][]string{builder}},
		{"UI brief", string(assets.UIBrief), [][]string{builder}},
		{"task packet", engine.TaskPacketHeader, [][]string{builder}},
		{"ship-reviewer", string(assets.Reviewer), [][]string{reviewer, {"ship_review_request"}}},
		{"the Lead's tools", toolText((&Server{E: &engine.Engine{Actor: "lead"}}).tools()), [][]string{lead}},
		{"the Builder's tools", toolText(builderToolList()), [][]string{builder}},
		{"the Reviewer's tools", toolText((&Server{E: &engine.Engine{Actor: engine.ActorReviewer}}).tools()), [][]string{reviewer}},
	} {
		if c.text == "" {
			t.Errorf("%s: no text", c.name)
		}
		if bad := unlisted(c.text, c.lists...); len(bad) > 0 {
			t.Errorf("%s names %v, which its reader can't call", c.name, bad)
		}
	}

	// Every sentence in the source: briefings, Next lines, refusals. A bare name may also be
	// a tool of 0.2.0 that is still served, and diagnose reads the logs of every version.
	served := []string{"ship_handoff", "ship_run_wait", "ship_doctor"}
	files := 0
	for _, dir := range []string{"..", "../../cmd"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			files++
			set := token.NewFileSet()
			f, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				if reToolName.FindString(s) == s && (slices.Contains(served, s) || strings.Contains(path, "diagnose")) {
					return true
				}
				if bad := unlisted(s, lead, builder, reviewer); len(bad) > 0 {
					t.Errorf("%s names %v, which no server lists: %.120q", set.Position(lit.Pos()), bad, s)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 50 {
		t.Fatalf("read only %d source files", files)
	}
}
