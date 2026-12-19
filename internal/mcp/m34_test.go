package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 0.3.4: a spec goes in through ship_start(spec=…), the plan through ship_record(kind=spec).
func TestSpecIntakeAndPartOverMCP(t *testing.T) {
	c := newClient(t)
	c.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t"}})
	r := repo(t)
	if err := os.MkdirAll(filepath.Join(r, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	spec := "# App\nIntro.\n\n## Login\nUsers sign in. TBD: lockout rules.\n\n## Search\nFind things.\n"
	os.WriteFile(filepath.Join(r, "docs", "app.md"), []byte(spec), 0o644)
	os.WriteFile(filepath.Join(r, "docs", "notes.txt"), []byte("x"), 0o644)

	if out := c.tool("ship_start", map[string]any{"project": r, "spec": "docs/notes.txt"}); !strings.Contains(out, "must be a Markdown file") {
		t.Fatalf("refusal: %s", out)
	}
	if out := c.tool("ship_start", map[string]any{"project": r, "spec": "/etc/hostname.md"}); !strings.Contains(out, "Error:") {
		t.Fatalf("outside the project: %s", out)
	}
	b := c.tool("ship_start", map[string]any{"project": r, "spec": "docs/app.md"})
	item := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(b)
	for _, want := range []string{"answer / routine", "S2  ## Login  L4–6", "L5: Users sign in. TBD: lockout rules.", "ship_record(kind=spec"} {
		if !strings.Contains(b, want) {
			t.Fatalf("intake missing %q:\n%s", want, b)
		}
	}
	// A malformed part is refused with the exact format; nothing is recorded.
	bad := c.tool("ship_record", map[string]any{"item": item, "kind": "spec", "parts": []any{map[string]any{"id": "one", "title": "t", "goal": "g", "sections": []any{"S2"}}}})
	if !strings.Contains(bad, "Error:") || !strings.Contains(bad, "Format: Valid JSON") {
		t.Fatalf("refusal: %s", bad)
	}
	out := c.tool("ship_record", map[string]any{"item": item, "kind": "spec",
		"parts": []any{
			map[string]any{"id": "P1", "title": "Login", "goal": "Users sign in", "sections": []any{"S2"}, "accept": []any{"Users sign in"},
				"tasks": []any{map[string]any{"id": "T1", "title": "Login form", "writes": []any{"src/login.txt"},
					"criteria": []any{map[string]any{"id": "AC1", "expect": "signs in", "check": "true", "covers": []any{1}}}}}},
			map[string]any{"id": "P2", "title": "Search", "goal": "Find things", "sections": []any{"S3"}, "depends_on": []any{"P1"},
				"tasks": []any{map[string]any{"id": "T1", "title": "Search box", "writes": []any{"src/search.txt"},
					"criteria": []any{map[string]any{"id": "AC1", "expect": "finds", "check": "true"}}}}},
		},
		"constraints": []any{"plain text only"},
		"done_checks": []any{map[string]any{"name": "t", "command": "true"}},
		"context":     []any{"S1"},
		"questions":   []any{map[string]any{"id": "Q1", "text": "Lockout rules?", "line": 5, "assume": "5 tries, 15 minutes", "blocks": []any{"P1"}}},
	})
	if !strings.Contains(out, "Plan now: 2 parts, 1 questions, 1 context") || strings.Contains(out, "Still needed") || !strings.Contains(out, "kind=design") {
		t.Fatalf("record spec:\n%s", out)
	}
	if d := c.tool("ship_record", map[string]any{"item": item, "kind": "design", "text": "# Design\n\n## Stack\nText files."}); strings.Contains(d, "Error:") {
		t.Fatalf("design: %s", d)
	}
	if y := c.tool("ship_record", map[string]any{"item": item, "kind": "decision", "source": "user_chat", "text": "yes"}); strings.Contains(y, "Error:") {
		t.Fatalf("yes: %s", y)
	}
	fin := c.tool("ship_finish", map[string]any{"item": item, "summary": "planned"})
	if !strings.HasPrefix(fin, "SPEC PLANNED. docs/app.md: 2 parts, 1 questions.") || !strings.Contains(fin, "Next: call ship_next(project=") {
		t.Fatalf("finish:\n%s", fin)
	}
	// The next call starts P1 as a build item with its section.
	pb := c.tool("ship_start", map[string]any{"project": r, "spec": "docs/app.md"})
	part := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(pb)
	if part == item || !strings.Contains(pb, "build / routine") || !strings.Contains(pb, "Spec part P1 of docs/app.md") || !strings.Contains(pb, "Q1 (Lockout rules?): assumed 5 tries, 15 minutes") {
		t.Fatalf("part:\n%s", pb)
	}
	if list := c.tool("ship_status", map[string]any{"project": r}); !strings.Contains(list, "spec docs/app.md: 0/2 parts done; next P1") {
		t.Fatalf("status:\n%s", list)
	}
	// The schema lists the new inputs.
	tl := c.call("tools/list", map[string]any{})["result"].(map[string]any)["tools"].([]any)
	var schemas string
	for _, x := range tl {
		m := x.(map[string]any)
		if n := m["name"]; n == "ship_start" || n == "ship_record" {
			schemas += toJSON(m["inputSchema"])
		}
	}
	for _, f := range []string{`"spec"`, `"part"`, `"replan"`, `"parts"`, `"questions"`, `"context"`, `"constraints"`, `"done_checks"`, `"covers"`, `"consumes"`} {
		if !strings.Contains(schemas, f) {
			t.Fatalf("schema lacks %s", f)
		}
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
