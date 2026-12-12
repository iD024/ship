package mcp

import (
	"regexp"
	"strings"
	"testing"
)

// M3 Day 2: ship_record takes tasks over MCP, with the criteria, in one call.
func TestRecordTasksOverMCP(t *testing.T) {
	c := newClient(t)
	c.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t"}})
	r := repo(t)
	b := c.tool("ship_start", map[string]any{"project": r, "request": "two features", "mode": "build", "risk": "routine", "reason": "test"})
	item := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(b)
	out := c.tool("ship_record", map[string]any{"item": item, "kind": "criteria",
		"criteria": []any{
			map[string]any{"id": "AC1", "expect": "a", "check": "true"},
			map[string]any{"id": "AC2", "expect": "b", "check": "true"},
		},
		"tasks": []any{
			map[string]any{"id": "t1", "title": "First", "criteria": []any{"AC1"}, "writes": []any{"one.js", "one.test.js"}},
			map[string]any{"id": "t2", "title": "Second", "criteria": []any{"AC2"}, "writes": []any{"two.js", "two.test.js"}},
		}})
	for _, want := range []string{"Recorded criteria.", "- Wave 1: t1 First; t2 Second", "Crew: unavailable"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}
