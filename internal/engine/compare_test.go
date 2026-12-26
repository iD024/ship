package engine

import (
	"strings"
	"testing"
)

// M3 Day 9: the Crew block of ship stats, from a real crew run, and --compare.
func TestStatsAndCompare(t *testing.T) {
	t.Parallel()
	f := newConduct(t, parallelCharter, true, twoParts()[:1])
	r := f.next(t, NextInput{})
	secret := "ghp_" + strings.Repeat("A1b2C3d4", 5)
	f.build(t, r.Invoke[0], map[string]string{"a.txt": "alpha " + secret + "\n"})
	if r := f.next(t, NextInput{}); !strings.Contains(r.Ask, "Possible secret") {
		t.Fatalf("%+v", r)
	}
	item := partItem(t, f, "P1")
	out, err := f.e.Stats(item)
	if err != nil || strings.Contains(out, secret) || strings.Contains(out, "alpha") {
		t.Fatalf("%v; stats show file contents?\n%s", err, out)
	}
	solo := start(t, f.e, crewRepo(t), "build", "routine")
	cmp, err := f.e.CompareStats(item, solo)
	if err != nil {
		t.Fatal(err)
	}
	has(t, cmp, "Builder attempts", "+1", "commands run")
}
