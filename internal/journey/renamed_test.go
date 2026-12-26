package journey

import (
	"slices"
	"strings"
	"testing"
)

func TestRenamed(t *testing.T) {
	t.Parallel()
	old := Journey{ID: "J1", Title: "Buy", After: "P1", Covers: []string{"P1:1"}, Steps: []string{
		"open /", `in "Fern" click "Add to cart"`, `type "Ann" into "Name"`, `choose "Card" in "Pay with"`, `see "Total"`}}
	for name, tc := range map[string]struct {
		edit  func(j *Journey)
		names string
		ok    bool
	}{
		"nothing":        {func(*Journey) {}, "", true},
		"button":         {func(j *Journey) { j.Steps[1] = `in "Fern" click "Add to basket"` }, `J1 step 2: "Add to cart" is now "Add to basket"`, true},
		"field and list": {func(j *Journey) { j.Steps[2], j.Steps[3] = `type "Ann" into "Full name"`, `choose "Card" in "Payment"` }, `J1 step 3: "Name" is now "Full name"; J1 step 4: "Pay with" is now "Payment"`, true},
		"card":           {func(j *Journey) { j.Steps[1] = `in "Cactus" click "Add to cart"` }, "", false},
		"typed text":     {func(j *Journey) { j.Steps[2] = `type "" into "Name"` }, "", false},
		"option":         {func(j *Journey) { j.Steps[3] = `choose "Cash" in "Pay with"` }, "", false},
		"seen text":      {func(j *Journey) { j.Steps[4] = `see "Tot"` }, "", false},
		"other step":     {func(j *Journey) { j.Steps[1] = `see "Add to cart"` }, "", false},
		"removed step":   {func(j *Journey) { j.Steps = j.Steps[:4] }, "", false},
		"covers":         {func(j *Journey) { j.Covers = nil }, "", false},
		"part":           {func(j *Journey) { j.After = "P2" }, "", false},
	} {
		n := old
		n.Steps = slices.Clone(old.Steps)
		tc.edit(&n)
		names, ok := old.Renamed(n)
		if ok != tc.ok || strings.Join(names, "; ") != tc.names {
			t.Errorf("%s: %q %t", name, names, ok)
		}
	}
}
