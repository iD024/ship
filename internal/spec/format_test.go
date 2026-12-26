package spec

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/iD024/ship/internal/journey"
)

// The tool schema does not describe a spec plan, so Format is the only place the Lead learns
// its fields from. Its example is a valid plan, and it names every field the engine takes.
func TestFormatShowsEveryField(t *testing.T) {
	var p Plan
	d := json.NewDecoder(strings.NewReader(Format[strings.Index(Format, "{"):]))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		t.Fatalf("the example is not a plan: %v", err)
	}
	if len(p.Parts) != 1 || len(p.Parts[0].Tasks) != 1 || len(p.Parts[0].Tasks[0].Criteria) != 1 {
		t.Fatalf("the example shows no part with a task and a criterion: %+v", p)
	}
	for _, typ := range []any{Plan{}, Part{}, Task{}, TaskCriterion{}, SetupCmd{}, Question{}, DoneCheck{}, Gap{}, journey.App{}, journey.Journey{}} {
		rt := reflect.TypeOf(typ)
		for i := range rt.NumField() {
			name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
			if rt == reflect.TypeOf(Plan{}) && (name == "preset" || name == "assets") {
				continue // the engine's own
			}
			if !strings.Contains(Format, name) {
				t.Errorf("Format does not name %s.%s", rt.Name(), name)
			}
		}
	}
}
