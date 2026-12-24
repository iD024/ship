package mcp

import (
	"encoding/json"
	"flag"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/engine"
)

// The tool schemas are sent to the model on every turn. TestSchemaBudget keeps their
// size from creeping: it fails when a role's schemas, or one tool's, grow by more than
// 5% over testdata/schema_budget.json. Run `go test ./internal/mcp -run
// TestSchemaBudget -update-budget` after a deliberate change, and say why in the commit.

var updateBudget = flag.Bool("update-budget", false, "rewrite testdata/schema_budget.json")

const budgetFile = "testdata/schema_budget.json"

func schemaSizes(t *testing.T) map[string]int {
	t.Helper()
	sizes := map[string]int{}
	for _, tl := range tools() {
		b, err := json.Marshal(tl)
		if err != nil {
			t.Fatal(err)
		}
		name := tl["name"].(string)
		sizes[name] = len(b)
		role := "lead"
		if reviewerTools[name] {
			role = "reviewer"
		}
		sizes["total:"+role] += len(b)
	}
	for _, tl := range builderToolList() {
		b, err := json.Marshal(tl)
		if err != nil {
			t.Fatal(err)
		}
		sizes["builder:"+tl["name"].(string)] = len(b)
		sizes["total:builder"] += len(b)
	}
	return sizes
}

func TestSchemaBudget(t *testing.T) {
	sizes := schemaSizes(t)
	if *updateBudget {
		b, _ := json.MarshalIndent(sizes, "", "  ")
		if err := os.WriteFile(budgetFile, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(budgetFile)
	if err != nil {
		t.Fatalf("read %s: %v (run with -update-budget to create it)", budgetFile, err)
	}
	var golden map[string]int
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(sizes))
	for n := range sizes {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		g, ok := golden[n]
		if !ok {
			t.Errorf("%s (%d bytes) is not in %s: a new tool costs every turn; add it with -update-budget if it's deliberate", n, sizes[n], budgetFile)
			continue
		}
		if limit := g + g/20; sizes[n] > limit {
			t.Errorf("%s grew from %d to %d bytes (over 5%%); shorten it or update the budget deliberately", n, g, sizes[n])
		}
	}
}

var reCall = regexp.MustCompile(`\b(ship_[a-z_]+)\(`)

// callArgs finds every ship_x(...) call in text and returns its top-level argument
// names (the part before =, ? or a space).
func callArgs(text string) map[string][]string {
	out := map[string][]string{}
	for _, m := range reCall.FindAllStringSubmatchIndex(text, -1) {
		name := text[m[2]:m[3]]
		depth, start := 0, m[1]
		var args []string
		for i := m[1]; i < len(text); i++ {
			c := text[i]
			if c == '(' || c == '[' || c == '{' {
				depth++
			} else if (c == ')' || c == ']' || c == '}') && depth > 0 {
				depth--
			} else if c == ')' || c == ',' && depth == 0 {
				args = append(args, text[start:i])
				start = i + 1
				if c == ')' {
					break
				}
			}
		}
		for _, a := range args {
			a = strings.TrimSpace(a)
			if i := strings.IndexAny(a, "=? "); i >= 0 {
				a = a[:i]
			}
			if a != "" && a != "…" && a != "..." {
				out[name] = append(out[name], a)
			}
		}
		if _, ok := out[name]; !ok {
			out[name] = nil
		}
	}
	return out
}

func properties() map[string]map[string]bool {
	props := map[string]map[string]bool{}
	for _, tl := range tools() {
		p := map[string]bool{}
		for k := range tl["inputSchema"].(obj)["properties"].(obj) {
			p[k] = true
		}
		props[tl["name"].(string)] = p
	}
	return props
}

// TestCallCardsMatchTools checks that every call the skill, the Reviewer role and the
// packet footer show uses a tool and arguments the server really advertises, so the
// model can call from the card without reading the schema first.
func TestCallCardsMatchTools(t *testing.T) {
	skill := string(assets.Skill)
	i := strings.Index(skill, "## Call cards")
	if i < 0 {
		t.Fatal("SKILL.md has no ## Call cards section")
	}
	cards := skill[i:]
	if j := strings.Index(cards[3:], "\n## "); j >= 0 {
		cards = cards[:j+3]
	}
	props := properties()
	for _, want := range []string{"ship_start", "ship_record", "ship_run", "ship_review_request", "ship_finish", "ship_status"} {
		if !strings.Contains(cards, want+"(") {
			t.Errorf("call cards miss %s", want)
		}
	}
	sources := map[string]string{"SKILL.md": skill, "build steps": string(assets.Steps), "ship-reviewer.md": string(assets.Reviewer), "packet footer": engine.ReportInstructions}
	for src, text := range sources {
		for tool, args := range callArgs(text) {
			p, ok := props[tool]
			if !ok {
				t.Errorf("%s calls %s, which no server offers", src, tool)
				continue
			}
			for _, a := range args {
				if !p[a] {
					t.Errorf("%s calls %s with %q, which the schema doesn't have", src, tool, a)
				}
			}
		}
	}
}

func TestCallArgsParser(t *testing.T) {
	got := callArgs("x ship_report(packet, verdict, findings=[{severity, title}]) and ship_search(packet, path, lines={start, end}) and `ship_run(item, run_id)`; ship_status(project)")
	want := map[string][]string{"ship_report": {"packet", "verdict", "findings"}, "ship_search": {"packet", "path", "lines"}, "ship_run": {"item", "run_id"}, "ship_status": {"project"}}
	for k, v := range want {
		if strings.Join(got[k], ",") != strings.Join(v, ",") {
			t.Errorf("%s: got %v want %v", k, got[k], v)
		}
	}
}

// The Builder role and the task packet's header call only builder tools, with
// arguments the builder schema has.
func TestBuilderCallsMatchTools(t *testing.T) {
	props := map[string]map[string]bool{}
	for _, tl := range builderToolList() {
		p := map[string]bool{}
		for k := range tl["inputSchema"].(obj)["properties"].(obj) {
			p[k] = true
		}
		props[tl["name"].(string)] = p
	}
	for src, text := range map[string]string{"ship-builder.md": string(assets.Builder), "task packet": engine.TaskPacketHeader} {
		calls := callArgs(text)
		if len(calls) == 0 {
			t.Errorf("%s shows no calls", src)
		}
		for tool, args := range calls {
			p, ok := props[tool]
			if !ok {
				t.Errorf("%s calls %s, which the builder server doesn't offer", src, tool)
				continue
			}
			for _, a := range args {
				if !p[a] {
					t.Errorf("%s calls %s with %q, which the builder schema doesn't have", src, tool, a)
				}
			}
		}
	}
}

// The skill is read on every /ship start, and the steps on every start of a Build or Debug
// item.
func TestSkillSize(t *testing.T) {
	if n := len(assets.Skill); n > 5615 {
		t.Errorf("SKILL.md is %d bytes; keep it at 5615 bytes or less", n)
	}
	if n := len(assets.Steps); n > 1941 {
		t.Errorf("the Build and Debug steps are %d bytes; keep them at 1941 bytes or less", n)
	}
}
