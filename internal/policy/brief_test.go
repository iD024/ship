package policy

import "testing"

func TestM35BriefDefaultsOn(t *testing.T) {
	c, err := Parse([]byte(`{"schema":"ship.charter/1"}`))
	if err != nil || !c.BriefOn() {
		t.Fatalf("absent brief is on: %v %v", c.Brief, err)
	}
	c, _ = Parse([]byte(`{"schema":"ship.charter/1","brief":"off"}`))
	if c.BriefOn() {
		t.Error("brief off stays off")
	}
}

func TestM35NonStringBriefReview(t *testing.T) {
	for _, k := range []string{"brief", "review"} {
		_, err := Parse([]byte(`{"schema":"ship.charter/1","` + k + `":true}`))
		want := `.ship/charter.json "` + k + `" must be the string "on" or "off" (not true/false)`
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v", k, err)
		}
	}
}

func TestM35ParallelValues(t *testing.T) {
	for _, v := range []string{"on", "auto", "off"} {
		if _, err := Parse([]byte(`{"schema":"ship.charter/1","team":{"parallel":"` + v + `"}}`)); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
	if _, err := Parse([]byte(`{"schema":"ship.charter/1","team":{"parallel":"maybe"}}`)); err == nil {
		t.Error("unknown parallel value is an error")
	}
	c, _ := Parse([]byte(`{"schema":"ship.charter/1","ui":["app/**"],"spec":{"pause_between_parts":true}}`))
	if len(c.UI) != 1 || !c.Spec.PauseBetweenParts {
		t.Errorf("ui/spec not parsed: %+v", c)
	}
	if (Charter{UI: []string{"x/**"}}).RequiresApproval(Charter{}) {
		t.Error("adding ui globs is not a relaxation")
	}
}
