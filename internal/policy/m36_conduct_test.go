package policy

import "testing"

func TestM36ConductKeys(t *testing.T) {
	c, err := Parse(nil)
	if err != nil || c.SpecCommit() != "branch" || c.SpecRunner() != "pump" || c.FixAttempts() != 1 {
		t.Fatalf("defaults: %v %q %q %d", err, c.SpecCommit(), c.SpecRunner(), c.FixAttempts())
	}
	c, err = Parse([]byte(`{"schema":"ship.charter/1","spec":{"commit":"off","runner":"lead"},"conduct":{"fix_attempts":0}}`))
	if err != nil || c.SpecCommit() != "off" || c.SpecRunner() != "lead" || c.FixAttempts() != 0 {
		t.Fatalf("explicit: %v %q %q %d", err, c.SpecCommit(), c.SpecRunner(), c.FixAttempts())
	}
	for _, bad := range []string{`"spec":{"commit":"yes"}`, `"spec":{"runner":"x"}`, `"conduct":{"fix_attempts":3}`, `"conduct":{"fix_attempts":-1}`} {
		if _, err := Parse([]byte(`{"schema":"ship.charter/1",` + bad + `}`)); err == nil {
			t.Errorf("%s should be refused", bad)
		}
	}
}

func TestM36FixAttemptsRaisedNeedsApproval(t *testing.T) {
	base, _ := Parse(nil)
	two, _ := Parse([]byte(`{"schema":"ship.charter/1","conduct":{"fix_attempts":2}}`))
	zero, _ := Parse([]byte(`{"schema":"ship.charter/1","conduct":{"fix_attempts":0}}`))
	if !two.RequiresApproval(base) || zero.RequiresApproval(base) || base.RequiresApproval(two) {
		t.Fatal("only raising fix_attempts above the approved value needs approval")
	}
}
