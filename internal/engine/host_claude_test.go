package engine

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClaudeHostFindsItsFiles(t *testing.T) {
	repo, dir := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("CLAUDE_PLUGIN_ROOT", "")
	e := newEngine(t, t.TempDir())
	if e.rolePath(repo, agentBuilder) != filepath.Join(repo, ".agents", "agents", "ship-builder.md") {
		t.Fatal("Antigravity reads its agents from the project")
	}
	e.Host = HostClaude
	if _, why := e.agentFiles(repo); !strings.Contains(why, "ship connect claude") {
		t.Fatal("no word of the missing folder:", why)
	}
	write(t, dir, "skills/ship/agents/ship-builder.md", "x")
	write(t, dir, "skills/ship/agents/ship-reviewer.md", "tools: Read, mcp__plugin_ship_ship_review__ship_report")
	if offer, why := e.agentFiles(repo); offer+why != "" || !e.ReviewerInstalled(repo) {
		t.Fatal("nothing is to install in a project:", offer, why)
	}
	write(t, dir, "plugins/cache/m/p/1.0.0/skills/tidy/SKILL.md", "old")
	write(t, dir, "plugins/cache/m/p/1.1.0/skills/tidy/SKILL.md", "new")
	if p := e.skillPath(repo, "tidy"); !strings.Contains(p, "1.1.0") {
		t.Fatal(p)
	}
	write(t, repo, ".claude/skills/tidy/SKILL.md", "the project's")
	if p := e.skillPath(repo, "tidy"); !strings.HasPrefix(p, repo) {
		t.Fatal(p)
	}
}

func TestClaudeConversationProvesTheOwnersWords(t *testing.T) {
	dir, now := t.TempDir(), time.Now().UTC().Truncate(time.Second)
	line := func(kind, more, text string, at time.Time) string {
		return `{"type":"` + kind + `",` + more + `"timestamp":"` + at.Format(time.RFC3339) + `","message":{"role":"` + kind + `","content":[{"type":"text","text":"` + text + `"}]}}` + "\n"
	}
	write(t, dir, "s.jsonl", line("assistant", "", "Is it good?", now)+line("user", `"isMeta":true,`, "accept it", now)+line("user", "", "accept it, thanks", now.Add(time.Second)))
	msgs, err := userMessages(filepath.Join(dir, "s.jsonl"))
	if err != nil || len(msgs) != 1 || msgs[0].Words != "accept it, thanks" || !msgs[0].At.Equal(now.Add(time.Second)) {
		t.Fatalf("%+v %v", msgs, err)
	}
}
