package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iD024/ship/internal/fsx"
)

// Claude Code keeps each conversation as projects/<folder>/<session>.jsonl, one JSON object
// per line, and those of its subagents in <session>/subagents/agent-<id>.jsonl, each with a
// .meta.json that names the agent.

// ClaudeDir is Claude Code's own folder, or "" without a home directory.
func ClaudeDir() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude")
}

type claudeLine struct {
	Type             string
	IsMeta           bool // written by Claude Code, such as a skill's text
	IsCompactSummary bool
	Cwd              string
	Timestamp        time.Time
	Origin           struct{ Kind string }
	Attachment       struct { // queued_command: what the user typed while the agent worked
		Type, CommandMode string
		Prompt            json.RawMessage
	}
	Message struct {
		ID      string
		Content json.RawMessage
		Usage   *struct {
			Input      int `json:"input_tokens"`
			Output     int `json:"output_tokens"`
			CacheWrite int `json:"cache_creation_input_tokens"`
			CacheRead  int `json:"cache_read_input_tokens"`
			Details    struct {
				Thinking int `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
		}
	}
}

// Said is one message of a conversation: the user's, or (Agent) the agent's text.
type Said struct {
	At    time.Time
	Words string
	Agent bool
}

var reCommand = regexp.MustCompile(`(?s)<command-name>(.*?)</command-name>(?:.*?<command-args>(.*?)</command-args>)?`)

// ClaudeSaid reads one line of a Claude Code conversation. ok is false for everything that
// neither the user typed nor the agent wrote as text: tool results, reminders, notices of
// finished subagents, summaries.
func ClaudeSaid(line []byte) (s Said, ok bool) {
	var l claudeLine
	if json.Unmarshal(line, &l) != nil || l.Timestamp.IsZero() || l.IsMeta || l.IsCompactSummary {
		return s, false
	}
	if a := l.Attachment; l.Type == "attachment" && a.Type == "queued_command" && a.CommandMode == "prompt" {
		l.Type, l.Message.Content = "user", a.Prompt
	}
	s = Said{At: l.Timestamp, Agent: l.Type == "assistant"}
	if !s.Agent && (l.Type != "user" || l.Origin.Kind != "" && l.Origin.Kind != "human") {
		return s, false
	}
	var blocks []struct{ Type, Text string }
	if json.Unmarshal(l.Message.Content, &s.Words) != nil {
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			return s, false
		}
		var texts []string
		for _, b := range blocks {
			switch b.Type {
			case "text":
				texts = append(texts, b.Text)
			case "tool_result":
				return s, false
			}
		}
		s.Words = strings.Join(texts, "\n")
	}
	if !s.Agent {
		if m := reCommand.FindStringSubmatch(s.Words); m != nil {
			s.Words = m[1] + " " + m[2]
		} else if strings.HasPrefix(s.Words, "<local-command-") || strings.HasPrefix(s.Words, "<bash-") {
			return s, false
		}
	}
	s.Words = strings.TrimSpace(s.Words)
	return s, s.Words != ""
}

var reNotAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// claudeConversations returns Claude Code's conversations in root, or a folder below it, that
// were created between from (less an hour) and to.
func claudeConversations(dir, root string, from, to time.Time) []Conversation {
	if dir == "" {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(dir, "projects", reNotAlnum.ReplaceAllString(filepath.Clean(root), "-")+"*", "*.jsonl"))
	var out []Conversation
	for _, f := range files {
		fi, err := os.Stat(f)
		if err != nil || fi.ModTime().Before(from) {
			continue
		}
		c := claudeConversation(f)
		if rel, err := filepath.Rel(root, c.Workspace); err != nil || !filepath.IsLocal(rel) || c.Created.Before(from.Add(-createdSlop)) || c.Created.After(to) {
			continue
		}
		c.ID = strings.TrimSuffix(filepath.Base(f), ".jsonl")
		out = append(out, c)
		subs, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(f, ".jsonl"), "subagents", "agent-*.jsonl"))
		for _, sf := range subs {
			s := claudeConversation(sf)
			s.ID, s.Parent = strings.TrimSuffix(filepath.Base(sf), ".jsonl"), c.ID
			var meta struct{ AgentType, Description string }
			if b, err := os.ReadFile(strings.TrimSuffix(sf, ".jsonl") + ".meta.json"); err == nil {
				_ = json.Unmarshal(b, &meta)
			}
			s.Agent, s.Title = strings.TrimPrefix(meta.AgentType, "ship:"), meta.Description
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Conversation) int { return a.Created.Compare(b.Created) })
	return out
}

// claudeConversation reads one file. A reply is written as several lines that repeat its
// usage, so the last line of each reply counts.
func claudeConversation(path string) Conversation {
	c := Conversation{Path: path, Claude: true}
	replies := map[string]Usage{}
	fsx.JSONLines(path, func(b []byte) {
		var l claudeLine
		if json.Unmarshal(b, &l) != nil {
			return
		}
		if c.Created.IsZero() {
			c.Created = l.Timestamp
		}
		if c.Workspace == "" {
			c.Workspace = l.Cwd
		}
		if u := l.Message.Usage; l.Type == "assistant" && u != nil {
			replies[l.Message.ID] = Usage{Input: u.Input + u.CacheWrite, Output: u.Output, CacheWrite: u.CacheWrite, CacheRead: u.CacheRead,
				Thinking: u.Details.Thinking, Response: u.Output - u.Details.Thinking, Rows: 1}
		}
	})
	for _, u := range replies {
		c.Usage.Add(u)
	}
	return c
}
