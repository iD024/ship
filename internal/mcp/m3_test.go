package mcp

import (
	"github.com/iD024/ship/internal/engine"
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

// M3 Day 4: the builder server lists only its own tools and refuses everything else.
func TestBuilderRoleServer(t *testing.T) {
	c := newClientAs(t, engine.ActorBuilder)
	init := c.call("initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if info := init["result"].(map[string]any)["serverInfo"].(map[string]any); info["name"] != "ship_build" {
		t.Fatalf("server name %v", info["name"])
	}
	list := c.call("tools/list", map[string]any{})["result"].(map[string]any)["tools"].([]any)
	var names []string
	for _, x := range list {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "ship_packet,ship_write,ship_edit,ship_run,ship_report" {
		t.Fatalf("builder tools %v", names)
	}
	for name, want := range map[string]string{"ship_start": "builder server offers only", "ship_search": "builder server offers only"} {
		if out := c.tool(name, map[string]any{"project": t.TempDir()}); !strings.Contains(out, want) {
			t.Fatalf("%s: %s", name, out)
		}
	}
	if out := c.tool("ship_packet", map[string]any{"packet": "pk_01J00000000000000000"}); !strings.Contains(out, "is a review packet") {
		t.Fatalf("review packet on the builder server: %s", out)
	}
	// The reviewer server refuses a task packet.
	r := newClientAs(t, engine.ActorReviewer)
	if out := r.tool("ship_packet", map[string]any{"packet": "tk_01J00000000000000000"}); !strings.Contains(out, "ship-builder") {
		t.Fatalf("task packet on the reviewer server: %s", out)
	}
}

// M3 Day 6: ship_wave is on the Lead's server; a plan that doesn't qualify is refused
// with the reason, and the Lead builds solo.
func TestWaveOverMCP(t *testing.T) {
	c := newClient(t)
	c.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t"}})
	r := repo(t)
	b := c.tool("ship_start", map[string]any{"project": r, "request": "two features", "mode": "build", "risk": "routine", "reason": "test"})
	item := regexp.MustCompile(`it_[0-9A-Z]{20}`).FindString(b)
	if out := c.tool("ship_wave", map[string]any{"item": item}); !strings.Contains(out, "no task plan") {
		t.Fatalf("no plan: %s", out)
	}
	c.tool("ship_record", map[string]any{"item": item, "kind": "criteria",
		"criteria": []any{map[string]any{"id": "AC1", "expect": "a", "check": "true"}, map[string]any{"id": "AC2", "expect": "b", "check": "true"}},
		"tasks": []any{
			map[string]any{"id": "t1", "title": "First", "criteria": []any{"AC1"}, "writes": []any{"one.js", "one.test.js"}},
			map[string]any{"id": "t2", "title": "Second", "criteria": []any{"AC2"}, "writes": []any{"two.js", "two.test.js"}},
		}})
	if out := c.tool("ship_wave", map[string]any{"item": item}); !strings.Contains(out, "doesn't run as a crew (the Builder role isn't installed") {
		t.Fatalf("not a crew: %s", out)
	}
}
