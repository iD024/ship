package assets

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClaudePlugin(t *testing.T) {
	files := ClaudePlugin("0.4.0", "/s/bin/ship-x", "/s", false)
	skill := string(files["skills/ship/SKILL.md"])
	for _, want := range []string{"## In Claude Code", "send /ship:ship continue", "docs/ship/design.md", "`ship:ship-reviewer`", "ship_start"} {
		if !strings.Contains(skill, want) {
			t.Errorf("the skill lacks %q", want)
		}
	}
	builder, reviewer := string(files["agents/ship-builder.md"]), string(files["agents/ship-reviewer.md"])
	for _, want := range []string{"name: ship-builder\n", "tools: Read, Grep, Write, Edit\n", "model: inherit\n", "omitClaudeMd: true\n", "NO FILE"} {
		if !strings.Contains(builder, want) {
			t.Errorf("the Builder lacks %q:\n%s", want, builder)
		}
	}
	for name, text := range map[string]string{"builder": builder, "reviewer": reviewer} {
		for _, foreign := range []string{"__SHIP", "write_file", "read_file", "inheritMcp"} {
			if strings.Contains(text, foreign) {
				t.Errorf("the %s names %s", name, foreign)
			}
		}
	}
	for _, name := range []string{".claude-plugin/plugin.json", ".mcp.json", "hooks/hooks.json"} {
		if !json.Valid(files[name]) {
			t.Errorf("%s is not JSON:\n%s", name, files[name])
		}
	}
	if s := string(files["hooks/hooks.json"]); strings.Contains(s, "--allow-run") || !strings.Contains(string(ClaudePlugin("1", "b", "h", true)["hooks/hooks.json"]), "--allow-run") {
		t.Error("only allowRun lets ship_run go without a prompt")
	}
}

func TestClaudeWords(t *testing.T) {
	for in, want := range map[string]string{
		"send /ship continue.":            "send /ship:ship continue.",
		"`/ship`":                         "`/ship:ship`",
		"docs/ship/plan.json":             "docs/ship/plan.json",
		"/s/ship /ship:ship":              "/s/ship /ship:ship",
		"Invoke ship-reviewer with x":     "Invoke ship:ship-reviewer with x",
		"agents/ship-builder.md":          "agents/ship-builder.md",
		"ship:ship-builder, ship_review.": "ship:ship-builder, ship_review.",
	} {
		if got := ClaudeWords(in); got != want {
			t.Errorf("ClaudeWords(%q) = %q, want %q", in, got, want)
		}
	}
}
