package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Lines as Claude Code 2.1.358 writes them, shortened.
const claudeMain = `{"type":"queue-operation","timestamp":"2026-12-25T09:00:00Z"}
{"type":"user","cwd":"/w/shop","timestamp":"2026-12-25T09:00:01Z","message":{"content":"<command-message>ship:ship</command-message>\n<command-name>/ship:ship</command-name>\n<command-args>build from docs/x.md</command-args>"}}
{"type":"user","isMeta":true,"cwd":"/w/shop","timestamp":"2026-12-25T09:00:01Z","message":{"content":[{"type":"text","text":"the skill"}]}}
{"type":"assistant","cwd":"/w/shop","timestamp":"2026-12-25T09:00:02Z","message":{"id":"m1","content":[{"type":"text","text":"Here is the plan."}],"usage":{"input_tokens":10,"output_tokens":1,"cache_creation_input_tokens":50,"cache_read_input_tokens":1000}}}
{"type":"assistant","cwd":"/w/shop","timestamp":"2026-12-25T09:00:03Z","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Read","input":{}}],"usage":{"input_tokens":10,"output_tokens":20,"cache_creation_input_tokens":50,"cache_read_input_tokens":1000}}}
{"type":"user","cwd":"/w/shop","timestamp":"2026-12-25T09:00:04Z","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"yes, ship it"}]}}
{"type":"user","cwd":"/w/shop","timestamp":"2026-12-25T09:00:05Z","origin":{"kind":"task-notification"},"message":{"content":"<task-notification>done</task-notification>"}}
{"type":"user","isCompactSummary":true,"cwd":"/w/shop","timestamp":"2026-12-25T09:00:06Z","message":{"content":"The user said yes."}}
{"type":"user","cwd":"/w/shop","timestamp":"2026-12-25T09:00:07Z","message":{"content":"<local-command-stdout>x</local-command-stdout>"}}
{"type":"user","cwd":"/w/shop","timestamp":"2026-12-25T09:00:08Z","origin":{"kind":"human"},"message":{"content":[{"type":"image"},{"type":"text","text":" Q1 a, yes "}]}}
{"type":"attachment","cwd":"/w/shop","timestamp":"2026-12-25T09:00:08Z","attachment":{"type":"queued_command","prompt":"and be quick","commandMode":"prompt"}}
{"type":"attachment","cwd":"/w/shop","timestamp":"2026-12-25T09:00:08Z","attachment":{"type":"queued_command","prompt":"<task-notification>x</task-notification>","commandMode":"task-notification"}}
{"type":"assistant","cwd":"/w/shop","timestamp":"2026-12-25T09:00:09Z","message":{"id":"m2","content":[],"usage":{"input_tokens":5,"output_tokens":7,"cache_creation_input_tokens":0,"cache_read_input_tokens":1100}}}
`

func TestClaudeSaidKeepsOnlyWhatPeopleAndTheAgentWrote(t *testing.T) {
	var got []string
	for _, l := range strings.Split(claudeMain, "\n") {
		if s, ok := ClaudeSaid([]byte(l)); ok {
			who := "user"
			if s.Agent {
				who = "agent"
			}
			got = append(got, who+": "+s.Words)
		}
	}
	want := "user: /ship:ship build from docs/x.md|agent: Here is the plan.|user: Q1 a, yes|user: and be quick"
	if strings.Join(got, "|") != want {
		t.Fatalf("got %q", got)
	}
}

func TestClaudeConversations(t *testing.T) {
	dir := t.TempDir()
	write := func(p, s string) {
		t.Helper()
		p = filepath.Join(dir, "projects", p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("-w-shop/s1.jsonl", claudeMain)
	write("-w-shop/s1/subagents/agent-a1.jsonl", `{"type":"user","cwd":"/w/shop","timestamp":"2026-12-25T09:00:04Z","message":{"content":"Read it"}}
{"type":"assistant","timestamp":"2026-12-25T09:00:05Z","message":{"id":"b1","content":[],"usage":{"input_tokens":100,"output_tokens":9}}}`)
	write("-w-shop/s1/subagents/agent-a1.meta.json", `{"agentType":"ship:ship-builder","description":"build P1"}`)
	write("-w-shop-2/s2.jsonl", strings.ReplaceAll(claudeMain, "/w/shop", "/w/shop-2")) // another project
	write("-w-shop-web/s3.jsonl", strings.ReplaceAll(claudeMain, "/w/shop", "/w/shop/web"))

	at := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	got := claudeConversations(dir, "/w/shop", at.Add(-time.Minute), at.Add(time.Hour))
	if len(got) != 3 {
		t.Fatalf("found %d conversations: %+v", len(got), got)
	}
	byID := map[string]Conversation{}
	for _, c := range got {
		byID[c.ID] = c
	}
	// m1 is written twice and counts once, with its last numbers.
	if u := byID["s1"].Usage; u.Input != 65 || u.Output != 27 || u.CacheRead != 2100 || u.Rows != 2 {
		t.Errorf("usage = %+v", u)
	}
	if b := byID["agent-a1"]; b.Parent != "s1" || b.Agent != "ship-builder" || b.Title != "build P1" || b.Usage.Input != 100 {
		t.Errorf("builder = %+v", b)
	}
	if got := claudeConversations(dir, "/w/shop", at.Add(3*time.Hour), at.Add(4*time.Hour)); len(got) != 0 {
		t.Errorf("a conversation of another time was returned: %+v", got)
	}
}
