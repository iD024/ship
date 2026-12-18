package mcp

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/spec"
)

// 0.3.5 fix: Antigravity's call_mcp_tool turns each element of an array whose items are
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

// jsonFields lists a struct's JSON field names.
func jsonFields(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func propNames(s obj) []string {
	var out []string
	for k := range s["properties"].(obj) {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// The spec schemas name exactly the fields the engine decodes (it refuses unknown ones),
// so the schema and spec.Part / spec.Task / spec.TaskCriterion / spec.Question /
// spec.DoneCheck can't drift apart.
func TestM35SpecSchemasMatchEngineTypes(t *testing.T) {
	var rec obj
	for _, tl := range tools() {
		if tl["name"] == "ship_record" {
			rec = tl["inputSchema"].(obj)["properties"].(obj)
		}
	}
	items := func(s obj) obj { return s["items"].(obj) }
	part := items(rec["parts"].(obj))
	task := items(part["properties"].(obj)["tasks"].(obj))
	crit := items(task["properties"].(obj)["criteria"].(obj))
	cases := []struct {
		name   string
		schema obj
		typ    reflect.Type
	}{
		{"parts", part, reflect.TypeOf(spec.Part{})},
		{"parts.tasks", task, reflect.TypeOf(spec.Task{})},
		{"parts.tasks.criteria", crit, reflect.TypeOf(spec.TaskCriterion{})},
		{"questions", items(rec["questions"].(obj)), reflect.TypeOf(spec.Question{})},
		{"done_checks", items(rec["done_checks"].(obj)), reflect.TypeOf(spec.DoneCheck{})},
		{"gaps", items(rec["gaps"].(obj)), reflect.TypeOf(spec.Gap{})},
		{"parts.setup", items(part["properties"].(obj)["setup"].(obj)), reflect.TypeOf(spec.SetupCmd{})},
		{"parts.tasks.pre", items(task["properties"].(obj)["pre"].(obj)), reflect.TypeOf(spec.SetupCmd{})},
	}
	for _, c := range cases {
		if got, want := propNames(c.schema), jsonFields(c.typ); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: schema properties %v, engine fields %v", c.name, got, want)
		}
	}
}
