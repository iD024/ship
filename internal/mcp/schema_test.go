package mcp

import (
	"testing"
)

// Antigravity's call_mcp_tool turns each element of an array whose items are
// `{type: object}` without properties into `true`, so ship_record(kind=spec) failed with
// "cannot unmarshal bool into spec.Part". Every object in every tool schema, at any
// depth, must name its properties, and every array must type its items.
func walkSchema(t *testing.T, where string, s obj) {
	t.Helper()
	switch s["type"] {
	case "array":
		items, ok := s["items"].(obj)
		if !ok {
			t.Errorf("%s: array without typed items", where)
			return
		}
		walkSchema(t, where+"[]", items)
	case "object":
		props, ok := s["properties"].(obj)
		if !ok || len(props) == 0 {
			t.Errorf("%s: object without properties (clients turn it into true)", where)
			return
		}
		for k, v := range props {
			p, ok := v.(obj)
			if !ok {
				t.Errorf("%s.%s: not a schema", where, k)
				continue
			}
			walkSchema(t, where+"."+k, p)
		}
	case "string", "boolean", "integer", "number":
	default:
		t.Errorf("%s: missing or unknown type %v", where, s["type"])
	}
}

func TestM35EveryArrayParamHasTypedItems(t *testing.T) {
	all := append(tools(), builderToolList()...)
	for _, tl := range all {
		walkSchema(t, tl["name"].(string), tl["inputSchema"].(obj))
	}
}

// What only a spec plan uses goes through file=: ship_record's schema is sent with every
// call of every conversation, and a spec plan is written once. spec.Format describes them
// (TestFormatShowsEveryField).
func TestRecordSchemaLeavesSpecPlansToTheFile(t *testing.T) {
	p := properties()["ship_record"]
	for _, f := range []string{"parts", "questions", "gaps", "done_checks", "constraints", "context", "manual"} {
		if p[f] {
			t.Errorf("ship_record's schema still has %s", f)
		}
	}
	for _, f := range []string{"file", "criteria", "tasks", "steps", "text", "ref"} {
		if !p[f] {
			t.Errorf("ship_record's schema lost %s", f)
		}
	}
}
