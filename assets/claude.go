package assets

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"regexp"
	"strings"
)

// The Claude Code plugin that `ship connect claude` writes. The skill and the agents' texts
// are the ones Antigravity gets; only what Claude Code names differently is changed here.

//go:embed claude/section.md
var claudeSection []byte

// claudeTools are the tools Claude Code's hook is asked about: those that run commands or
// write files, and SHIP's own.
const claudeTools = `^(Bash|PowerShell|Write|Edit|NotebookEdit|mcp__plugin_ship_ship.*)$`

// ClaudePlugin returns the plugin's files by their path in its folder. allowRun lets ship_run
// go without Claude Code's own permission prompt.
func ClaudePlugin(version, binary, home string, allowRun bool) map[string][]byte {
	server := func(role string) map[string]any {
		return map[string]any{"command": binary, "args": []string{"mcp", "--host", "claude", "--role", role, "--home", home}}
	}
	hook := func(event, matcher string) []any {
		args := []string{"hook", "--host", "claude", "--home", home}
		if allowRun {
			args = append(args, "--allow-run")
		}
		h := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": binary, "args": append(args, event), "timeout": 5}}}
		if matcher != "" {
			h["matcher"] = matcher
		}
		return []any{h}
	}
	return map[string][]byte{
		".claude-plugin/plugin.json": claudeJSON(map[string]any{
			"name": "ship", "version": version, "license": "MIT",
			"description": "An engineering workflow with recorded proof: plans, Builders, checks and handoffs",
			"author":      map[string]string{"name": "iD024", "url": "https://github.com/iD024/ship"},
		}),
		".mcp.json": claudeJSON(map[string]any{"mcpServers": map[string]any{"ship": server("lead"), "ship_review": server("reviewer")}}),
		"hooks/hooks.json": claudeJSON(map[string]any{"hooks": map[string]any{
			"PreToolUse": hook("PreToolUse", claudeTools), "UserPromptSubmit": hook("UserPromptSubmit", ""), "Stop": hook("Stop", ""),
		}}),
		"skills/ship/SKILL.md":    claudeSkill(),
		"agents/ship-builder.md":  claudeAgent(Builder, binary, "Read, Grep, Write, Edit"),
		"agents/ship-reviewer.md": claudeAgent(Reviewer, binary, "Read, mcp__plugin_ship_ship_review__ship_packet, mcp__plugin_ship_ship_review__ship_search, mcp__plugin_ship_ship_review__ship_report"),
	}
}

func claudeJSON(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return b.Bytes()
}

// claudeSkill is the skill with the section on Claude Code before its rules.
func claudeSkill() []byte {
	return []byte(ClaudeWords(strings.Replace(string(Skill), "## Rules\n", string(claudeSection)+"\n## Rules\n", 1)))
}

var (
	reShipCommand = regexp.MustCompile("(^|[\\s`\"(])/ship([\\s`\",.;)]|$)")
	reShipAgent   = regexp.MustCompile("(^|[\\s`\"(])(ship-(?:reviewer|builder))\\b")
)

// ClaudeWords gives a text of SHIP's the names Claude Code uses: a plugin's command and
// agents carry the plugin's name, and Claude Code's own /ship opens pull requests.
func ClaudeWords(s string) string {
	return reShipAgent.ReplaceAllString(reShipCommand.ReplaceAllString(s, "${1}/ship:ship${2}"), "${1}ship:${2}")
}

// claudeAgent is an agent file for Claude Code: the same name, description and text, with
// its own list of tools and none of the owner's CLAUDE.md files.
func claudeAgent(agent []byte, binary, tools string) []byte {
	parts := strings.SplitN(string(agent), "---\n", 3)
	var head []string
	for _, l := range strings.Split(parts[1], "\n") {
		if strings.HasPrefix(l, "name:") || strings.HasPrefix(l, "description:") {
			head = append(head, l)
		}
	}
	body := strings.NewReplacer("only read_file, write_file and edit_file", "only Read, Grep, Write and Edit", "read_file", "Read").Replace(parts[2])
	body, _, _ = strings.Cut(body, "\n<!-- installed by")
	return []byte("---\n" + strings.Join(head, "\n") + "\ntools: " + tools + "\nmodel: inherit\nomitClaudeMd: true\n---\n" + strings.TrimRight(body, "\n") + "\n\n<!-- installed by " + binary + " -->\n")
}
