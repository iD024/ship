package mcp

import (
	"strings"
	"testing"

	"github.com/iD024/ship/internal/engine"
)

func TestM36RecordAdvertisesFile(t *testing.T) {
	for _, tl := range tools() {
		if tl["name"] != "ship_record" {
			continue
		}
		if _, ok := tl["inputSchema"].(obj)["properties"].(obj)["file"]; !ok {
			t.Fatal("ship_record has no file property")
		}
		if n := schemaSizes(t)["ship_record"]; n > 1800 {
			t.Fatalf("ship_record is %d bytes, want <= 1800", n)
		}
		return
	}
	t.Fatal("no ship_record tool")
}

func leadToolNames(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, tl := range (&Server{E: engine.New(t.TempDir(), "lead")}).tools() {
		names = append(names, tl["name"].(string))
	}
	return names
}

func TestM36ShipNextListedShipWaveNot(t *testing.T) {
	names := strings.Join(leadToolNames(t), ",")
	if !strings.Contains(","+names+",", ",ship_next,") {
		t.Fatalf("ship_next not in the Lead's tools: %s", names)
	}
	if strings.Contains(names, "ship_wave") {
		t.Fatalf("ship_wave still listed: %s", names)
	}
	for _, tl := range tools() {
		if tl["name"] != "ship_next" {
			continue
		}
		p := tl["inputSchema"].(obj)["properties"].(obj)
		for _, k := range []string{"project", "spec", "run", "wait_s", "done"} {
			if _, ok := p[k]; !ok {
				t.Errorf("ship_next has no %s", k)
			}
		}
	}
}

// 0.3.11 removed ship_wave: ship_next is the only thing that drives Builders.
func TestShipWaveIsGone(t *testing.T) {
	c := newClient(t)
	if out := c.tool("ship_wave", map[string]any{"item": "it_01J00000000000000000"}); !strings.Contains(out, "unknown tool") {
		t.Fatalf("ship_wave: %s", out)
	}
}

func TestM36ShipNextDispatchesAndIsCompact(t *testing.T) {
	c := newClient(t)
	out := c.tool("ship_next", map[string]any{"project": repo(t)})
	if !strings.Contains(out, "no planned spec") {
		t.Fatalf("ship_next did not reach Next: %s", out)
	}
	s := nextText(engine.NextResult{Run: "r1", Step: "s", Action: "wait", Say: "x"})
	if strings.ContainsAny(s, "\n\t") || strings.Contains(s, ": ") || !strings.Contains(s, `"action":"wait"`) {
		t.Fatalf("not compact JSON: %q", s)
	}
}
