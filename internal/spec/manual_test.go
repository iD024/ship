package spec

import (
	"slices"
	"testing"
)

// Manual lines are numbered across the parts. A part that is sent again with more or fewer
// lines must not move the mark to a line nobody chose.
func TestManualMarksStayOnTheirLines(t *testing.T) {
	t.Parallel()
	part := func(id string, accept ...string) Part { return Part{ID: id, Accept: accept} }
	old := Plan{Parts: []Part{part("P1", "a", "b"), part("P2", "looks calm", "c")}, Manual: []int{3}}
	for _, c := range []struct {
		name string
		add  Plan
		want []int
	}{
		{"an earlier part grows", Plan{Parts: []Part{part("P1", "a", "new", "b")}}, []int{4}},
		{"an earlier part shrinks", Plan{Parts: []Part{part("P1", "a")}}, []int{2}},
		{"the line moves inside its part", Plan{Parts: []Part{part("P2", "c", "looks calm")}}, []int{4}},
		{"the line is reworded in place", Plan{Parts: []Part{part("P2", "looks calm on a phone", "c")}}, []int{3}},
		{"the line is dropped", Plan{Parts: []Part{part("P2", "c")}}, nil},
		{"another part is added", Plan{Parts: []Part{part("P3", "d")}}, []int{3}},
		{"new marks win over old ones", Plan{Parts: []Part{part("P1", "a")}, Manual: []int{1}}, []int{1}},
		{"an empty list clears them", Plan{Manual: []int{}}, nil},
		{"no list keeps them", Plan{Context: []string{"S1"}}, []int{3}},
	} {
		if got := Merge(old, c.add).Manual; !slices.Equal(got, c.want) {
			t.Errorf("%s: manual %v, want %v", c.name, got, c.want)
		}
	}
	if !slices.Equal(old.Manual, []int{3}) {
		t.Fatalf("the old plan changed: %v", old.Manual)
	}
}

func TestManualMarksTellEqualLinesApart(t *testing.T) {
	t.Parallel()
	old := Plan{Parts: []Part{{ID: "P1", Accept: []string{"same", "same"}}}, Manual: []int{2}}
	got := Merge(old, Plan{Parts: []Part{{ID: "P1", Accept: []string{"new", "same", "same"}}}}).Manual
	if !slices.Equal(got, []int{3}) {
		t.Fatalf("the second of two equal lines was marked: %v", got)
	}
}
