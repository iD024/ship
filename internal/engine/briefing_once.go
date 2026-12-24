package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iD024/ship/assets"
	"github.com/iD024/ship/internal/fsx"
	"github.com/iD024/ship/internal/policy"
)

// Briefing lines that don't change within a conversation (Guard, Adapters, the
// done checks, the review-off notice) print in full on the first briefing of an MCP
// session, then only when their text changes. The CLI always prints in full. The App keeps
// one session for several conversations, so nothing an agent can't work without goes here.

// quietKeys maps a briefing line's prefix to its key in the session's state file.
var quietKeys = []struct{ prefix, key, name string }{
	{"Guard:", "guard", "Guard"},
	{"Adapters: ", "adapters", "Adapters"},
	{"Done checks", "done", "Done checks"},
	{"Review: off", "review_off", "review"},
	{"Review: ", "review", "Review"}, // 0.3.9
	{"Ledger:", "ledger", "Ledger"},  // 0.3.9
}

func (e *Engine) briefing(s *State, c policy.Charter, snap string, extra []string) string {
	return e.quietBriefing(RenderBriefing(s, c, snap, extra))
}

func (e *Engine) sessionFile() string {
	if e.Actor == "user" || e.Session == "" || e.Home == "" {
		return ""
	}
	return filepath.Join(e.Home, "sessions", e.Session+".json")
}

// pruneSessions removes session state files untouched for 7 days, so the store doesn't
// collect one file per MCP process forever. Errors are ignored.
func pruneSessions(dir string) {
	m, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, p := range m {
		if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) > 7*24*time.Hour {
			_ = os.Remove(p)
		}
	}
}

// readSeen is what this conversation was shown already: key -> hash of the text.
func readSeen(path string) map[string]string {
	seen := map[string]string{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &seen)
	}
	return seen
}

func writeSeen(path string, seen map[string]string) {
	if _, err := os.Stat(path); err != nil {
		pruneSessions(filepath.Dir(path)) // a new session: drop week-old ones
	}
	if b, err := json.Marshal(seen); err == nil {
		_ = fsx.WriteFileAtomic(path, b, 0o600)
	}
}

func seenHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// buildSteps are the steps of a Build or Debug item. ship_next leads the parts of a spec, so
// they have none.
func buildSteps(st *State) string {
	if st.SpecRole != "" || st.Mode != "build" && st.Mode != "debug" {
		return ""
	}
	return strings.TrimRight(string(assets.Steps), "\n")
}

func (e *Engine) quietBriefing(text string) string {
	path := e.sessionFile()
	if path == "" {
		return text
	}
	seen := readSeen(path)
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	var omitted []string
	at := -1
	changed := false
	for _, ln := range lines {
		key, name := "", ""
		for _, k := range quietKeys {
			if strings.HasPrefix(ln, k.prefix) {
				key, name = k.key, k.name
				break
			}
		}
		if key == "" {
			out = append(out, ln)
			continue
		}
		h := seenHash(ln)
		if seen[key] == h {
			if at < 0 {
				at = len(out)
				out = append(out, "")
			}
			omitted = append(omitted, name)
			continue
		}
		seen[key] = h
		changed = true
		out = append(out, ln)
	}
	if changed {
		writeSeen(path, seen)
	}
	if at >= 0 {
		out[at] = "(Unchanged since earlier in this session: " + strings.Join(omitted, ", ") + ".)"
	}
	return strings.Join(out, "\n")
}
