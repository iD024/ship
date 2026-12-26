package engine

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iD024/ship/internal/connect"
	"github.com/iD024/ship/internal/host"
)

// What the engine does otherwise in Claude Code: SHIP's agents and hooks lie in a folder of
// the owner's, not in the project, and other skills lie elsewhere.

// claudeFolder is SHIP's own folder, which Claude Code names to a plugin's processes.
func claudeFolder() string {
	return cmp.Or(os.Getenv("CLAUDE_PLUGIN_ROOT"), filepath.Join(host.ClaudeDir(), "skills", "ship"))
}

// rolePath is the file of SHIP's agent name for the host this engine works in.
func (e *Engine) rolePath(root, name string) string {
	if e.Host == HostClaude {
		return filepath.Join(claudeFolder(), "agents", name+".md")
	}
	return filepath.Join(root, ".agents", "agents", name+".md")
}

// claudeSkillPath finds name's SKILL.md where Claude Code loads skills from: the project, the
// owner's folder, then plugins, the newest first. Claude Code follows links.
func claudeSkillPath(root, name string) string {
	dir := host.ClaudeDir()
	plugins, _ := filepath.Glob(filepath.Join(dir, "plugins", "cache", "*", "*", "*", "skills"))
	slices.Reverse(plugins)
	for _, r := range append([]string{filepath.Join(root, ".claude", "skills"), filepath.Join(dir, "skills")}, plugins...) {
		p := filepath.Join(r, name, "SKILL.md")
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func hostNames(convs []host.Conversation) string {
	var out []string
	for _, h := range []struct {
		name   string
		claude bool
	}{{"Antigravity", false}, {"Claude Code", true}} {
		if slices.ContainsFunc(convs, func(c host.Conversation) bool { return c.Claude == h.claude }) {
			out = append(out, h.name)
		}
	}
	return strings.Join(out, " and ")
}

// doctorClaude is Doctor's line about SHIP in Claude Code, for who connected it there.
func (e *Engine) doctorClaude(b *strings.Builder) {
	m, err := connect.LoadClaude(e.Home)
	switch {
	case err != nil:
		b.WriteString("[WARN] " + err.Error() + "\n")
	case m == nil:
	case pinnedVersion(filepath.Join(m.Dir, ".mcp.json")) == "":
		b.WriteString("[WARN] Claude Code: SHIP's folder " + m.Dir + " is gone or changed. Fix (run it yourself): ship connect claude\n")
	case pinnedVersion(filepath.Join(m.Dir, ".mcp.json")) != Version:
		b.WriteString("[WARN] Claude Code runs SHIP " + pinnedVersion(filepath.Join(m.Dir, ".mcp.json")) + ", this is " + Version + ". Fix (run it yourself): ship connect claude\n")
	default:
		b.WriteString("[ok  ] Claude Code: SHIP " + Version + " in " + m.Dir + "; start it with /ship:ship\n")
	}
}
